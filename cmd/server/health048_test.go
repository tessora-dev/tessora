package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func snapshotHealth048(h *schedulerHealth, now time.Time) string {
	var buf bytes.Buffer
	h.health048(&buf, now)
	return buf.String()
}

func parseHealth048(t *testing.T, body string) map[string]int {
	t.Helper()
	got := make(map[string]int)
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("malformed metric line %q", line)
		}
		v, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatalf("non-integer metric value in %q: %v", line, err)
		}
		got[fields[0]] = v
	}
	return got
}

func TestHealth048EmptySlots(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)

	var nilHealth *schedulerHealth
	if out := snapshotHealth048(nilHealth, now); out != "" {
		t.Fatalf("nil schedulerHealth wrote %q, want empty", out)
	}

	empty := &schedulerHealth{}
	if out := snapshotHealth048(empty, now); out != "" {
		t.Fatalf("empty schedulerHealth wrote %q, want empty", out)
	}

	// Ensure nil writer does not panic even with slots present.
	withSlot := &schedulerHealth{slots: make([]laneStatus, 1)}
	withSlot.health048(nil, now)
}

func TestHealth048TimeBoundaries(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	lowerExclusive := now.Add(-laneHealthWindow)
	lowerInclusive := lowerExclusive.Add(time.Nanosecond)
	upperInclusive := now
	futureInvalid := now.Add(time.Nanosecond)

	cases := []struct {
		name      string
		turn      time.Time
		sampled   time.Time
		wantReady int
	}{
		{
			name:      "turn_at_lower_bound_excluded",
			turn:      lowerExclusive,
			sampled:   now,
			wantReady: 0,
		},
		{
			name:      "turn_just_inside_lower_bound",
			turn:      lowerInclusive,
			sampled:   now,
			wantReady: 1,
		},
		{
			name:      "turn_and_sampled_at_now_included",
			turn:      upperInclusive,
			sampled:   upperInclusive,
			wantReady: 1,
		},
		{
			name:      "turn_in_future_excluded",
			turn:      futureInvalid,
			sampled:   now,
			wantReady: 0,
		},
		{
			name:      "sampled_at_lower_bound_excluded",
			turn:      now,
			sampled:   lowerExclusive,
			wantReady: 0,
		},
		{
			name:      "sampled_just_inside_lower_bound",
			turn:      now,
			sampled:   lowerInclusive,
			wantReady: 1,
		},
		{
			name:      "sampled_in_future_excluded",
			turn:      now,
			sampled:   futureInvalid,
			wantReady: 0,
		},
		{
			name:      "unset_turn_excluded",
			turn:      time.Time{},
			sampled:   now,
			wantReady: 0,
		},
		{
			name:      "unset_sampled_excluded",
			turn:      now,
			sampled:   time.Time{},
			wantReady: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &schedulerHealth{slots: make([]laneStatus, 1)}
			if !tc.turn.IsZero() {
				h.slots[0].turn.Store(tc.turn.UnixNano())
			}
			if !tc.sampled.IsZero() {
				h.slots[0].sampled.Store(tc.sampled.UnixNano())
			}

			got := parseHealth048(t, snapshotHealth048(h, now))
			if got[`tessora_scheduler_slot_ready{slot="0"}`] != tc.wantReady {
				t.Fatalf("slot_ready = %d, want %d", got[`tessora_scheduler_slot_ready{slot="0"}`], tc.wantReady)
			}
			if got[metricSchedulerReady] != tc.wantReady {
				t.Fatalf("overall ready = %d, want %d", got[metricSchedulerReady], tc.wantReady)
			}
			if got[metricSchedulerHealthySlots] != tc.wantReady {
				t.Fatalf("healthy_slots = %d, want %d", got[metricSchedulerHealthySlots], tc.wantReady)
			}
		})
	}
}

