package store

import (
	"context"
	"time"

	"example.com/tessora/internal/kernel"
	"github.com/jackc/pgx/v5"
)

// A single authenticated command delegates exactly one immutable job.
// Do not store session material or inherit authority from the scheduler.
func (db Store) enableAuto(ctx context.Context, tx pgx.Tx, i identity, j *upgradeJob, out Object) error {
	p := i.Principal
	if e := j.canDrainTraffic(ctx, tx, p); e != nil {
		return e
	}
	// Avoid leaving a competing approval queued to close the same source
	// later, after another operator has aborted or reopened it.
	if e := protectTraffic(ctx, tx, p, j.source, j.id); e != nil {
		return e
	}
	var active bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.upgrade_job j JOIN wf.upgrade_auto a
 ON (a.tenant,a.ns,a.job)=(j.tenant,j.ns,j.id) WHERE j.tenant=$1 AND j.ns=$2 AND j.source=$3 AND j.phase='planned')`, p.Tenant, p.Namespace, j.source).Scan(&active); e != nil {
		return e
	}
	if active {
		return kernel.ErrConflict
	}
	if e := activeRelease(ctx, tx, p, j.source); e != nil {
		return e
	}
	if err := db.compatible(ctx, tx, p, *j); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO wf.upgrade_auto(tenant,ns,job,operator_id,member_revision)
 VALUES($1,$2,$3,$4,$5)`, p.Tenant, p.Namespace, j.id, p.Actor, i.revision)
	if err != nil {
		return err
	}
	// Small plans can close admission immediately. Large ones remain
	// advisory until the background scan has checked the whole inventory.
	return db.previewAuto(ctx, tx, p, j, 8, out)
}

func (db Store) compatible(ctx context.Context, tx pgx.Tx, p Principal, j upgradeJob) error {
	old, e := db.loadPlan(ctx, tx, p, j.source)
	if e != nil {
		return e
	}
	next, e := db.loadPlan(ctx, tx, p, j.destination)
	if e != nil {
		return e
	}
	if len(old.UpgradeBaseline(next)) != 0 {
		return kernel.ErrConflict
	}
	return nil
}

func (db Store) previewAuto(ctx context.Context, tx pgx.Tx, p Principal, j *upgradeJob, limit int, out Object) error {
	if e := db.upgradeBatch(ctx, tx, p, *j, RecoveryCommand{Action: "scanUpgrade", Limit: limit}, out); e != nil {
		return e
	}
	var pending bool
	if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result='pending')", p.Tenant, p.Namespace, j.id).Scan(&pending); e != nil || pending {
		return e
	}
	return j.change(ctx, tx, p, "drainUpgrade", out)
}

