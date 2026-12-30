package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

// Tick claims a due generation or a settled child barrier under the run
// lock. A crash before commit leaves the same generation eligible.
func (db Store) Tick(ctx context.Context, p Principal) error {
	var sweep timerSweep
	if err := db.tick(ctx, p, &sweep); err != nil || sweep.selected != "" {
		return err
	}
	return db.alertSignal(ctx, p)
}

func (db Store) alertSignal(ctx context.Context, p Principal) error {
	if db.Pack.SignalSource() == "" {
		return nil
	}
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		now := db.now()
		// Surface aged unmatched facts once without disclosing payloads.
		source := db.Pack.SignalSource()
		var event string
		err := tx.QueryRow(ctx, `UPDATE wf.signals SET alerted_at=$3 WHERE tenant=$1 AND ns=$2 AND source=$5 AND message_id=(
 SELECT message_id FROM wf.signals WHERE tenant=$1 AND ns=$2 AND source=$5 AND consumed_by IS NULL AND alerted_at IS NULL AND received_at<=$4 ORDER BY received_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING message_id`, p.Tenant, p.Namespace, now, now.Add(-24*time.Hour), source).Scan(&event)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		alert := db.ID()
		_, err = tx.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, alert, "notify.v1."+p.Tenant+".human", Object{"kind": "unmatched", "id": alert, "namespace": p.Namespace, "eventId": event})
		return err
	})
}

type timerSweep struct {
	selected   string
	generation int64
	skipped    []string
}

