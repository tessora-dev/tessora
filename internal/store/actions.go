package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

func (db Store) Renew(ctx context.Context, p Principal, key, id, attempt string, epoch int) (time.Time, error) {
	return db.renew(ctx, p, nil, key, id, attempt, epoch)
}

// renew serves the legacy HTTP binding and, with a session, the Runtime
// protocol. The Runtime rules are in runtime.go.
func (db Store) renew(ctx context.Context, p Principal, session *RuntimeRef, key, id, attempt string, epoch int) (time.Time, error) {
	if p.Pool == "" || !slices.Contains(db.Pack.Pools(), p.Pool) {
		return time.Time{}, ErrDenied
	}
	body := []any{attempt, epoch}
	if session != nil {
		body = append(body, session.Instance, session.Session)
	}
	return command(ctx, db, p, "renew", id, key, body, func(tx pgx.Tx) (time.Time, error) {
		if err := admitRenew(ctx, tx, p, session); err != nil {
			return time.Time{}, err
		}
		var run string
		err := tx.QueryRow(ctx, "SELECT run_id FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND id=$3 AND pool=$4", p.Tenant, p.Namespace, id, p.Pool).Scan(&run)
		if err != nil {
			return time.Time{}, err
		}
		r, err := lockState(ctx, tx, p, run, singleEvent)
		if err != nil {
			return time.Time{}, err
		}
		if r.state.Status != "RUNNING" {
			return time.Time{}, ErrStale
		}
		if err = db.checkWindow(ctx, tx, p, run); err != nil {
			return time.Time{}, err
		}
		if err := held(ctx, tx, p, session, id, epoch); err != nil {
			return time.Time{}, err
		}
		if err := workerGrant(ctx, tx, p, id, attempt, epoch); err != nil {
			return time.Time{}, err
		}
		var until time.Time
		err = tx.QueryRow(ctx, `UPDATE wf.attempts a SET expires_at=clock_timestamp()+$7::interval
 FROM wf.tasks t WHERE (t.tenant,t.ns,t.id,t.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 AND t.tenant=$1 AND t.ns=$2 AND t.id=$3 AND t.state='RUNNING' AND a.id=$4 AND a.epoch=$5
 AND a.worker_id=$6 AND a.disposition IS NULL AND a.expires_at>clock_timestamp() RETURNING a.expires_at`, p.Tenant, p.Namespace, id, attempt, epoch, p.Actor, db.Lease(p.Pool)).Scan(&until)
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, ErrStale
		}
		if err != nil {
			return time.Time{}, err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.grants SET expiry=$4 WHERE tenant=$1 AND ns=$2 AND attempt=$3 AND action='dispatch'", p.Tenant, p.Namespace, attempt, until)
		if err != nil {
			return time.Time{}, err
		}
		_, err = tx.Exec(ctx, "UPDATE wf.tasks SET due_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id, until)
		return until.UTC(), err
	})
}

func (db Store) Action(ctx context.Context, p Principal, key, id, action, reason string, revision int) (Run, error) {
	if p.Pool != "" {
		return Run{}, ErrDenied
	}
	db.permitMaintenance = action == "cancel"
	return command(ctx, db, p, "action", id, key, []any{action, reason, revision}, func(tx pgx.Tx) (Run, error) {
		mode := execution
		if action == "pause" || action == "resume" {
			mode = singleEvent
		}
		r, err := lockState(ctx, tx, p, id, mode)
		if err != nil {
			return Run{}, err
		}
		var child bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM wf.children WHERE tenant=$1 AND ns=$2 AND child_id=$3)", p.Tenant, p.Namespace, id).Scan(&child); err != nil {
			return Run{}, err
		}
		if child || r.state.Service != "" {
			return Run{}, ErrDenied
		}
		if r.revision != revision {
			return Run{}, kernel.ErrConflict
		}
		s := r.state
		switch {
		case action == "resume" && s.Status == "PAUSED":
			s, err = db.switchTree(ctx, tx, p, id, r, false, 0, map[string]bool{})
		case action == "pause" && (s.Status == "WAITING" || s.Status == "RUNNING"):
			s, err = db.switchTree(ctx, tx, p, id, r, true, 0, map[string]bool{})
		case action == "cancel" && (s.Status == "WAITING" || s.Status == "RUNNING" || s.Status == "PAUSING" || s.Status == "PAUSED"):
			s = kernel.Cancel(s)
			_, err = tx.Exec(ctx, `UPDATE wf.attempts a SET disposition='CANCELLED' FROM wf.tasks t
 WHERE (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id) AND t.tenant=$1 AND t.ns=$2 AND t.run_id=$3 AND a.disposition IS NULL`, p.Tenant, p.Namespace, id)
		default:
			return Run{}, kernel.ErrConflict
		}
		if err != nil {
			return Run{}, err
		}
		status := s.Status
		if needsUndo(s) {
			status = "COMPENSATING"
		}
		db.event(&s, "RUN_"+status, Object{"action": action})
		return Run{id, status, r.revision + 1}, db.persistTransition(ctx, tx, p, id, r, s)
	})
}

