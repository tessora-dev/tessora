package main

import (
	"example.com/tessora/internal/store"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

// Slots are bounded deployment positions, never user-supplied labels.
// Scrapes only read snapshots and cannot block on a tenant's database.
type schedulerHealth struct{ slots []laneStatus }
type laneStatus struct {
	turn, sampled, pending, oldestMS   atomic.Int64
	failures, collected, cleanupErrors atomic.Int64
}

func (s *laneStatus) failed() { s.turn.Store(0); s.failures.Add(1) }
func (s *laneStatus) cleaned(n int, err error) {
	if err != nil {
		s.cleanupErrors.Add(1)
		return
	}
	s.collected.Add(int64(n))
}
func (s *laneStatus) sample(stats []store.QueueStats) {
	var pending int64
	var age float64
	for _, q := range stats {
		pending += q.Pending
		age = max(age, q.Oldest)
	}
	s.pending.Store(pending)
	s.oldestMS.Store(int64(age * 1000))
	s.sampled.Store(time.Now().UnixNano())
}
func (s *laneStatus) healthy(now time.Time) bool {
	cutoff := now.Add(-15 * time.Second).UnixNano()
	return s.turn.Load() > cutoff && s.sampled.Load() > cutoff
}

func (h *schedulerHealth) metrics(base http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base.ServeHTTP(w, r)
		now := time.Now()
		for i := range h.slots {
			s := &h.slots[i]
			up := 0
			if s.healthy(now) {
				up = 1
			}
			fmt.Fprintf(w, `tessora_scheduler_up{slot="%[1]d"} %[2]d
tessora_scheduler_errors_total{slot="%[1]d"} %[3]d
tessora_scheduler_pending{slot="%[1]d"} %[4]d
tessora_scheduler_oldest_seconds{slot="%[1]d"} %[5].3f
tessora_scheduler_sample_timestamp_seconds{slot="%[1]d"} %[6]d
tessora_scheduler_pruned_total{slot="%[1]d"} %[7]d
tessora_scheduler_cleanup_errors_total{slot="%[1]d"} %[8]d
`, i, up, s.failures.Load(), s.pending.Load(), float64(s.oldestMS.Load())/1000, s.sampled.Load()/int64(time.Second), s.collected.Load(), s.cleanupErrors.Load())
		}
	})
}