func (db Store) tick(ctx context.Context, p Principal, sweep *timerSweep) error {
	if p.Pool != "" {
		return ErrDenied
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		sweep.selected = ""
		// This is a scheduling hint, never an authorization or plan binding.
		reader := hash(db.Pack.ID() + "\x00" + db.Pack.Studio().Version)
		var id, run, visit, kind string
		var due time.Time
		now := db.now()
		err := tx.QueryRow(ctx, `SELECT t.id,t.run_id,t.visit_id,t.kind,t.due_at,r.revision FROM wf.timers t JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.id <> ALL(COALESCE($5::text[], ARRAY[]::text[])) AND t.fired_at IS NULL AND NOT t.cancelled AND r.state IN ('RUNNING','WAITING','COMPENSATING')
 AND EXISTS(SELECT 1 FROM wf.visits v WHERE (v.tenant,v.ns,v.run_id,v.id)=(t.tenant,t.ns,t.run_id,t.visit_id) AND v.state='WAITING')
 AND NOT `+closedWindow("t.run_id", "$3")+`
 AND NOT EXISTS(SELECT FROM wf.sweep_retry x WHERE (x.tenant,x.ns,x.lane,x.item,x.generation)=(t.tenant,t.ns,'timer',t.id,r.revision) AND x.retry_at>$3)
 AND (t.deferred_reader IS DISTINCT FROM $4 OR t.reader_retry_at<=$3)
 AND (t.due_at<=$3 OR (t.kind='children' AND NOT t.restart_pending AND NOT EXISTS(
 SELECT 1 FROM wf.children c JOIN wf.runs child ON (c.tenant,c.ns,c.child_id)=(child.tenant,child.ns,child.id)
 WHERE (c.tenant,c.ns,c.run_id,c.visit_id)=(t.tenant,t.ns,t.run_id,t.visit_id) AND child.state IN ('RUNNING','WAITING','PAUSING','PAUSED'))))
 ORDER BY GREATEST(t.due_at,t.reader_retry_at),t.due_at,t.id LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, p.Tenant, p.Namespace, now, reader, sweep.skipped).Scan(&id, &run, &visit, &kind, &due, &sweep.generation)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		sweep.selected = id
		r, err := lockState(ctx, tx, p, run, execution)
		if err != nil {
			return err
		}
		if !r.state.Waiting(visit) && !(r.state.Status == "COMPENSATING" && r.state.Pending == visit && r.state.Visits[visit].State == "WAITING") {
			return ErrEvidence
		}
		r.state.Pending = visit
		plan, err := db.readPlan(ctx, tx, p, r.release, r.state.Digest)
		// A later window or compensation may open a separately pinned
		// release after restart. Apply the same reader retry policy to it.
		if err == nil {
			v := r.state.Visits[visit]
			ref := ""
			if kind == "undo" && len(r.state.Undo) > 0 {
				top := r.state.Undo[len(r.state.Undo)-1]
				ref = plan.Step(forwardVisit(r.state, top).Node).Compensate
			} else if items, ok := v.Input["items"].([]any); kind == "children" && ok && v.Spawned > 0 && v.Spawned < len(items) && now.Before(due) {
				ref = plan.Step(v.Node).Uses
			}
			if digest, ok := strings.CutPrefix(ref, "release:"); ok {
				_, _, err = db.pinnedChild(ctx, tx, p, digest)
				if errors.Is(err, ErrHidden) {
					err = errBrokenPin
				}
			}
		}
		if errors.Is(err, errReaderMissing) {
			// Leave the wait and its original deadline intact. Another pack
			// can handle it immediately. Retry the same reader after backoff.
			if _, e := tx.Exec(ctx, `UPDATE wf.timers SET deferred_reader=$5,reader_retry_at=$6
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND fired_at IS NULL AND NOT cancelled`, p.Tenant, p.Namespace, run, visit, reader, now.Add(30*time.Second)); e != nil {
				return e
			}
			for _, e := range r.state.Events {
				if e.Type == "PINNED_READER_REQUIRED" && e.Data["visit"] == visit {
					return nil
				}
			}
			next := r.state
			db.event(&next, "PINNED_READER_REQUIRED", Object{"visit": visit})
			alert := db.ID()
			if _, e := tx.Exec(ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", p.Tenant, p.Namespace, alert, "notify.v1."+p.Tenant+".human", Object{"kind": "reader_required", "id": alert, "namespace": p.Namespace, "runId": run, "visit": visit}); e != nil {
				return e
			}
			return db.persistTransition(ctx, tx, p, run, r, next)
		}
		if errors.Is(err, errBrokenPin) {
			// Retire this visit atomically with the incident. A stranded
			// timer would keep the unique signal correlation occupied.
			if _, err := tx.Exec(ctx, `UPDATE wf.timers SET cancelled=true
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND fired_at IS NULL AND NOT cancelled`, p.Tenant, p.Namespace, run, visit); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE wf.human_task SET status='INCIDENT',revision=revision+1
 WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 AND status IN ('PENDING','CLAIMED')`, p.Tenant, p.Namespace, run, visit); err != nil {
				return err
			}
			if kind == "children" {
				if err := db.transition(ctx, tx, p, run, nil).cancelChildren(visit); err != nil {
					return err
				}
			}
			next := (kernel.Reducer{ID: db.ID}).Block(r.state, "PINNED_PLAN_UNAVAILABLE")
			return db.persistTransition(ctx, tx, p, run, r, next)
		}
		if err != nil {
			return err
		}
		w := db.transition(ctx, tx, p, run, plan)
		if v := r.state.Visits[visit]; kind == "children" {
			if plan.Step(v.Node).Control {
				if e := r.prepareCut(ctx, tx, p, run, nil); e != nil {
					return e
				}
			}
			if e := w.verifyBatch(r.state, v, plan.Node(v.Node)); e != nil {
				if !errors.Is(e, ErrEvidence) {
					return e
				}
				next := w.reducer.Block(r.state, "MISSING_EVIDENCE")
				return db.persistTransition(ctx, tx, p, run, r, next)
			}
		}
		if v := r.state.Visits[visit]; kind == "children" && plan.Step(v.Node).Control && now.Before(due) && db.WorkflowRecovery && db.ContinueAfter >= 4 && r.count(r.state) >= db.ContinueAfter && r.state.Status == "WAITING" {
			if cut, e := w.autoBarrier(r); cut || e != nil {
				return e
			}
		}
		if v := r.state.Visits[visit]; kind == "children" && now.Before(due) && plan.Step(v.Node).Restarts > 0 {
			next, held, e := w.holdFailure(r.state, id)
			if e != nil {
				return e
			}
			if held {
				return db.persistTransition(ctx, tx, p, run, r, next)
			}
		}
		// A window is a checkpoint, not a new parent deadline. Keep the
		// original timer until the last window settles.
		if v := r.state.Visits[visit]; kind == "children" && v.Spawned > 0 && now.Before(due) {
			if items, ok := v.Input["items"].([]any); ok && v.Spawned < len(items) {
				next, e := w.children(r.state, false)
				if e != nil {
					return e
				}
				return db.persistTransition(ctx, tx, p, run, r, next)
			}
		}
		tag, err := tx.Exec(ctx, "UPDATE wf.timers SET fired_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3 AND fired_at IS NULL AND NOT cancelled", p.Tenant, p.Namespace, id, now)
		if err != nil || tag.RowsAffected() != 1 {
			return err
		}
		s := r.state
		db.event(&s, "TIMER_FIRED", Object{"visit": visit, "kind": kind})
		switch kind {
		case "undo":
			s, err = w.startUndo(s, due)
		case "timeout":
			s, err = w.resume(s, "timeout", Object{})
		case "children":
			s, err = w.children(s, !now.Before(due))
		case "reminder", "escalate":
			s, err = w.notify(s, kind)
		default:
			return kernel.ErrConflict
		}
		if err != nil {
			return err
		}
		return db.saveProgress(ctx, tx, p, run, r, plan, s)
	})
	return db.backoff(ctx, p, "timer", *sweep, err)
}

