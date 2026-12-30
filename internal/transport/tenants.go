package transport

import (
	"context"
	"errors"
	"time"

	"example.com/tessora/internal/store"
)

// TenantScheduler grants each explicitly provisioned tenant one bounded
// sweep and one independent dispatch turn. No tenant borrows a peer's
// credentials or consumer. A single goroutine owns the rotating start.
type TenantScheduler struct {
	lanes []tenantLane
	next  int
}
type tenantLane struct {
	broker     Broker
	dispatcher *Dispatcher
}
type Turn struct {
	Tenant                               string
	Sweep                                store.SweepStats
	Delivery                             store.Delivery
	Err                                  error
	QuotaBlocked, BrokerBlocked, Standby bool
	Waited                               time.Duration
}

func NewTenantScheduler(brokers []Broker) (*TenantScheduler, error) {
	if len(brokers) == 0 || len(brokers) > 64 {
		return nil, store.ErrDenied
	}
	s := new(TenantScheduler)
	seen := map[string]bool{}
	for _, b := range brokers {
		p := b.Service
		if seen[p.Tenant] || b.DB.Pool == nil || b.DB.ID == nil || b.JS == nil {
			return nil, store.ErrDenied
		}
		seen[p.Tenant] = true
		d, e := NewDispatcher([]Partition{{Broker: b, Class: "interactive", Weight: 1, Cost: 1}}, 32)
		if e != nil {
			return nil, e
		}
		s.lanes = append(s.lanes, tenantLane{b, d})
	}
	return s, nil
}

// NewFairLane keeps all I/O local to one authorized tenant. Sibling lanes
// share only a process-level grant clock and bounded accounting state.
func NewFairLane(b Broker, gate *FairGate, maxPending uint64) (*TenantScheduler, error) {
	if gate == nil || maxPending < 1 || maxPending > 32 {
		return nil, store.ErrDenied
	}
	s, err := NewTenantScheduler([]Broker{b})
	if err != nil {
		return nil, err
	}
	d := s.lanes[0].dispatcher
	d.gate = gate
	d.limit = maxPending
	return s, nil
}

// Each scope has a separate time budget. A fenced or broken tenant cannot
// cause an early return that prevents the others receiving their turns.
func (s *TenantScheduler) Round(ctx context.Context) []Turn {
	turns := make([]Turn, 0, len(s.lanes))
	start := s.next
	s.next = (s.next + 1) % len(s.lanes)
	for i := range s.lanes {
		if ctx.Err() != nil {
			break
		}
		lane := s.lanes[(start+i)%len(s.lanes)]
		p := lane.broker.Service
		slot, cancel := context.WithTimeout(ctx, 2*time.Second)
		stats, err := lane.broker.DB.Drain(slot, p, 1)
		cancel()
		dispatch, stop := context.WithTimeout(ctx, 2*time.Second)
		delivery, e := lane.dispatcher.Dispatch(dispatch)
		stop()
		turns = append(turns, Turn{
			Tenant: p.Tenant, Sweep: stats, Delivery: delivery, Err: errors.Join(err, e),
			QuotaBlocked: lane.dispatcher.quotaBlocked, BrokerBlocked: lane.dispatcher.brokerBlocked,
			Waited: lane.dispatcher.waited, Standby: lane.dispatcher.standby,
		})
	}
	return turns
}