// StepUpgrade claims and commits at most one batch. The PostgreSQL row lock
// is the entire claim: no expired lease holder can resume a stale batch.
func (db Store) StepUpgrade(ctx context.Context, scope Principal, limit int) (bool, error) {
	if !db.WorkflowRecovery || scope.Pool != "" {
		return false, ErrDenied
	}
	if limit < 1 || limit > 32 {
		return false, kernel.ErrInput
	}
	var worked bool
	var failure error
	err := db.scoped(ctx, scope, func(tx pgx.Tx) error {
		worked, failure = false, nil
		j := upgradeJob{background: true}
		var revision int64
		p := scope
		e := tx.QueryRow(ctx, `SELECT j.id,j.source,j.destination,j.reference,j.phase,a.operator_id,a.member_revision
 FROM wf.upgrade_auto a JOIN wf.upgrade_job j ON (j.tenant,j.ns,j.id)=(a.tenant,a.ns,a.job)
 WHERE a.tenant=$1 AND a.ns=$2 AND j.phase IN ('planned','draining')
 AND NOT EXISTS(SELECT FROM wf.upgrade_log l WHERE (l.tenant,l.ns,l.job)=(a.tenant,a.ns,a.job) AND l.action='takeOverUpgrade')
 AND isfinite(a.due_at) AND a.due_at<=statement_timestamp()
 ORDER BY a.due_at,a.job LIMIT 1 FOR UPDATE OF j SKIP LOCKED`, scope.Tenant, scope.Namespace).Scan(&j.id, &j.source, &j.destination, &j.reference, &j.phase, &p.Actor, &revision)
		if e == pgx.ErrNoRows {
			return nil
		}
		if e != nil {
			return e
		}
		// Re-read after acquiring the job lock. Another replica may have
		// committed a new schedule between statement start and the lock.
		var due, valid bool
		if e = tx.QueryRow(ctx, `SELECT due_at<=statement_timestamp() FROM wf.upgrade_auto
 WHERE tenant=$1 AND ns=$2 AND job=$3 FOR UPDATE`, p.Tenant, p.Namespace, j.id).Scan(&due); e != nil || !due {
			return e
		}
		p.Role = "workflow-operator"
		worked = true
		reason := ""
		moved := 0
		initial := j.phase
		// Include membership and execution locks inside the bounded savepoint.
		failure = pgx.BeginFunc(ctx, tx, func(batch pgx.Tx) error {
			if _, err := batch.Exec(ctx, "SET LOCAL lock_timeout='250ms'"); err != nil {
				return err
			}
			if err := batch.QueryRow(ctx, `SELECT EXISTS(SELECT FROM wf.member WHERE tenant=$1 AND ns=$2 AND actor=$3
 AND active AND revision=$4 AND role='workflow-operator' FOR SHARE)`, p.Tenant, p.Namespace, p.Actor, revision).Scan(&valid); err != nil {
				return err
			}
			if !valid {
				reason = "operator_revoked"
				if j.phase == "draining" {
					return j.change(ctx, batch, p, "pauseUpgrade", Object{})
				}
				return nil
			}
			if j.phase == "planned" {
				if err := db.compatible(ctx, batch, p, j); err != nil {
					return err
				}
				// Losing a drain race must not roll back the scan cursor.
				err := db.previewAuto(ctx, batch, p, &j, limit, Object{})
				if err == kernel.ErrConflict {
					reason = "waiting"
					return nil
				}
				return err
			}
			var ready, pending, blocked bool
			if err := batch.QueryRow(ctx, `SELECT
 EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result='ready'),
 EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result='pending'),
 EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result='blocked')`, p.Tenant, p.Namespace, j.id).Scan(&ready, &pending, &blocked); err != nil {
				return err
			}
			if !ready && !pending && !blocked {
				return j.change(ctx, batch, p, "finishUpgrade", Object{})
			}
			action := "scanUpgrade"
			if ready {
				action = "advanceUpgrade"
			}
			out := Object{}
			if err := db.upgradeBatch(ctx, batch, p, j, RecoveryCommand{Action: action, Limit: limit}, out); err != nil {
				return err
			}
			moved = out["moved"].(int)
			if !ready && !pending && out["checked"] == out["blocked"] {
				reason = "waiting"
				var review bool
				if e := batch.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM wf.upgrade_item WHERE tenant=$1 AND ns=$2 AND job=$3 AND result='blocked'
 AND issues && ARRAY['unavailable','not_waiting','unsafe_checkpoint','stale_revision','lock_timeout'])`, p.Tenant, p.Namespace, j.id).Scan(&review); e != nil {
					return e
				}
				if review {
					reason = "needs_operator"
					return j.change(ctx, batch, p, "pauseUpgrade", Object{})
				}
			}
			return nil
		})
		if failure != nil {
			j.phase = initial
			reason = "batch_error"
			moved = 0
		}
		// The clock and rate floor are shared across replicas. Use a longer
		// bounded delay when work cannot progress, without penalizing other jobs.
		_, e = tx.Exec(ctx, `UPDATE wf.upgrade_auto SET batches=batches+1,moves=moves+$4,reason=$5,
 failures=CASE WHEN $5 IN ('waiting','batch_error') THEN least(8,failures+1) ELSE 0 END,
 due_at=CASE WHEN $5 IN ('operator_revoked','needs_operator') OR $6::text='finished' THEN 'infinity'::timestamptz
 WHEN $5 IN ('waiting','batch_error') THEN clock_timestamp()+interval '100 milliseconds'*(1<<failures)
 ELSE clock_timestamp()+interval '10 milliseconds' END
 WHERE tenant=$1 AND ns=$2 AND job=$3`, p.Tenant, p.Namespace, j.id, moved, reason, j.phase)
		if e != nil {
			return e
		}
		result := reason
		if result == "" {
			result = j.phase
		}
		_, e = tx.Exec(ctx, `INSERT INTO wf.upgrade_log(tenant,ns,job,id,actor,action,result)
 VALUES($1,$2,$3,$4,$5,'stepUpgrade',$6)`, p.Tenant, p.Namespace, j.id, db.ID(), scope.Actor, result)
		return e
	})
	if err != nil {
		return false, err
	}
	// Yield outside the transaction so this worker does not mistake the
	// shared rate limit for an idle tenant. Other replicas see due_at.
	if worked && failure == nil {
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Millisecond):
		}
	}
	return worked, failure
}

func (j upgradeJob) autoStatus(ctx context.Context, tx pgx.Tx, p Principal, out Object) error {
	var started time.Time
	var due *time.Time
	var batches, moves int64
	var elapsed float64
	var reason string
	if err := tx.QueryRow(ctx, `SELECT approved_at,CASE WHEN isfinite(due_at) THEN due_at END,
 batches,moves,reason,extract(epoch FROM clock_timestamp()-approved_at)::float8
 FROM wf.upgrade_auto WHERE tenant=$1 AND ns=$2 AND job=$3`, p.Tenant, p.Namespace, j.id).Scan(&started, &due, &batches, &moves, &reason, &elapsed); err != nil {
		return err
	}
	a := Object{"approvedAt": started, "batches": batches, "moved": moves, "reason": reason, "nextAt": due}
	totals := out["totals"].(map[string]int)
	// No ETA for indefinite waits, preflight or suspended work.
	if j.phase == "draining" && moves > 0 && elapsed > 0 && totals["blocked"]+totals["pending"] == 0 && reason == "" {
		a["estimatedSeconds"] = elapsed * float64(totals["ready"]) / float64(moves)
	}
	out["automatic"] = a
	return nil
}
