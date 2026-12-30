package transport

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"example.com/tessora/internal/store"
)

// Share is one tenant's place in a FairGate. Weight (1..64) sets its part of
// a contended gate. Rate (1..10000) is its own ceiling in grants per second,
// which idle capacity never raises.
type Share struct{ Weight, Rate int }

// ErrGateBusy reports a second concurrent Acquire for one tenant.
var ErrGateBusy = errors.New("FAIR_GATE_BUSY")

// tagUnit is the virtual cost of one grant at weight 1.
const tagUnit = 1 << 20

type gateLane struct {
	weight   int64
	interval time.Duration // minimum spacing between this tenant's grants
	next     time.Time     // earliest moment of its next grant
	finish   int64         // virtual finish tag of its last grant
	ctx      context.Context
	waiter   chan struct{} // closed on grant, nil when nobody waits
}

// FairGate shares one dispatch rate between tenants. Every grant admits one
// item. Tenants that are waiting divide the rate by weight, and a tenant
// that is not waiting leaves its part to the others. Neither the gate nor a
// tenant saves unused time: the gate admits at most one grant per interval,
// spaced from the previous grant, however long it was idle.
//
// The gate holds no goroutine and no timer of its own. Each waiter times its
// own earliest turn and the mutex is never held across a wait.
type FairGate struct {
	mu       sync.Mutex
	interval time.Duration // minimum spacing between any two grants
	next     time.Time     // earliest moment of the next grant
	virtual  int64         // start tag of the latest grant
	lanes    map[string]*gateLane
	order    []string // tenant names, sorted, for a stable tie-break
	now      func() time.Time
	after    func(time.Duration) <-chan time.Time
}

// Round upward so non-divisors of one second cannot exceed the limit.
func grantInterval(rate int) time.Duration {
	return (time.Second + time.Duration(rate-1)) / time.Duration(rate)
}

// NewFairGate admits total grants per second (1..10000) across 1..64 tenants.
func NewFairGate(total int, shares map[string]Share) (*FairGate, error) {
	if total < 1 || total > 10000 || len(shares) < 1 || len(shares) > 64 {
		return nil, store.ErrDenied
	}
	g := &FairGate{interval: grantInterval(total), lanes: map[string]*gateLane{}, now: time.Now, after: time.After}
	for name, s := range shares {
		if name == "" || s.Weight < 1 || s.Weight > 64 || s.Rate < 1 || s.Rate > 10000 {
			return nil, store.ErrDenied
		}
		g.lanes[name] = &gateLane{weight: int64(s.Weight), interval: grantInterval(s.Rate)}
		g.order = append(g.order, name)
	}
	slices.Sort(g.order)
	return g, nil
}

// Acquire returns nil once the tenant may dispatch one item. It returns
// store.ErrDenied for an unknown tenant, ErrGateBusy while the tenant
// already has a waiter, and the context's error when ctx ends first. A
// cancelled wait consumes nothing and leaves no trace in the gate.
//
// Call it only with an item that is ready to send, because a grant cannot be
// returned. A grant that races with cancellation is reported as a grant.
func (g *FairGate) Acquire(ctx context.Context, tenant string) error {
	g.mu.Lock()
	lane := g.lanes[tenant]
	if lane == nil {
		g.mu.Unlock()
		return store.ErrDenied
	}
	if err := ctx.Err(); err != nil {
		g.mu.Unlock()
		return err
	}
	if lane.waiter != nil {
		g.mu.Unlock()
		return ErrGateBusy
	}
	turn := make(chan struct{})
	lane.waiter = turn
	lane.ctx = ctx
	for {
		if err := ctx.Err(); err != nil {
			lane.ctx = nil
			lane.waiter = nil
			g.mu.Unlock()
			return err
		}
		now := g.now()
		g.grant(now)
		if lane.waiter != turn {
			g.mu.Unlock()
			return nil
		}
		due := g.next
		if lane.next.After(due) {
			due = lane.next
		}
		g.mu.Unlock()
		select {
		case <-turn:
			return nil
		case <-ctx.Done():
			g.mu.Lock()
			granted := lane.waiter != turn
			if !granted {
				lane.waiter = nil
				lane.ctx = nil
			}
			g.mu.Unlock()
			if granted {
				return nil
			}
			return ctx.Err()
		case <-g.after(max(due.Sub(now), time.Nanosecond)):
		}
		g.mu.Lock()
		if lane.waiter != turn {
			g.mu.Unlock()
			return nil
		}
	}
}

// grant admits at most one waiter at now and reports its tenant. The caller
// holds the mutex. Among waiters whose own ceiling allows a grant, the one
// with the smallest virtual start tag goes first. A tenant's tag never falls
// behind the gate's, so time spent idle earns nothing, and a tenant that
// used idle capacity owes nothing once others return.
func (g *FairGate) grant(now time.Time) (string, bool) {
	if now.Before(g.next) {
		return "", false
	}
	var chosen *gateLane
	var name string
	var start int64
	for _, tenant := range g.order {
		lane := g.lanes[tenant]
		if lane.waiter == nil || now.Before(lane.next) || (lane.ctx != nil && lane.ctx.Err() != nil) {
			continue
		}
		tag := max(g.virtual, lane.finish)
		if chosen == nil || tag < start {
			chosen, name, start = lane, tenant, tag
		}
	}
	if chosen == nil {
		return "", false
	}
	g.virtual = start
	chosen.finish = start + tagUnit/chosen.weight
	g.next = now.Add(g.interval)
	chosen.next = now.Add(chosen.interval)
	close(chosen.waiter)
	chosen.waiter = nil
	chosen.ctx = nil
	return name, true
}