func (w transition) notify(s kernel.State, kind string) (kernel.State, error) {
	t, ns := w.p.Tenant, w.p.Namespace
	var id string
	err := w.tx.QueryRow(w.ctx, "SELECT id FROM wf.human_task WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND visit_id=$4 FOR UPDATE", t, ns, w.run, s.Pending).Scan(&id)
	if err != nil {
		return s, err
	}
	h, err := loadHuman(w.ctx, w.tx, identity{Principal: w.p, pack: w.Pack}, id, true)
	if err != nil && err != kernel.ErrConflict && err != ErrEvidence && err != pgx.ErrNoRows {
		return s, err
	}
	eligible := err == nil && w.Pack.HasReaders(h.evidence.Kind) && (h.Status == "CLAIMED" || h.Status == "PENDING")
	if kind == "escalate" && eligible {
		eligible = false
		if h.evidence.Kind == "manager" {
			var boss, role string
			err = w.tx.QueryRow(w.ctx, `SELECT b.actor,b.role FROM wf.member m JOIN wf.member b
 ON (b.tenant,b.ns,b.actor)=(m.tenant,m.ns,m.manager)
 WHERE m.tenant=$1 AND m.ns=$2 AND m.actor=$3 AND m.active AND b.active FOR SHARE`, t, ns, h.owner).Scan(&boss, &role)
			if err != nil && err != pgx.ErrNoRows {
				return s, err
			}
			if boss != "" && boss != h.owner {
				h.owner = boss
				h.escalated = true
				i := identity{Principal: Principal{Tenant: t, Namespace: ns, Actor: boss, Role: role}, pack: w.Pack, domain: t + "/" + ns}
				_, err = w.qualify(w.ctx, w.tx, i, h)
				if err != nil && err != ErrDenied && err != kernel.ErrConflict && err != pgx.ErrNoRows {
					return s, err
				}
				eligible = err == nil
			}
		}
		if eligible {
			_, err = w.tx.Exec(w.ctx, "UPDATE wf.human_task SET assignee=$4,escalated=true,revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3", t, ns, id, h.owner)
			if err != nil {
				return s, err
			}
		}
	}
	if !eligible {
		_, err = w.tx.Exec(w.ctx, "UPDATE wf.human_task SET status='INCIDENT',revision=revision+1 WHERE tenant=$1 AND ns=$2 AND id=$3", t, ns, id)
		return w.reducer.Block(s, "ASSIGNMENT_BLOCKED"), err
	}
	event := w.ID()
	body := Object{"id": event, "taskId": id, "namespace": ns, "kind": kind}
	w.event(&s, "HUMAN_NOTIFICATION", body)
	_, err = w.tx.Exec(w.ctx, "INSERT INTO wf.outbox(tenant,ns,id,subject,envelope) VALUES($1,$2,$3,$4,$5)", t, ns, event, "notify.v1."+t+".human", body)
	return s, err
}
