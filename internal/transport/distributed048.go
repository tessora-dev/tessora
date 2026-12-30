package transport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The coordinator is a trusted part of the scheduler, never of a worker.
// Only slot numbers and rate/lease accounting cross the tenant boundary.
type DistributedGate struct {
	pool                    *pgxpool.Pool
	policy, boot, namespace string
	local                   *FairGate
}

type grantState struct {
	Virtual, Next int64
	Slots         []grantSlot
}
type grantSlot struct {
	Owner                                      string
	Epoch, Until, Demand, Finish, Next, Grants int64
}

// Install a durable mode pin. A restarted host cannot silently drop the
// distributed flag, change its policy or split the cohort by changing names.
// The first transition from local requires a drained, offline installation.
func OpenDispatchGate(ctx context.Context, b Broker, local *FairGate, raw, mode string, names []string) (*DistributedGate, error) {
	if mode != "" && mode != "1" {
		return nil, store.ErrDenied
	}
	if mode == "1" && (local == nil || len(names) < 2 || raw == "") {
		return nil, store.ErrDenied
	}
	pool := b.DB.Pool
	if pool == nil {
		return nil, store.ErrDenied
	}
	if mode == "1" {
		ordered := slices.Clone(names)
		slices.Sort(ordered)
		if names[0] != b.Service.Tenant || !slices.Equal(ordered, local.order) {
			return nil, store.ErrDenied
		}
	}
	ctxOpen, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var installed bool
	if err := pool.QueryRow(ctxOpen, "SELECT to_regclass('wf_security.dispatch_gate') IS NOT NULL").Scan(&installed); err != nil {
		return nil, err
	}
	if !installed {
		if mode != "" {
			return nil, store.ErrDenied
		}
		return nil, nil // old, non-distributed deployment
	}
	policy := "local"
	state := grantState{}
	if mode == "1" {
		rates := make([][2]int64, len(local.order))
		for i, name := range local.order {
			l := local.lanes[name]
			rates[i] = [2]int64{l.weight, int64(l.interval)}
		}
		data, err := json.Marshal([]any{"dispatch/v1", b.Service.Namespace, names, raw, local.interval, rates})
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		policy = hex.EncodeToString(sum[:])
		state.Slots = make([]grantSlot, len(local.order))
	}
	initial, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	if _, err = pool.Exec(ctxOpen, `INSERT INTO wf_security.dispatch_gate(tenant,ns,policy,state)
 VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, b.Service.Tenant, b.Service.Namespace, policy, initial); err != nil {
		return nil, err
	}
	var saved grantState
	var now time.Time
	err = pool.QueryRow(ctxOpen, `SELECT state,clock_timestamp() FROM wf_security.dispatch_gate WHERE singleton AND tenant=$1 AND ns=$2 AND policy=$3`, b.Service.Tenant, b.Service.Namespace, policy).Scan(&saved, &now)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, store.ErrDenied
	}
	if err != nil || mode == "" {
		return nil, err
	}
	if !saved.valid(len(local.order), now.UnixMicro()) {
		return nil, store.ErrEvidence
	}
	// Reserve a small pool for coordination. A blocked primary task queue
	// must not exhaust all connections available to the other slots.
	cfg := pool.Config()
	cfg.MinConns = 0
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "1500ms"
	cfg.ConnConfig.RuntimeParams["lock_timeout"] = "200ms"
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = "1000ms"
	coordinator, err := pgxpool.NewWithConfig(ctxOpen, cfg)
	if err != nil {
		return nil, err
	}
	if err = coordinator.Ping(ctxOpen); err != nil {
		coordinator.Close()
		return nil, err
	}
	context.AfterFunc(ctx, coordinator.Close)
	return &DistributedGate{pool: coordinator, policy: policy, namespace: b.Service.Namespace, boot: rand.Text(), local: local}, nil
}

func (s *grantState) valid(size int, now int64) bool {
	if s.Virtual < 0 || s.Next < 0 || s.Next > now+1000000 || len(s.Slots) != size {
		return false
	}
	for _, l := range s.Slots {
		if l.Owner == "" && l != (grantSlot{}) || l.Owner != "" && l.Until == 0 ||
			l.Until > now+leaseUS || l.Demand > now+demandUS || l.Next > now+1000000 ||
			l.Finish-s.Virtual > tagUnit || l.Finish < 0 || l.Epoch < 0 || l.Next < 0 || l.Grants < 0 || l.Until < 0 || l.Demand < 0 ||
			(l.Owner == "") != (l.Epoch == 0) || l.Demand > l.Until {
			return false
		}
	}
	return true
}

// One short row lock, no waiting for clocks, task rows or broker I/O in
// the transaction. Sample database time AFTER lock acquisition. An ambiguous
// commit burns capacity and never authorizes a publish.
func (g *DistributedGate) update(ctx context.Context, change func(*grantState, int64) (bool, error)) error {
	return pgx.BeginFunc(ctx, g.pool, func(tx pgx.Tx) error {
		var s grantState
		if err := tx.QueryRow(ctx, `SELECT state FROM wf_security.dispatch_gate WHERE singleton AND policy=$1 FOR UPDATE`, g.policy).Scan(&s); err != nil {
			return err
		}
		var now time.Time
		if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
			return err
		}
		if !s.valid(len(g.local.order), now.UnixMicro()) {
			return store.ErrEvidence
		}
		dirty, err := change(&s, now.UnixMicro())
		if err != nil || !dirty {
			return err
		}
		if !s.valid(len(g.local.order), now.UnixMicro()) {
			return store.ErrEvidence
		}
		tag, err := tx.Exec(ctx, `UPDATE wf_security.dispatch_gate SET state=$1 WHERE singleton AND policy=$2`, s, g.policy)
		if err == nil && tag.RowsAffected() != 1 {
			return store.ErrStale
		}
		return err
	})
}

// Even the shortest remaining lease at dispatch start exceeds the
// two-second Round budget. Renew again when committing a grant.
const leaseUS = int64(3000000)
const demandUS = int64(100000)

func micros(d time.Duration) int64 { return (d + time.Microsecond - 1).Microseconds() }

// Elect per slot before taking an outbox item. A stalled database lane or
// broker cannot keep the lease alive via a detached heartbeat.
func (g *DistributedGate) claim(ctx context.Context, i int) (int64, error) {
	var epoch int64
	err := g.update(ctx, func(s *grantState, now int64) (bool, error) {
		l := &s.Slots[i]
		if l.Until > now && l.Owner != g.boot {
			return false, nil
		}
		if l.Until <= now {
			l.Owner = g.boot
			l.Epoch++
			l.Demand = 0
		}
		epoch = l.Epoch
		if l.Until-now > leaseUS*3/4 {
			return false, nil
		}
		l.Until = now + leaseUS
		return true, nil
	})
	return epoch, err
}

// Keep only bounded-lived demand. A dead waiter costs at most one demand
// interval. Only the owner of the winning slot may consume its turn.
func (g *DistributedGate) acquire(ctx context.Context, i int, epoch int64) error {
	for {
		var granted bool
		var delay time.Duration
		err := g.update(ctx, func(s *grantState, now int64) (bool, error) {
			l := &s.Slots[i]
			if l.Owner != g.boot || epoch != l.Epoch || l.Until <= now {
				return false, store.ErrStale
			}
			dirty := l.Demand <= now+demandUS/2
			if dirty {
				l.Demand = min(now+demandUS, l.Until)
			}
			due := max(s.Next, l.Next)
			delay = min(30*time.Millisecond, max(2*time.Millisecond, time.Duration(due-now)*time.Microsecond))
			if due > now {
				return dirty, nil
			}
			slots := make([]GrantLane048, len(s.Slots))
			for j, x := range s.Slots {
				slots[j] = GrantLane048{Weight: int(g.local.lanes[g.local.order[j]].weight), Finish: x.Finish, Eligible: x.Demand > now && x.Next <= now}
			}
			next, v, f, err := Choose048(s.Virtual, slots)
			if err != nil || next != i {
				return dirty, err
			}
			s.Virtual = v
			s.Next = now + micros(g.local.interval)
			l.Finish = f
			l.Next = now + micros(g.local.lanes[g.local.order[i]].interval)
			l.Demand = 0
			l.Until = now + leaseUS
			l.Grants++
			granted = true
			return true, nil
		})
		if err != nil || granted {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Clear a cancelled waiter promptly. A failing publisher relinquishes
// ownership instead of indefinitely renewing a broken lane. The durable
// rate clocks and virtual finish tag are never refunded.
func (g *DistributedGate) withdraw(ctx context.Context, i int, epoch int64, failed bool) error {
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 250*time.Millisecond)
	defer cancel()
	return g.update(clean, func(s *grantState, now int64) (bool, error) {
		l := &s.Slots[i]
		if l.Owner != g.boot || l.Epoch != epoch {
			return false, nil
		}
		l.Demand = 0
		if failed {
			l.Until = min(l.Until, now)
		}
		return true, nil
	})
}

func NewDistributedLane(b Broker, g *DistributedGate, limit uint64) (*TenantScheduler, error) {
	if g == nil || g.namespace != b.Service.Namespace {
		return nil, store.ErrDenied
	}
	i, found := slices.BinarySearch(g.local.order, b.Service.Tenant)
	if !found {
		return nil, fmt.Errorf("unknown dispatch slot: %w", store.ErrDenied)
	}
	s, err := NewFairLane(b, g.local, limit)
	if err != nil {
		return nil, err
	}
	d := s.lanes[0].dispatcher
	d.shared = g
	d.slot = i
	return s, nil
}
