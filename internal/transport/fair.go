package transport

import (
	"context"
	"errors"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
)

// Partition is provisioned by the deployment, never derived from the task
// payload. Only compatible, separately authorized scopes enter the ring.
type Partition struct {
	Broker       Broker
	Class        string
	Weight, Cost int
	credit       int
}

type Dispatcher struct {
	ring                        []Partition
	index                       int
	limit                       uint64
	gate                        *FairGate
	shared                      *DistributedGate
	slot                        int
	standby                     bool
	quotaBlocked, brokerBlocked bool
	waited                      time.Duration
}

func NewDispatcher(bindings []Partition, maxPending uint64) (*Dispatcher, error) {
	if maxPending == 0 || maxPending > 32 || len(bindings) == 0 {
		return nil, store.ErrDenied
	}
	scopes := map[string]bool{}
	for _, q := range bindings {
		p := q.Broker.Service
		if !p.Valid() || p.Pool != "" || p.Role != "" || p.Tenant != bindings[0].Broker.Service.Tenant || scopes[p.Namespace] || q.Weight < 1 || q.Weight > 64 || q.Cost < 1 || q.Cost > 64 || (q.Class != "interactive" && q.Class != "batch") {
			return nil, store.ErrDenied
		}
		scopes[p.Namespace] = true
	}
	return &Dispatcher{ring: append([]Partition(nil), bindings...), limit: maxPending}, nil
}

// Dispatch publishes at most one item. A single goroutine owns a ring.
// Empty queues surrender credit. A continuously eligible queue earns its
// quantum on every visit, including when other classes are backlogged.
func (d *Dispatcher) Dispatch(ctx context.Context) (delivered store.Delivery, dispatchErr error) {
	d.quotaBlocked, d.brokerBlocked, d.waited, d.standby = false, false, 0, false
	for range len(d.ring) {
		q := &d.ring[d.index]
		advance := func() { d.index = (d.index + 1) % len(d.ring) }
		if q.credit < q.Cost {
			q.credit += q.Weight
		}
		if q.credit < q.Cost {
			advance()
			continue
		}
		b := q.Broker
		var epoch int64
		if d.shared != nil {
			var e error
			epoch, e = d.shared.claim(ctx, d.slot)
			if e != nil {
				return store.Delivery{}, e
			}
			if epoch == 0 {
				d.standby = true
				return store.Delivery{}, nil
			}
			defer func() {
				if dispatchErr != nil || d.quotaBlocked {
					dispatchErr = errors.Join(dispatchErr, d.shared.withdraw(ctx, d.slot, epoch, dispatchErr != nil))
				}
			}()
		}
		item, err := b.DB.Take(ctx, b.Service)
		if err != nil {
			advance()
			return store.Delivery{}, err
		}
		if item.ID == "" {
			q.credit = 0
			advance()
			continue
		}
		// Bound pending + unacknowledged work. A full subject never acquires
		// additional authority. Release the SQL lease for the next turn.
		if item.Pool != "" {
			s, e := b.JS.Stream(ctx, "WORK")
			if e == nil {
				var info *jetstream.StreamInfo
				info, e = s.Info(ctx, jetstream.WithSubjectFilter(item.Subject))
				if e == nil && info.State.Subjects[item.Subject] >= d.limit {
					d.brokerBlocked = true
					advance()
					if err = b.DB.DeferDelivery(ctx, b.Service, item); err != nil {
						return store.Delivery{}, err
					}
					continue
				}
			}
			if e != nil {
				advance()
				if d.shared != nil {
					// No publish occurred. Let a healthy owner take this delivery.
					release, stop := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
					defer stop()
					e = errors.Join(e, b.DB.DeferDelivery(release, b.Service, item))
				}
				return store.Delivery{}, e
			}
		}
		// Only eligible dispatches compete. No database transaction or gate
		// mutex is held across broker I/O. Keep this wait well within the
		// five second delivery lease. A deferral preserves the dispatch ID.
		if d.gate != nil {
			before := time.Now()
			wait, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			if d.shared != nil {
				err = d.shared.acquire(wait, d.slot, epoch)
			} else {
				err = d.gate.Acquire(wait, b.Service.Tenant)
			}
			if err == nil {
				err = ctx.Err()
			}
			cancel()
			d.waited = time.Since(before)
			expired := errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
			if err == nil && d.shared != nil {
				err = b.DB.CheckDelivery(ctx, b.Service, item)
			}
			if err != nil {
				advance()
				if expired {
					d.quotaBlocked = true
					err = nil
				}
				// No publish has been attempted. Release only our own lease
				// even if the parent dispatch deadline has just expired.
				release, stop := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
				defer stop()
				return store.Delivery{}, errors.Join(err, b.DB.DeferDelivery(release, b.Service, item))
			}
		}
		if err = b.publish(ctx, item, nil); err != nil {
			advance()
			return store.Delivery{}, err
		}
		q.credit -= q.Cost
		if q.credit < q.Cost {
			advance()
		}
		return item, nil
	}
	return store.Delivery{}, nil
}
func (d *Dispatcher) Run(ctx context.Context, onError func(error)) {
	for ctx.Err() == nil {
		item, err := d.Dispatch(ctx)
		if err == nil && item.ID != "" {
			continue
		}
		wait := 15 * time.Millisecond
		if err != nil && !errors.Is(err, context.Canceled) {
			onError(err)
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
