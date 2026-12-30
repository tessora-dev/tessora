package transport

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func gate045(t *testing.T, total int, shares map[string]Share) *FairGate {
	t.Helper()
	g, err := NewFairGate(total, shares)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// drive045 runs the gate's own decision on simulated time. Every tenant in
// busy has a waiter at each decision, as a saturated relay would. It returns
// the order of grants and the moment of the last one.
func drive045(t *testing.T, g *FairGate, now time.Time, grants int, busy ...string) ([]string, time.Time) {
	t.Helper()
	var order []string
	for len(order) < grants {
		var soonest time.Time
		for _, name := range busy {
			lane := g.lanes[name]
			if lane.waiter == nil {
				lane.waiter = make(chan struct{})
			}
			if soonest.IsZero() || lane.next.Before(soonest) {
				soonest = lane.next
			}
		}
		for _, at := range []time.Time{g.next, soonest} {
			if at.After(now) {
				now = at
			}
		}
		name, ok := g.grant(now)
		if !ok {
			t.Fatalf("no grant at %v after %d", now, len(order))
		}
		order = append(order, name)
	}
	for _, name := range busy {
		g.lanes[name].waiter = nil
	}
	return order, now
}

func tally045(order []string) map[string]int {
	counts := map[string]int{}
	for _, name := range order {
		counts[name]++
	}
	return counts
}

var epoch045 = time.Unix(1_800_000_000, 0)

func TestGate045Saturation(t *testing.T) {
	g := gate045(t, 1000, map[string]Share{"a": {1, 10000}, "b": {2, 10000}, "c": {5, 10000}})
	order, end := drive045(t, g, epoch045, 8000, "a", "b", "c")
	counts := tally045(order)
	for name, want := range map[string]int{"a": 1000, "b": 2000, "c": 5000} {
		if got := counts[name]; got < want-1 || got > want+1 {
			t.Fatalf("%s got %d of 8000, want %d (%v)", name, got, want, counts)
		}
	}
	// One grant per millisecond, starting at once: 8000 grants span 7999 ms.
	if span := end.Sub(epoch045); span != 7999*time.Millisecond {
		t.Fatalf("8000 grants at 1000/s took %v", span)
	}
	// The same shares hold over every short window, not only in total.
	for i := 0; i+80 <= len(order); i += 80 {
		window := tally045(order[i : i+80])
		if window["a"] < 9 || window["a"] > 11 || window["c"] < 49 || window["c"] > 51 {
			t.Fatalf("window at %d: %v", i, window)
		}
	}
}

func TestGate045LowWeightProgress(t *testing.T) {
	shares := map[string]Share{"small": {1, 10000}}
	busy := []string{"small"}
	for i := range 63 {
		name := fmt.Sprintf("big%02d", i)
		shares[name] = Share{64, 10000}
		busy = append(busy, name)
	}
	g := gate045(t, 10000, shares)
	order, _ := drive045(t, g, epoch045, 4033*4, busy...)
	// The small tenant holds 1 part in 4033 and is served once per cycle.
	last, seen := -1, 0
	for i, name := range order {
		if name != "small" {
			continue
		}
		if gap := i - last; gap > 4033+64 {
			t.Fatalf("small waited %d grants", gap)
		}
		last, seen = i, seen+1
	}
	if seen < 4 || seen > 5 {
		t.Fatalf("small served %d times in four cycles", seen)
	}
}

func TestGate045Limits(t *testing.T) {
	g := gate045(t, 1000, map[string]Share{"capped": {64, 10}, "open": {1, 10000}})
	order, end := drive045(t, g, epoch045, 5000, "capped", "open")
	counts := tally045(order)
	seconds := end.Sub(epoch045).Seconds()
	// Weight cannot lift a tenant above its own ceiling of 10 per second.
	if limit := int(seconds*10) + 1; counts["capped"] > limit || counts["capped"] < limit-1 {
		t.Fatalf("capped got %d in %.3fs, ceiling %d", counts["capped"], seconds, limit)
	}
	// The other tenant takes what the ceiling leaves, within the total.
	if len(order) > int(seconds*1000)+1 || seconds > 5.001 {
		t.Fatalf("%d grants in %.3fs at 1000/s", len(order), seconds)
	}
	// A tenant ceiling above the total is bounded by the total.
	g = gate045(t, 100, map[string]Share{"only": {1, 10000}})
	_, end = drive045(t, g, epoch045, 101, "only")
	if span := end.Sub(epoch045); span != time.Second {
		t.Fatalf("101 grants at 100/s took %v", span)
	}
	// Every tenant at its ceiling: the sum stays under the total.
	g = gate045(t, 1000, map[string]Share{"x": {1, 100}, "y": {1, 200}})
	order, end = drive045(t, g, epoch045, 3000, "x", "y")
	counts, seconds = tally045(order), end.Sub(epoch045).Seconds()
	if counts["x"] > int(seconds*100)+1 || counts["y"] > int(seconds*200)+1 || counts["x"] < int(seconds*100)-1 {
		t.Fatalf("%v in %.3fs", counts, seconds)
	}
}

func TestGate045Idle(t *testing.T) {
	g := gate045(t, 1000, map[string]Share{"light": {1, 10000}, "heavy": {9, 10000}})
	// Alone, the light tenant borrows the whole rate.
	order, now := drive045(t, g, epoch045, 3000, "light")
	if span := now.Sub(epoch045); span != 2999*time.Millisecond || tally045(order)["light"] != 3000 {
		t.Fatalf("light alone: %d grants in %v", len(order), span)
	}
	// It owes nothing for that. The returning tenant gets its share at
	// once, and no more than its share for the time it was away.
	order, now = drive045(t, g, now, 1000, "light", "heavy")
	counts := tally045(order)
	if counts["light"] < 99 || counts["light"] > 101 {
		t.Fatalf("after borrowing: %v", counts)
	}
	if first := tally045(order[:20]); first["light"] < 1 || first["light"] > 3 {
		t.Fatalf("first grants after heavy returned: %v", first)
	}
	// Nothing accumulates while nobody waits: after ten idle seconds the
	// gate still spaces grants by its interval.
	idle := now.Add(10 * time.Second)
	order, end := drive045(t, g, idle, 50, "light", "heavy")
	if span := end.Sub(idle); span != 49*time.Millisecond {
		t.Fatalf("50 grants after idling took %v", span)
	}
	if counts = tally045(order); counts["light"] < 4 || counts["light"] > 6 {
		t.Fatalf("after idling: %v", counts)
	}
}

// clock045 is a manual clock. Timers fire only when the test advances it.
type clock045 struct {
	mu     sync.Mutex
	at     time.Time
	timers []timer045
	asked  []time.Duration
}
type timer045 struct {
	due time.Time
	ch  chan time.Time
}

func (c *clock045) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}
func (c *clock045) after(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.timers = append(c.timers, timer045{c.at.Add(d), ch})
	c.asked = append(c.asked, d)
	return ch
}
func (c *clock045) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
	var rest []timer045
	for _, timer := range c.timers {
		if timer.due.After(c.at) {
			rest = append(rest, timer)
		} else {
			timer.ch <- c.at
		}
	}
	c.timers = rest
}

