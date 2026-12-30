package main

import (
	"fmt"
	"math"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"example.com/tessora/internal/store"
)

const (
	laneHealthWindow    = 15 * time.Second
	starvationThreshold = 30 * time.Second
	maxSampleOldestSecs = 1e9
)

// Slots are bounded deployment positions, never user-supplied labels.
// Scrapes only read snapshots and cannot block on a tenant's database.
type schedulerHealth struct{ slots []laneStatus }
type laneStatus struct {
	standby                            atomic.Bool
	turn, sampled, pending, oldestMS   atomic.Int64
	failures, collected, cleanupErrors atomic.Int64

	dispatched, quotaBackoffs, brokerBackpressures, dispatchWaitNS atomic.Int64

	mu        sync.Mutex
	stalled   bool
	stalledAt time.Time
}

func (s *laneStatus) failed() {
	s.turn.Store(0)
	s.failures.Add(1)
	s.resetStarvation()
}

func (s *laneStatus) resetStarvation() {
	s.mu.Lock()
	s.stalled = false
	s.stalledAt = time.Time{}
	s.mu.Unlock()
}

func (s *laneStatus) cleaned(n int, err error) {
	if err != nil {
		s.cleanupErrors.Add(1)
		return
	}
	s.collected.Add(int64(n))
}

func (s *laneStatus) sample(stats []store.QueueStats) {
	s.sampleAt(stats, time.Now())
}

func (s *laneStatus) sampleAt(stats []store.QueueStats, now time.Time) {
	var pending int64
	var age float64
	for _, q := range stats {
		if q.Pending > 0 {
			pending += q.Pending
		}
		if !math.IsNaN(q.Oldest) && !math.IsInf(q.Oldest, 0) && q.Oldest > age {
			age = q.Oldest
		}
	}
	if age > maxSampleOldestSecs {
		age = maxSampleOldestSecs
	}
	s.pending.Store(pending)
	s.oldestMS.Store(int64(age * 1000))
	prevSampled := s.sampled.Swap(now.UnixNano())
	stale := prevSampled <= now.Add(-laneHealthWindow).UnixNano()
	s.mu.Lock()
	if pending == 0 {
		s.stalled = false
		s.stalledAt = time.Time{}
	} else if !s.stalled || stale || now.Before(s.stalledAt) {
		s.stalled = true
		s.stalledAt = now
	}
	s.mu.Unlock()
}

// observeDispatch records one serveLane round. Call once per scheduling turn.
func (s *laneStatus) observeDispatch(published, quotaBlocked, brokerBlocked bool, waited time.Duration) {
	s.observeDispatchAt(published, quotaBlocked, brokerBlocked, waited, time.Now())
}

func (s *laneStatus) observeDispatchAt(published, quotaBlocked, brokerBlocked bool, waited time.Duration, now time.Time) {
	if published {
		s.dispatched.Add(1)
	}
	if quotaBlocked {
		s.quotaBackoffs.Add(1)
	}
	if brokerBlocked {
		s.brokerBackpressures.Add(1)
	}
	if waited > 0 {
		s.dispatchWaitNS.Add(int64(waited))
	}
	s.mu.Lock()
	if published {
		s.stalled = false
		s.stalledAt = time.Time{}
	} else if s.pending.Load() > 0 && !s.stalled {
		s.stalled = true
		s.stalledAt = now
	}
	s.mu.Unlock()
}

func (s *laneStatus) healthy(now time.Time) bool {
	cutoff := now.Add(-laneHealthWindow).UnixNano()
	return s.turn.Load() > cutoff && s.sampled.Load() > cutoff
}

func (s *laneStatus) starving(now time.Time) bool {
	if s.standby.Load() || !s.healthy(now) {
		return false
	}
	if s.pending.Load() <= 0 || s.oldestMS.Load() < starvationThreshold.Milliseconds() {
		return false
	}
	s.mu.Lock()
	starved := s.stalled && !now.Before(s.stalledAt.Add(starvationThreshold))
	s.mu.Unlock()
	return starved
}

func (h *schedulerHealth) metrics(base http.Handler) http.Handler {
	return h.metricsAt(base, time.Now)
}

func (h *schedulerHealth) metricsAt(base http.Handler, clock func() time.Time) http.Handler {
	if clock == nil {
		clock = time.Now
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base.ServeHTTP(w, r)
		now := clock()
		h.writeHealth048(w, clock)
		for i := range h.slots {
			s := &h.slots[i]
			standby := 0
			if s.standby.Load() {
				standby = 1
			}
			fmt.Fprintf(w, "tessora_scheduler_standby{slot=\"%d\"} %d\n", i, standby)
			up := 0
			pending, oldest, starvation := math.NaN(), math.NaN(), math.NaN()
			if s.healthy(now) {
				up = 1
				pending, oldest = float64(s.pending.Load()), float64(s.oldestMS.Load())/1000
				if s.starving(now) {
					starvation = 1
				} else {
					starvation = 0
				}
			}
			waitSeconds := float64(s.dispatchWaitNS.Load()) / float64(time.Second)
			fmt.Fprintf(w, `tessora_scheduler_up{slot="%[1]d"} %[2]d
tessora_scheduler_errors_total{slot="%[1]d"} %[3]d
tessora_scheduler_pending{slot="%[1]d"} %.0[4]f
tessora_scheduler_oldest_seconds{slot="%[1]d"} %.3[5]f
tessora_scheduler_sample_timestamp_seconds{slot="%[1]d"} %[6]d
tessora_scheduler_pruned_total{slot="%[1]d"} %[7]d
tessora_scheduler_cleanup_errors_total{slot="%[1]d"} %[8]d
tessora_scheduler_dispatched_total{slot="%[1]d"} %[9]d
tessora_scheduler_quota_backoffs_total{slot="%[1]d"} %[10]d
tessora_scheduler_broker_backpressure_total{slot="%[1]d"} %[11]d
tessora_scheduler_dispatch_wait_seconds_total{slot="%[1]d"} %.6[12]f
tessora_scheduler_starvation{slot="%[1]d"} %.0[13]f
`, i, up, s.failures.Load(), pending, oldest, s.sampled.Load()/int64(time.Second), s.collected.Load(), s.cleanupErrors.Load(),
				s.dispatched.Load(), s.quotaBackoffs.Load(), s.brokerBackpressures.Load(), waitSeconds, starvation)
		}
	})
}
