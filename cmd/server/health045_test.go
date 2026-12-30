package main

import (
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func scrapeMetricsAt(t *testing.T, h *schedulerHealth, now time.Time) string {
	t.Helper()
	w := httptest.NewRecorder()
	h.metricsAt(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), func() time.Time { return now }).
		ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	if strings.Contains(body, "%!") {
		t.Fatalf("malformed metric output:\n%s", body)
	}
	return body
}

func requireMetrics(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
}

func TestHealth045StarvationTimingAndNoImmediateAlert(t *testing.T) {
	h := schedulerHealth{slots: make([]laneStatus, 1)}
	s := &h.slots[0]
	now := time.Unix(1_700_000_000, 0).UTC()

	// Unprobed slot is unhealthy and emits NaN starvation.
	requireMetrics(t, scrapeMetricsAt(t, &h, now),
		`tessora_scheduler_up{slot="0"} 0`,
		`tessora_scheduler_starvation{slot="0"} NaN`,
	)

	// First sample already has oldest >= 30s, but must NOT alert immediately.
	s.sampleAt([]store.QueueStats{{Pending: 4, Oldest: 45}}, now)
	s.turn.Store(now.UnixNano())
	requireMetrics(t, scrapeMetricsAt(t, &h, now),
		`tessora_scheduler_up{slot="0"} 1`,
		`tessora_scheduler_pending{slot="0"} 4`,
		`tessora_scheduler_oldest_seconds{slot="0"} 45.000`,
		`tessora_scheduler_starvation{slot="0"} 0`,
	)

	// Keep lane healthy across 29s with blocked rounds: still below 30s window.
	for _, step := range []time.Duration{10 * time.Second, 20 * time.Second, 29 * time.Second} {
		at := now.Add(step)
		s.sampleAt([]store.QueueStats{{Pending: 4, Oldest: 45 + step.Seconds()}}, at)
		s.turn.Store(at.UnixNano())
		s.observeDispatchAt(false, true, false, 100*time.Millisecond, at)
		requireMetrics(t, scrapeMetricsAt(t, &h, at),
			`tessora_scheduler_starvation{slot="0"} 0`,
		)
	}

	// At +30s continuously without successful dispatch, starvation fires.
	at30 := now.Add(30 * time.Second)
	s.sampleAt([]store.QueueStats{{Pending: 4, Oldest: 75}}, at30)
	s.turn.Store(at30.UnixNano())
	s.observeDispatchAt(false, false, true, 250*time.Millisecond, at30)
	requireMetrics(t, scrapeMetricsAt(t, &h, at30),
		`tessora_scheduler_up{slot="0"} 1`,
		`tessora_scheduler_dispatched_total{slot="0"} 0`,
		`tessora_scheduler_quota_backoffs_total{slot="0"} 3`,
		`tessora_scheduler_broker_backpressure_total{slot="0"} 1`,
		`tessora_scheduler_dispatch_wait_seconds_total{slot="0"} 0.550000`,
		`tessora_scheduler_starvation{slot="0"} 1`,
	)
}

func TestHealth045OldestThreshold(t *testing.T) {
	h := schedulerHealth{slots: make([]laneStatus, 1)}
	s := &h.slots[0]
	now := time.Unix(1_700_000_000, 0).UTC()

	// Pending > 0 for 30s, but oldest stays below 30s: must not alert.
	for _, step := range []time.Duration{0, 10 * time.Second, 20 * time.Second, 30 * time.Second} {
		at := now.Add(step)
		s.sampleAt([]store.QueueStats{{Pending: 2, Oldest: 29.9}}, at)
		s.turn.Store(at.UnixNano())
		s.observeDispatchAt(false, true, false, 10*time.Millisecond, at)
	}
	requireMetrics(t, scrapeMetricsAt(t, &h, now.Add(30*time.Second)),
		`tessora_scheduler_starvation{slot="0"} 0`,
	)

	// Once oldest reaches 30s after 30s without dispatch, starvation lights up.
	at31 := now.Add(31 * time.Second)
	s.sampleAt([]store.QueueStats{{Pending: 2, Oldest: 30}}, at31)
	s.turn.Store(at31.UnixNano())
	requireMetrics(t, scrapeMetricsAt(t, &h, at31),
		`tessora_scheduler_starvation{slot="0"} 1`,
	)
}

