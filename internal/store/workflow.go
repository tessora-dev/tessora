package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
)

type transition struct {
	Store
	ctx     context.Context
	tx      pgx.Tx
	p       Principal
	run     string
	reducer kernel.Reducer
}

func (db Store) transition(ctx context.Context, tx pgx.Tx, p Principal, run string, plan *compiler.Plan) transition {
	return transition{db, ctx, tx, p, run, kernel.Reducer{Plan: plan, Now: db.now(), ID: db.ID}}
}

func (w transition) timer(v kernel.Visit, kind string, d time.Duration, key string) error {
	_, err := w.tx.Exec(w.ctx, `INSERT INTO wf.timers(tenant,ns,id,run_id,visit_id,kind,generation,due_at,correlation)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''))`, w.p.Tenant, w.p.Namespace, w.ID(), w.run, v.ID, kind, v.Ordinal, w.reducer.Now.Add(d), key)
	return err
}

func (w transition) resume(s kernel.State, edge string, out Object) (kernel.State, error) {
	_, err := w.tx.Exec(w.ctx, `UPDATE wf.timers SET cancelled=true WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND fired_at IS NULL`, w.p.Tenant, w.p.Namespace, w.run, s.Pending)
	if err != nil {
		return s, err
	}
	next, err := w.reducer.Resume(s, s.Pending, edge, out)
	if err != nil {
		return s, err
	}
	return w.enter(next)
}

// Register waits and consume already available facts before committing the run.
// The reducer bounds the chain, including returns through empty maps.
func (w transition) enter(s kernel.State) (kernel.State, error) {
	opened := s.Opened
	s.Opened = nil
	// A threshold may close a subscription and immediately re-enter the same
	// correlation on the next loop iteration. Release the old slot first.
	if len(opened) > 0 {
		var cancelled []string
		for id, v := range s.Visits {
			if v.State == "CANCELLED" {
				cancelled = append(cancelled, id)
			}
		}
		if len(cancelled) > 0 {
			if _, err := w.tx.Exec(w.ctx, "UPDATE wf.timers SET cancelled=true WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=ANY($4::text[]) AND NOT cancelled AND fired_at IS NULL", w.p.Tenant, w.p.Namespace, w.run, cancelled); err != nil {
				return s, err
			}
		}
	}
	for _, id := range opened {
		if !s.Waiting(id) {
			continue
		}
		s.Pending = id
		var err error
		s, err = w.open(s)
		if err != nil {
			return s, err
		}
	}
	s.SelectWait()
	return s, nil
}

func (w transition) open(s kernel.State) (kernel.State, error) {
	v := s.Visits[s.Pending]
	n := compiler.Node(w.reducer.Plan.Step(v.Node))
	switch n.Kind {
	case "call", "map":
		return w.spawn(s, n, v)
	case "human":
		// A wait that a module serves. Without its handler the node cannot open.
		return w.handle(s, func(h WaitHandler, wait *Wait) error { return h.Open(wait) })
	case "wait":
		if n.Reply != nil {
			return w.openReply(s, n, v)
		}
		id, _ := s.Input["caseId"].(string)
		rev, _ := s.Input["revision"].(float64)
		var current int64
		var unit string
		err := w.tx.QueryRow(w.ctx, `SELECT c.revision,m.unit FROM wf.case_record c JOIN wf.member m ON
 (c.tenant,c.ns,c.owner_id)=(m.tenant,m.ns,m.actor) WHERE c.tenant=$1 AND c.ns=$2 AND c.id=$3 AND c.status='ACTIVE' AND m.active FOR SHARE`, w.p.Tenant, w.p.Namespace, id).Scan(&current, &unit)
		if err == pgx.ErrNoRows || err == nil && float64(current) != rev {
			return w.reducer.Block(s, "MISSING_EVIDENCE"), nil
		}
		if err != nil {
			return s, err
		}
		return w.subscribe(s, n, v, id, current)
	}
	return s, kernel.ErrConflict
}

// handle gives the pending visit to the handler that the binary registered
// for its kind of node, inside the run's transaction.
func (w transition) handle(s kernel.State, call func(WaitHandler, *Wait) error) (kernel.State, error) {
	v := s.Visits[s.Pending]
	n := compiler.Node(w.reducer.Plan.Step(v.Node))
	h := w.Waits[n.Kind]
	if h == nil {
		return w.reducer.Block(s, "INVALID_SCHEMA"), nil
	}
	wait := &Wait{Ctx: w.ctx, Tx: w.tx, DB: w.Store, Principal: w.p, Run: w.run, Visit: v, Node: n, Plan: w.reducer.Plan, State: s, w: w}
	if err := call(h, wait); err != nil {
		return s, err
	}
	return wait.State, nil
}

// reply answers a waiting visit on the named edge and continues the run, in
// the caller's transaction. The release is the one the wait was opened under.
func (db Store) reply(ctx context.Context, tx pgx.Tx, p Principal, run, visit, release, edge string, out Object) error {
	r, err := lockState(ctx, tx, p, run, execution)
	if err != nil {
		return err
	}
	if !r.state.Waiting(visit) || r.state.Digest != release {
		return kernel.ErrConflict
	}
	if err = db.checkWindow(ctx, tx, p, run); err != nil {
		return err
	}
	r.state.Pending = visit
	plan, err := db.loadPlan(ctx, tx, p, r.release)
	if err != nil {
		return err
	}
	w := db.transition(ctx, tx, p, run, plan)
	next, err := w.resume(r.state, edge, out)
	if err != nil {
		return err
	}
	return db.persistTransition(ctx, tx, p, run, r, next)
}
