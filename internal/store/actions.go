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
	if p.Pool == "" || !slices.Contains(db.Pack.Pools(), p.Pool) {
		return time.Time{}, ErrDenied
	}
	return command(ctx, db, p, "renew", id, key, []any{attempt, epoch}, func(tx pgx.Tx) (time.Time, error) {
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
		if err := workerGrant(ctx, tx, p, id, attempt, epoch); err != nil {
			return time.Time{}, err
		}
		var until time.Time
		err = tx.QueryRow(ctx, `UPDATE wf.attempts a SET expires_at=clock_timestamp()+interval '60 seconds'
 FROM wf.tasks t WHERE (t.tenant,t.ns,t.id,t.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
 AND t.tenant=$1 AND t.ns=$2 AND t.id=$3 AND t.state='RUNNING' AND a.id=$4 AND a.epoch=$5
 AND a.worker_id=$6 AND a.disposition IS NULL AND a.expires_at>clock_timestamp() RETURNING a.expires_at`, p.Tenant, p.Namespace, id, attempt, epoch, p.Actor).Scan(&until)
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
		case action == "pause" && s.Status == "RUNNING" && s.Pending == "":
			s.Status = "PAUSING"
			if err = settle(ctx, tx, p, id, &s); err != nil {
				return Run{}, err
			}
		case action == "resume" && s.Status == "PAUSED":
			s.Status = "RUNNING"
			if s.Pending != "" {
				plan, e := db.readPlan(ctx, tx, p, r.release, s.Digest)
				if e != nil {
					return Run{}, e
				}
				s, err = db.transition(ctx, tx, p, id, plan).resumeSignals(s)
				if err != nil {
					return Run{}, err
				}
			}
			// A worker may have ACKed a paused delivery. Rotate its ID
			// so JetStream deduplication cannot suppress resumed work.
			rows, e := tx.Query(ctx, "SELECT id,pool FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND run_id=$3 AND state='QUEUED' ORDER BY id", p.Tenant, p.Namespace, id)
			if e != nil {
				return Run{}, e
			}
			batch := &pgx.Batch{}
			for rows.Next() {
				var taskID, pool string
				if e = rows.Scan(&taskID, &pool); e != nil {
					rows.Close()
					return Run{}, e
				}
				task := s.Tasks[taskID]
				if task.State != "QUEUED" {
					continue
				}
				dispatch := db.ID()
				batch.Queue("UPDATE wf.tasks SET dispatch_id=$4 WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, taskID, dispatch)
				if e = queue(ctx, batch, p, id, taskID, dispatch, pool, task.Uses, s.Visits[task.Visit].Input); e != nil {
					rows.Close()
					return Run{}, e
				}
			}
			if rows.Err() != nil {
				return Run{}, rows.Err()
			}
			err = tx.SendBatch(ctx, batch).Close()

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