func TestHealth045ResetOnDispatchAndDrain(t *testing.T) {
	h := schedulerHealth{slots: make([]laneStatus, 1)}
	s := &h.slots[0]
	now := time.Unix(1_700_000_000, 0).UTC()

	// Reach starvation at +30s.
	for _, step := range []time.Duration{0, 10 * time.Second, 20 * time.Second, 30 * time.Second} {
		at := now.Add(step)
		s.sampleAt([]store.QueueStats{{Pending: 5, Oldest: 40 + step.Seconds()}}, at)
		s.turn.Store(at.UnixNano())
	}
	if !s.starving(now.Add(30 * time.Second)) {
		t.Fatal("expected starvation at +30s")
	}

	// Successful dispatch resets starvation even while pending remains > 0.
	at31 := now.Add(31 * time.Second)
	s.observeDispatchAt(true, false, false, 50*time.Millisecond, at31)
	s.turn.Store(at31.UnixNano())
	requireMetrics(t, scrapeMetricsAt(t, &h, at31),
		`tessora_scheduler_dispatched_total{slot="0"} 1`,
		`tessora_scheduler_starvation{slot="0"} 0`,
	)

	// Another blocked round starts a fresh 30s timer from +32s.
	at32 := now.Add(32 * time.Second)
	s.observeDispatchAt(false, true, false, 20*time.Millisecond, at32)
	for _, step := range []time.Duration{42 * time.Second, 52 * time.Second, 61 * time.Second} {
		at := now.Add(step)
		s.sampleAt([]store.QueueStats{{Pending: 4, Oldest: 80}}, at)
		s.turn.Store(at.UnixNano())
		if s.starving(at) {
			t.Fatalf("premature starvation at +%s after dispatch reset", step)
		}
	}
	at62 := now.Add(62 * time.Second)
	s.sampleAt([]store.QueueStats{{Pending: 4, Oldest: 80}}, at62)
	s.turn.Store(at62.UnixNano())
	if !s.starving(at62) {
		t.Fatal("expected starvation again 30s after post-dispatch stall")
	}

	// Clearing pending resets starvation immediately.
	at63 := now.Add(63 * time.Second)
	s.sampleAt([]store.QueueStats{{Pending: 0, Oldest: 0}}, at63)
	s.turn.Store(at63.UnixNano())
	requireMetrics(t, scrapeMetricsAt(t, &h, at63),
		`tessora_scheduler_pending{slot="0"} 0`,
		`tessora_scheduler_starvation{slot="0"} 0`,
	)

	// New aged backlog after empty queue must wait another full 30s.
	at64 := now.Add(64 * time.Second)
	s.sampleAt([]store.QueueStats{{Pending: 3, Oldest: 50}}, at64)
	s.turn.Store(at64.UnixNano())
	if s.starving(at64) {
		t.Fatal("starvation alerted immediately after pending cleared")
	}
}