func TestHealth048SecondaryFailureAndRecovery(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	h := &schedulerHealth{slots: make([]laneStatus, 2)}

	// Both slots initially healthy.
	for i := range h.slots {
		h.slots[i].turn.Store(now.UnixNano())
		h.slots[i].sampleAt(nil, now)
	}
	got := parseHealth048(t, snapshotHealth048(h, now))
	if got[`tessora_scheduler_slot_ready{slot="0"}`] != 1 ||
		got[`tessora_scheduler_slot_ready{slot="1"}`] != 1 ||
		got[metricSchedulerReady] != 1 ||
		got[metricSchedulerHealthySlots] != 2 {
		t.Fatalf("unexpected initial healthy snapshot: %v", got)
	}

	// Secondary tenant (slot 1) fails; primary (slot 0) must stay ready.
	h.slots[1].failed()
	got = parseHealth048(t, snapshotHealth048(h, now))
	if got[`tessora_scheduler_slot_ready{slot="0"}`] != 1 {
		t.Fatalf("primary slot dragged down by secondary failure: %v", got)
	}
	if got[`tessora_scheduler_slot_ready{slot="1"}`] != 0 {
		t.Fatalf("failed secondary slot reported ready: %v", got)
	}
	if got[metricSchedulerReady] != 1 {
		t.Fatalf("overall ready dropped to 0 despite healthy primary slot: %v", got)
	}
	if got[metricSchedulerHealthySlots] != 1 {
		t.Fatalf("healthy_slots = %d, want 1", got[metricSchedulerHealthySlots])
	}

	// When both slots fail, overall ready drops to 0 and healthy_slots to 0.
	h.slots[0].failed()
	got = parseHealth048(t, snapshotHealth048(h, now))
	if got[`tessora_scheduler_slot_ready{slot="0"}`] != 0 ||
		got[`tessora_scheduler_slot_ready{slot="1"}`] != 0 ||
		got[metricSchedulerReady] != 0 ||
		got[metricSchedulerHealthySlots] != 0 {
		t.Fatalf("expected all-failed snapshot to be unready: %v", got)
	}

	// Recovery restores both slots.
	later := now.Add(5 * time.Second)
	for i := range h.slots {
		h.slots[i].turn.Store(later.UnixNano())
		h.slots[i].sampleAt(nil, later)
	}
	got = parseHealth048(t, snapshotHealth048(h, later))
	if got[`tessora_scheduler_slot_ready{slot="0"}`] != 1 ||
		got[`tessora_scheduler_slot_ready{slot="1"}`] != 1 ||
		got[metricSchedulerReady] != 1 ||
		got[metricSchedulerHealthySlots] != 2 {
		t.Fatalf("recovery did not restore full readiness: %v", got)
	}
}

func TestHealth048StarvationAndReset(t *testing.T) {
	t0 := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	h := &schedulerHealth{slots: make([]laneStatus, 2)}

	// Slot 0 starts with backlog; slot 1 stays idle and healthy.
	h.slots[0].turn.Store(t0.UnixNano())
	h.slots[0].sampleAt([]store.QueueStats{{Pool: "default", Pending: 5, Oldest: 35}}, t0)
	h.slots[1].turn.Store(t0.UnixNano())
	h.slots[1].sampleAt(nil, t0)

	// Keep samples fresh past the 30s starvation threshold without any dispatch on slot 0.
	tMid := t0.Add(10 * time.Second)
	for i := range h.slots {
		h.slots[i].turn.Store(tMid.UnixNano())
	}
	h.slots[0].sampleAt([]store.QueueStats{{Pool: "default", Pending: 5, Oldest: 45}}, tMid)
	h.slots[1].sampleAt(nil, tMid)

	t20 := t0.Add(20 * time.Second)
	for i := range h.slots {
		h.slots[i].turn.Store(t20.UnixNano())
	}
	h.slots[0].sampleAt([]store.QueueStats{{Pool: "default", Pending: 5, Oldest: 55}}, t20)
	h.slots[1].sampleAt(nil, t20)

	// Before the 30s starvation window completes, both slots remain ready.
	gotBefore := parseHealth048(t, snapshotHealth048(h, t20))
	if gotBefore[`tessora_scheduler_slot_ready{slot="0"}`] != 1 ||
		gotBefore[`tessora_scheduler_slot_ready{slot="1"}`] != 1 ||
		gotBefore[metricSchedulerReady] != 1 ||
		gotBefore[metricSchedulerHealthySlots] != 2 {
		t.Fatalf("slot marked unready before starvation threshold: %v", gotBefore)
	}

	tStarved := t0.Add(starvationThreshold)
	for i := range h.slots {
		h.slots[i].turn.Store(tStarved.UnixNano())
	}
	h.slots[0].sampleAt([]store.QueueStats{{Pool: "default", Pending: 5, Oldest: 65}}, tStarved)
	h.slots[1].sampleAt(nil, tStarved)

	// Slot 0 is fresh but starving => not ready; slot 1 remains unaffected.
	got := parseHealth048(t, snapshotHealth048(h, tStarved))
	if got[`tessora_scheduler_slot_ready{slot="0"}`] != 0 {
		t.Fatalf("starving slot reported ready: %v", got)
	}
	if got[`tessora_scheduler_slot_ready{slot="1"}`] != 1 {
		t.Fatalf("healthy sibling slot affected by starvation: %v", got)
	}
	if got[metricSchedulerReady] != 1 || got[metricSchedulerHealthySlots] != 1 {
		t.Fatalf("unexpected aggregate metrics during single-slot starvation: %v", got)
	}

	// Single-slot scheduler starving must flip overall ready to 0.
	solo := &schedulerHealth{slots: make([]laneStatus, 1)}
	solo.slots[0].turn.Store(t0.UnixNano())
	solo.slots[0].sampleAt([]store.QueueStats{{Pool: "default", Pending: 3, Oldest: 30}}, t0)
	for _, ts := range []time.Time{tMid, t20, tStarved} {
		solo.slots[0].turn.Store(ts.UnixNano())
		solo.slots[0].sampleAt([]store.QueueStats{{Pool: "default", Pending: 3, Oldest: 40}}, ts)
	}
	gotSolo := parseHealth048(t, snapshotHealth048(solo, tStarved))
	if gotSolo[`tessora_scheduler_slot_ready{slot="0"}`] != 0 ||
		gotSolo[metricSchedulerReady] != 0 ||
		gotSolo[metricSchedulerHealthySlots] != 0 {
		t.Fatalf("solo starving slot must be unready overall: %v", gotSolo)
	}

	// Dispatch clears starvation immediately.
	h.slots[0].observeDispatchAt(true, false, false, 10*time.Millisecond, tStarved)
	got = parseHealth048(t, snapshotHealth048(h, tStarved))
	if got[`tessora_scheduler_slot_ready{slot="0"}`] != 1 ||
		got[metricSchedulerReady] != 1 ||
		got[metricSchedulerHealthySlots] != 2 {
		t.Fatalf("dispatch did not restore readiness after starvation: %v", got)
	}

	// Draining pending backlog to 0 also clears starvation.
	solo.slots[0].sampleAt(nil, tStarved)
	gotSolo = parseHealth048(t, snapshotHealth048(solo, tStarved))
	if gotSolo[`tessora_scheduler_slot_ready{slot="0"}`] != 1 ||
		gotSolo[metricSchedulerReady] != 1 ||
		gotSolo[metricSchedulerHealthySlots] != 1 {
		t.Fatalf("clearing pending queue did not restore readiness: %v", gotSolo)
	}
}

