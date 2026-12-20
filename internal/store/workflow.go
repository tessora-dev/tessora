package store

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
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
	if s.Status != "WAITING" {
		return s, nil
	}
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
		a := Assignment{Run: w.run, Visit: v.ID, CaseID: id, Kind: "manager", Unit: unit, Actions: slices.Sorted(maps.Keys(n.Edges)), Release: s.Digest}
		// Bind policy results and receipt references to the same review
		// digest as the current document. Never project worker payloads.
		a.Context = Object{}
		for node, out := range s.Outputs {
			switch w.reducer.Plan.Step(node).Kind {
			case "decision", "wait":
				a.Context[node] = out
			}
		}
		if n.Assign == "procurementGroup" {
			a.Kind = "buyer"
		}
		a.Amount, _ = v.Input["amount"].(string)
		a.Currency, _ = v.Input["currency"].(string)
		amount, err := strconv.ParseUint(a.Amount, 10, 63)
		if err != nil || strconv.FormatUint(amount, 10) != a.Amount || a.Currency != "TWD" {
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
		if err = w.timer(v, "reminder", 24*time.Hour, ""); err != nil {
			return s, err
		}
		return s, w.timer(v, "escalate", 48*time.Hour, "")
	}
	return s, kernel.ErrConflict
}

func (db Store) finishHuman(ctx context.Context, tx pgx.Tx, p Principal, h human, action string) error {
	a := h.evidence
	r, err := lockRun(ctx, tx, p, a.Run)
	if err != nil {
		return err
	}
	if r.state.Pending != a.Visit || r.state.Digest != a.Release {
		return kernel.ErrConflict
	}
	plan, err := loadPlan(ctx, tx, p, r.release)
	if err != nil {
		return err
	}
	w := db.transition(ctx, tx, p, a.Run, plan)
	next, err := w.resume(r.state, action, Object{"action": action})
	if err != nil {
		return err
	}
	return db.persist(ctx, tx, p, a.Run, r.state, next)
}