func TestHealth045HealthLossRecoveryAndBounds(t *testing.T) {
	h := schedulerHealth{slots: make([]laneStatus, 2)}
	s := &h.slots[0]
	now := time.Unix(1_700_000_000, 0).UTC()

	// Reach starvation at +30s.
	for _, step := range []time.Duration{0, 10 * time.Second, 20 * time.Second, 30 * time.Second} {
		at := now.Add(step)
		s.sampleAt([]store.QueueStats{{Pending: 3, Oldest: 35}}, at)
		s.turn.Store(at.UnixNano())
	}
	requireMetrics(t, scrapeMetricsAt(t, &h, now.Add(30*time.Second)),
		`tessora_scheduler_starvation{slot="0"} 1`,
		`tessora_scheduler_starvation{slot="1"} NaN`,
	)

	// Sample expiry (> 15s) makes slot unhealthy -> NaN starvation, and
	// resuming without failed() must still wait a fresh 30s before alerting.
	at46 := now.Add(46 * time.Second)
	requireMetrics(t, scrapeMetricsAt(t, &h, at46),
		`tessora_scheduler_up{slot="0"} 0`,
		`tessora_scheduler_pending{slot="0"} NaN`,
		`tessora_scheduler_oldest_seconds{slot="0"} NaN`,
		`tessora_scheduler_starvation{slot="0"} NaN`,
	)
	s.sampleAt([]store.QueueStats{{Pending: 3, Oldest: 80}}, at46)
	s.turn.Store(at46.UnixNano())
	requireMetrics(t, scrapeMetricsAt(t, &h, at46),
		`tessora_scheduler_up{slot="0"} 1`,
		`tessora_scheduler_starvation{slot="0"} 0`,
	)

	// Explicit failure marks unhealthy -> NaN and clears stalled timer.
	s.failed()
	at50 := now.Add(50 * time.Second)
	requireMetrics(t, scrapeMetricsAt(t, &h, at50),
		`tessora_scheduler_up{slot="0"} 0`,
		`tessora_scheduler_errors_total{slot="0"} 1`,
		`tessora_scheduler_starvation{slot="0"} NaN`,
	)

	// Recovery with aged backlog must NOT alert immediately; requires 30s healthy stall.
	s.sampleAt([]store.QueueStats{{Pending: 3, Oldest: 90}}, at50)
	s.turn.Store(at50.UnixNano())
	requireMetrics(t, scrapeMetricsAt(t, &h, at50),
		`tessora_scheduler_up{slot="0"} 1`,
		`tessora_scheduler_starvation{slot="0"} 0`,
	)

	// Sanitize negative/non-finite sample inputs and negative wait durations.
	s.sampleAt([]store.QueueStats{{Pending: -5, Oldest: math.NaN()}, {Pending: 2, Oldest: math.Inf(1)}}, at50)
	s.observeDispatchAt(false, false, false, -5*time.Second, at50)
	if s.pending.Load() != 2 || s.oldestMS.Load() != 0 || s.dispatchWaitNS.Load() != 0 {
		t.Fatalf("unsanitized values: pending=%d oldestMS=%d waitNS=%d", s.pending.Load(), s.oldestMS.Load(), s.dispatchWaitNS.Load())
	}
	s.sampleAt([]store.QueueStats{{Pending: 1, Oldest: 1e15}}, at50)
	if s.oldestMS.Load() != int64(maxSampleOldestSecs*1000) {
		t.Fatalf("unbounded oldestMS=%d", s.oldestMS.Load())
	}
}

func TestHealth045ConcurrentRace(t *testing.T) {
	h := schedulerHealth{slots: make([]laneStatus, 2)}
	now := time.Now()
	var wg sync.WaitGroup
	for i := range 2 {
		s := &h.slots[i]
		wg.Add(4)
		go func() {
			defer wg.Done()
			for j := range 200 {
				at := now.Add(time.Duration(j) * 200 * time.Millisecond)
				if j%17 == 0 {
					s.sampleAt([]store.QueueStats{{Pending: 0, Oldest: 0}}, at)
				} else {
					s.sampleAt([]store.QueueStats{{Pending: int64(j%5 + 1), Oldest: 35}}, at)
				}
				s.turn.Store(at.UnixNano())
			}
		}()
		go func() {
			defer wg.Done()
			for j := range 200 {
				at := now.Add(time.Duration(j) * 200 * time.Millisecond)
				s.observeDispatchAt(j%11 == 0, j%3 == 0, j%5 == 0, time.Millisecond, at)
			}
		}()
		go func() {
			defer wg.Done()
			for j := range 50 {
				if j%10 == 0 {
					s.failed()
				}
				s.cleaned(1, nil)
			}
		}()
		go func() {
			defer wg.Done()
			for j := range 100 {
				body := scrapeMetricsAt(t, &h, now.Add(time.Duration(j)*200*time.Millisecond))
				if !strings.Contains(body, `tessora_scheduler_starvation{slot="0"}`) {
					t.Errorf("missing starvation gauge")
					return
				}
			}
		}()
	}
	wg.Wait()
}