func TestHealth048Concurrent(t *testing.T) {
	base := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	h := &schedulerHealth{slots: make([]laneStatus, 3)}

	var wg sync.WaitGroup
	for slot := range h.slots {
		slot := slot
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ts := base.Add(time.Duration(i) * 100 * time.Millisecond)
				switch i % 4 {
				case 0:
					h.slots[slot].turn.Store(ts.UnixNano())
					h.slots[slot].sampleAt([]store.QueueStats{{Pool: "q", Pending: 2, Oldest: 35}}, ts)
				case 1:
					h.slots[slot].observeDispatchAt(true, false, false, time.Millisecond, ts)
				case 2:
					h.slots[slot].failed()
				case 3:
					h.slots[slot].turn.Store(ts.UnixNano())
					h.slots[slot].sampleAt(nil, ts)
				}
			}
		}()
	}

	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				ts := base.Add(time.Duration(i) * 100 * time.Millisecond)
				out := snapshotHealth048(h, ts)
				got := parseHealth048(t, out)
				sum := 0
				for s := range h.slots {
					v := got[fmt.Sprintf(`%s{slot="%d"}`, metricSchedulerSlotReady, s)]
					if v != 0 && v != 1 {
						t.Errorf("slot %d ready = %d, want 0 or 1", s, v)
					}
					sum += v
				}
				if got[metricSchedulerHealthySlots] != sum {
					t.Errorf("healthy_slots=%d does not match sum of slot_ready=%d", got[metricSchedulerHealthySlots], sum)
				}
				wantOverall := 0
				if sum > 0 {
					wantOverall = 1
				}
				if got[metricSchedulerReady] != wantOverall {
					t.Errorf("overall ready=%d, want %d (healthy_slots=%d)", got[metricSchedulerReady], wantOverall, sum)
				}
			}
		}()
	}
	wg.Wait()
}

func TestHealth048NoPlaintextNames(t *testing.T) {
	now := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	h := &schedulerHealth{slots: make([]laneStatus, 2)}

	sensitive := []string{
		"tenant-acme-prod",
		"alice@example.com",
		"postgres://secret:pass@db",
		"secret-queue-name",
	}
	h.slots[0].turn.Store(now.UnixNano())
	h.slots[0].sampleAt([]store.QueueStats{
		{Pool: sensitive[0], Pending: 1, Oldest: 1},
		{Pool: sensitive[1], Pending: 1, Oldest: 2},
	}, now)
	h.slots[1].turn.Store(now.UnixNano())
	h.slots[1].sampleAt([]store.QueueStats{
		{Pool: sensitive[2], Pending: 1, Oldest: 1},
		{Pool: sensitive[3], Pending: 1, Oldest: 1},
	}, now)

	out := snapshotHealth048(h, now)
	for _, secret := range sensitive {
		if strings.Contains(out, secret) {
			t.Fatalf("health048 output leaked plaintext %q:\n%s", secret, out)
		}
	}

	linePattern := regexp.MustCompile(`^(tessora_scheduler_slot_ready\{slot="[0-9]+"\} [01]|tessora_scheduler_ready [01]|tessora_scheduler_healthy_slots [0-9]+)$`)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4:\n%s", len(lines), out)
	}
	for _, line := range lines {
		if !linePattern.MatchString(line) {
			t.Fatalf("line %q does not match bounded Prometheus format", line)
		}
	}
}
