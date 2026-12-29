package store

import (
	"context"
	"errors"
	"maps"
	"slices"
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
	case "human", "wait":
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
		if n.Kind == "wait" {
			return w.subscribe(s, n, v, id, current)
		}
		a := Assignment{Run: w.run, Visit: v.ID, CaseID: id, Kind: w.Pack.AssignmentKind(n.Assign), Unit: unit, Actions: slices.Sorted(maps.Keys(n.Edges)), Release: s.Digest}
		// Bind policy results and receipt references to the same review
		// digest as the current document. Never project worker payloads.
		a.Context = Object{}
		for node, out := range s.Outputs {
			if !w.reducer.Plan.Visible(v.Node, node) {
				continue
			}
			switch w.reducer.Plan.Step(node).Kind {
			case "decision", "wait":
				a.Context[node] = out
			}
		}
		policy := w.Pack.HumanPolicy()
		if policy == nil {
			return w.reducer.Block(s, "INVALID_SCHEMA"), nil
		}
		a.Amount, a.Currency = policy.Terms(v.Input)
		reminder, escalate := policy.Schedule()
		if reminder <= 0 || escalate <= reminder {
			return w.reducer.Block(s, "INVALID_SCHEMA"), nil
		}
		if !w.Pack.ValidAssignment(a.Kind, a.Amount, a.Currency) {
			return w.reducer.Block(s, "INVALID_SCHEMA"), nil
		}
		task := w.ID()
		missing, err := w.openHuman(w.ctx, w.tx, w.p, task, a)
		if errors.Is(err, ErrEvidence) {
			return w.reducer.Block(s, "MISSING_EVIDENCE"), nil
		}
		if err != nil {
			return s, err
		}
		if missing {
			return w.reducer.Block(s, "MISSING_MANAGER"), nil
		}
		w.event(&s, "HUMAN_OPENED", Object{"taskId": task, "visit": v.ID})
		if err = w.timer(v, "reminder", reminder, ""); err != nil {
			return s, err
		}
		return s, w.timer(v, "escalate", escalate, "")
	}
	return s, kernel.ErrConflict
}

func (db Store) finishHuman(ctx context.Context, tx pgx.Tx, p Principal, h human, action string) error {
	a := h.evidence
	r, err := lockState(ctx, tx, p, a.Run, execution)
	if err != nil {
		return err
	}
	if !r.state.Waiting(a.Visit) || r.state.Digest != a.Release {
		return kernel.ErrConflict
	}
	if err = db.checkWindow(ctx, tx, p, a.Run); err != nil {
		return err
	}
	r.state.Pending = a.Visit
	plan, err := db.loadPlan(ctx, tx, p, r.release)
	if err != nil {
		return err
	}
	w := db.transition(ctx, tx, p, a.Run, plan)
	next, err := w.resume(r.state, action, Object{"action": action})
	if err != nil {
		return err
	}
	return db.persistTransition(ctx, tx, p, a.Run, r, next)
}