func settle(ctx context.Context, tx pgx.Tx, p Principal, id string, s *kernel.State) error {
	// A just-released partial join may have cancelled attempts whose SQL
	// dispositions will be closed later in this transaction by persist.
	cancelled := []string{}
	for id, t := range s.Tasks {
		if t.State == "CANCELLED" {
			cancelled = append(cancelled, id)
		}
	}
	var active bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wf.tasks t JOIN wf.attempts a ON
 (t.tenant,t.ns,t.id,t.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.run_id=$3 AND a.disposition IS NULL AND t.id<>ALL($4::text[]))`, p.Tenant, p.Namespace, id, cancelled).Scan(&active)
	if active {
		s.Status = "PAUSING"
	} else {
		s.Status = "PAUSED"
	}
	return err
}

// switchTree holds every live parent before its children, with one commit
// for the root, descendants and rotated dispatch IDs. Unlike a leaf's
// asynchronous pause, a tree never enters a half-paused drain.
func (db Store) switchTree(ctx context.Context, tx pgx.Tx, p Principal, id string, r locked, pause bool, depth int, seen map[string]bool) (kernel.State, error) {
	s := r.state
	if depth > 8 || seen[id] || len(seen) >= 513 || s.Service != "" {
		return s, ErrEvidence
	}
	seen[id] = true
	if pause {
		if s.Status != "RUNNING" && s.Status != "WAITING" {
			return s, kernel.ErrConflict
		}
		if err := settle(ctx, tx, p, id, &s); err != nil {
			return s, err
		}
		if s.Status == "PAUSING" {
			// A draining task can open children before the last lease returns.
			// Keep asynchronous draining only for plans that cannot spawn them.
			if depth != 0 || s.Pending != "" {
				return s, kernel.ErrConflict
			}
			plan, e := db.readPlan(ctx, tx, p, r.release, s.Digest)
			if e != nil {
				return s, e
			}
			if plan.BuiltinChildren() != 0 || len(plan.Dependencies()) != 0 {
				return s, kernel.ErrConflict
			}
			return s, nil
		}
	} else if s.Status != "PAUSED" {
		return s, kernel.ErrConflict
	}
	// Pending selects one wait. The durable edges cover every branch.
	rows, e := tx.Query(ctx, `SELECT c.child_id FROM wf.children c JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(c.tenant,c.ns,c.child_id)
 WHERE c.tenant=$1 AND c.ns=$2 AND c.run_id=$3
 AND r.state IN ('RUNNING','WAITING','PAUSED','PAUSING','COMPENSATING') AND `+latestChild+` ORDER BY c.visit_id,c.ordinal LIMIT 514`, p.Tenant, p.Namespace, id)
	if e != nil {
		return s, e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return s, e
	}
	if len(ids) > 512 {
		return s, ErrEvidence
	}
	for _, child := range ids {
		cr, e := lockState(ctx, tx, p, child, execution)
		if e != nil {
			return s, e
		}
		if cr.state.Status == "COMPENSATING" {
			return s, kernel.ErrConflict
		}
		if !liveChild(cr.state.Status) {
			continue
		}
		next, e := db.switchTree(ctx, tx, p, child, cr, pause, depth+1, seen)
		if e != nil {
			return s, e
		}
		action := "resume"
		if pause {
			action = "pause"
		}
		db.event(&next, "TREE_CONTROL", Object{"action": action, "parent": id})
		if e = db.persistTransition(ctx, tx, p, child, cr, next); e != nil {
			return s, e
		}
	}
	if pause {
		return s, nil
	}
	if depth > 0 {
		if e := db.checkWindow(ctx, tx, p, id); e != nil {
			if e != ErrStale {
				return s, e
			}
			// Let the ancestor timeout cancel the subtree without consuming a
			// buffered signal or redelivering work from an expired window.
			s.Status = "RUNNING"
			s.Settle()
			return s, nil
		}
	}
	return db.resumeRun(ctx, tx, p, id, r)
}

func (db Store) resumeRun(ctx context.Context, tx pgx.Tx, p Principal, id string, r locked) (kernel.State, error) {
	s := r.state
	var err error
	s.Status = "RUNNING"
	s.SelectWait()
	if s.Pending != "" {
		plan, e := db.readPlan(ctx, tx, p, r.release, s.Digest)
		if e != nil {
			return s, e
		}
		s, err = db.transition(ctx, tx, p, id, plan).resumeSignals(s)
		if err != nil {
			return s, err
		}
	}
	// A worker may have ACKed a paused delivery. Rotate its ID
	// so JetStream deduplication cannot suppress resumed work.
	rows, e := tx.Query(ctx, "SELECT id,pool FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND state='QUEUED' ORDER BY id", p.Tenant, p.Namespace, id)
	if e != nil {
		return s, e
	}
	batch := &pgx.Batch{}
	for rows.Next() {
		var taskID, pool string
		if e = rows.Scan(&taskID, &pool); e != nil {
			rows.Close()
			return s, e
		}
		task := s.Tasks[taskID]
		if task.State != "QUEUED" {
			continue
		}
		dispatch := db.ID()
		batch.Queue("UPDATE wf.tasks SET dispatch_id=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, taskID, dispatch)
		if e = queue(ctx, batch, p, id, taskID, dispatch, pool, task.Uses, s.Visits[task.Visit].Input); e != nil {
			rows.Close()
			return s, e
		}
	}
	if rows.Err() != nil {
		return s, rows.Err()
	}
	err = tx.SendBatch(ctx, batch).Close()

	return s, err
}
