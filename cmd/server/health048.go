package main

import (
	"fmt"
	"io"
	"time"
)

// Stable Prometheus metric names emitted by schedulerHealth.health048:
//   - tessora_scheduler_slot_ready{slot="<index>"}: 1 when the slot has both
//     turn and sampled timestamps within (now-15s, now] and is not starving; 0 otherwise.
//   - tessora_scheduler_ready: 1 when at least one slot is ready (so a secondary
//     tenant outage does not drag down healthy slots or host readiness); 0 when none are ready.
//   - tessora_scheduler_healthy_slots: count of slots currently ready (sum of slot_ready).
//
// Labels are strictly bounded positional slot indices; no tenant, actor, queue,
// or credential names are ever emitted.
const (
	metricSchedulerSlotReady    = "tessora_scheduler_slot_ready"
	metricSchedulerReady        = "tessora_scheduler_ready"
	metricSchedulerHealthySlots = "tessora_scheduler_healthy_slots"
)

func (s *laneStatus) freshAt(clock func() time.Time) bool {
	turn := s.turn.Load()
	sampled := s.sampled.Load()
	now := clock()
	cutoff := now.Add(-laneHealthWindow).UnixNano()
	ceiling := now.UnixNano()

	return turn > 0 && sampled > 0 &&
		turn > cutoff && turn <= ceiling &&
		sampled > cutoff && sampled <= ceiling
}

func (h *schedulerHealth) health048(w io.Writer, now time.Time) {
	h.writeHealth048(w, func() time.Time { return now })
}
func (h *schedulerHealth) writeHealth048(w io.Writer, clock func() time.Time) {
	if h == nil || w == nil || len(h.slots) == 0 {
		return
	}
	healthy := 0
	for i := range h.slots {
		ready := 0
		if h.slots[i].freshAt(clock) && !h.slots[i].starving(clock()) {
			ready = 1
			healthy++
		}
		fmt.Fprintf(w, "%s{slot=\"%d\"} %d\n", metricSchedulerSlotReady, i, ready)
	}
	overall := 0
	if healthy > 0 {
		overall = 1
	}
	fmt.Fprintf(w, "%s %d\n%s %d\n", metricSchedulerReady, overall, metricSchedulerHealthySlots, healthy)
}