// sleepers waits until n waiters have armed a timer since the test began.
func (c *clock045) sleepers(t *testing.T, n int) {
	t.Helper()
	for range 2000 {
		c.mu.Lock()
		armed := len(c.asked)
		c.mu.Unlock()
		if armed >= n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("fewer than %d waiters", n)
}

func manual045(t *testing.T, total int, shares map[string]Share) (*FairGate, *clock045) {
	g := gate045(t, total, shares)
	c := &clock045{at: epoch045}
	g.now, g.after = c.now, c.after
	return g, c
}

func TestGate045Time(t *testing.T) {
	g, c := manual045(t, 10, map[string]Share{"a": {1, 4}, "b": {1, 10000}})
	ctx := t.Context()
	// The first grant is immediate and arms no timer.
	if err := g.Acquire(ctx, "a"); err != nil || len(c.asked) != 0 {
		t.Fatal(err, c.asked)
	}
	done := make(chan error, 2)
	go func() { done <- g.Acquire(ctx, "a") }()
	c.sleepers(t, 1)
	// Tenant a waits for its own ceiling (250 ms), not the gate's 100 ms.
	if c.asked[0] != 250*time.Millisecond {
		t.Fatalf("a asked to wait %v", c.asked[0])
	}
	go func() { done <- g.Acquire(ctx, "b") }()
	c.sleepers(t, 2)
	if c.asked[1] != 100*time.Millisecond {
		t.Fatalf("b asked to wait %v", c.asked[1])
	}
	c.advance(99 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatal("granted before the interval ended: ", err)
	case <-time.After(20 * time.Millisecond):
	}
	// At 100 ms only b may go. At 250 ms a follows.
	c.advance(time.Millisecond)
	if err := <-done; err != nil || g.lanes["b"].waiter != nil || g.lanes["a"].waiter == nil {
		t.Fatal("b was not the tenant granted at 100 ms: ", err)
	}
	c.advance(150 * time.Millisecond)
	if err := <-done; err != nil || g.lanes["a"].waiter != nil {
		t.Fatal(err)
	}
}

func TestGate045Cancel(t *testing.T) {
	g, c := manual045(t, 10, map[string]Share{"a": {1, 10000}, "b": {1, 10000}})
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := g.Acquire(cancelled, "a"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled before the call: ", err)
	}
	// That refusal consumed nothing.
	if err := g.Acquire(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- g.Acquire(ctx, "a") }()
	c.sleepers(t, 1)
	if err := g.Acquire(t.Context(), "a"); !errors.Is(err, ErrGateBusy) {
		t.Fatal("second waiter for one tenant: ", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	before := *g.lanes["a"]
	if before.waiter != nil {
		t.Fatal("cancelled waiter left in the gate")
	}
	// The abandoned turn goes to the other tenant at the next interval, and
	// the tenant that cancelled may wait again without penalty.
	go func() { done <- g.Acquire(t.Context(), "b") }()
	c.sleepers(t, 2)
	c.advance(100 * time.Millisecond)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if after := *g.lanes["a"]; after.finish != before.finish || !after.next.Equal(before.next) {
		t.Fatal("cancellation was charged to the tenant")
	}
	deadline, stop := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer stop()
	if err := g.Acquire(deadline, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("wait outlived its deadline: ", err)
	}
	c.advance(100 * time.Millisecond)
	if err := g.Acquire(t.Context(), "a"); err != nil {
		t.Fatal(err)
	}
}

func TestGate045Unknown(t *testing.T) {
	g := gate045(t, 10, map[string]Share{"a": {1, 1}})
	for _, tenant := range []string{"", "b", "A", "a "} {
		if err := g.Acquire(t.Context(), tenant); !errors.Is(err, store.ErrDenied) {
			t.Fatalf("tenant %q: %v", tenant, err)
		}
	}
	many := map[string]Share{}
	for i := range 65 {
		many[fmt.Sprint(i)] = Share{1, 1}
	}
	for name, bad := range map[string]func() (*FairGate, error){
		"zero total":      func() (*FairGate, error) { return NewFairGate(0, map[string]Share{"a": {1, 1}}) },
		"total too high":  func() (*FairGate, error) { return NewFairGate(10001, map[string]Share{"a": {1, 1}}) },
		"no tenants":      func() (*FairGate, error) { return NewFairGate(1, nil) },
		"65 tenants":      func() (*FairGate, error) { return NewFairGate(1, many) },
		"unnamed tenant":  func() (*FairGate, error) { return NewFairGate(1, map[string]Share{"": {1, 1}}) },
		"zero weight":     func() (*FairGate, error) { return NewFairGate(1, map[string]Share{"a": {0, 1}}) },
		"weight too high": func() (*FairGate, error) { return NewFairGate(1, map[string]Share{"a": {65, 1}}) },
		"zero rate":       func() (*FairGate, error) { return NewFairGate(1, map[string]Share{"a": {1, 0}}) },
		"rate too high":   func() (*FairGate, error) { return NewFairGate(1, map[string]Share{"a": {1, 10001}}) },
	} {
		if g, err := bad(); g != nil || !errors.Is(err, store.ErrDenied) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	delete(many, "64")
	if _, err := NewFairGate(10000, many); err != nil {
		t.Fatal("64 tenants at the highest total: ", err)
	}
	if _, err := NewFairGate(1, map[string]Share{"a": {64, 10000}}); err != nil {
		t.Fatal(err)
	}
}

// Real goroutines on the real clock: one relay per tenant, as deployed.
func TestGate045Concurrent(t *testing.T) {
	shares := map[string]Share{"w1": {1, 10000}, "w3": {3, 10000}, "slow": {64, 50}, "quit": {4, 10000}}
	g := gate045(t, 500, shares)
	ctx, stop := context.WithTimeout(t.Context(), 1200*time.Millisecond)
	defer stop()
	var counts [4]atomic.Int64
	var timeouts atomic.Int64
	var wg sync.WaitGroup
	began := time.Now()
	for i, name := range []string{"w1", "w3", "slow", "quit"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				wait := ctx
				cancel := context.CancelFunc(func() {})
				if name == "quit" {
					// Gives up early, as a relay returning its SQL lease would.
					wait, cancel = context.WithTimeout(ctx, time.Millisecond)
				}
				err := g.Acquire(wait, name)
				cancel()
				switch {
				case err == nil:
					counts[i].Add(1)
				case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
					timeouts.Add(1)
				default:
					t.Error(name, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	elapsed := time.Since(began).Seconds()
	w1, w3, slow, quit := counts[0].Load(), counts[1].Load(), counts[2].Load(), counts[3].Load()
	total := w1 + w3 + slow + quit
	if float64(total) > elapsed*500+1 || float64(slow) > elapsed*50+1 {
		t.Fatalf("over a limit: total %d, slow %d in %.3fs", total, slow, elapsed)
	}
	if w1 == 0 || slow == 0 || timeouts.Load() == 0 || w3 < 2*w1 || w3 > 4*w1 {
		t.Fatalf("w1 %d, w3 %d, slow %d, quit %d, timeouts %d", w1, w3, slow, quit, timeouts.Load())
	}
	for name, lane := range g.lanes {
		if lane.waiter != nil {
			t.Fatal("waiter left behind for ", name)
		}
	}
}
