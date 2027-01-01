package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

type Delivery struct {
	Pool                                        string
	Ready                                       time.Time
	ID, Owner, Subject, Traceparent, Tracestate string
	Data                                        []byte
}

func (db Store) Take(ctx context.Context, p Principal) (Delivery, error) {
	d := Delivery{Owner: db.ID()}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		var envelope Object
		err := tx.QueryRow(ctx, `WITH pending AS (
 SELECT o.id FROM wf.outbox o LEFT JOIN wf.tasks t ON (t.tenant,t.ns,t.dispatch_id)=(o.tenant,o.ns,o.id)
 LEFT JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id)
 WHERE o.tenant=$1 AND o.ns=$2 AND o.published_at IS NULL AND o.due_at<=now()
 AND (o.lease_until IS NULL OR o.lease_until<now()) AND ((t.state='QUEUED' AND r.state='RUNNING') OR o.subject='notify.v1.'||o.tenant||'.human' OR o.subject=$4)
 ORDER BY o.due_at LIMIT 1 FOR UPDATE OF o SKIP LOCKED)
 UPDATE wf.outbox o SET owner_id=$3,lease_until=now()+interval '5 seconds'
 FROM pending WHERE o.tenant=$1 AND o.ns=$2 AND o.id=pending.id
 RETURNING o.id,o.subject,o.envelope,o.traceparent,o.tracestate,o.due_at,coalesce(o.envelope->>'pool','')`, p.Tenant, p.Namespace, d.Owner, AgentSubject(p)).Scan(&d.ID, &d.Subject, &envelope, &d.Traceparent, &d.Tracestate, &d.Ready, &d.Pool)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		d.Data, err = json.Marshal(envelope)
		return err
	})
	return d, err
}

func (db Store) Published(ctx context.Context, p Principal, d Delivery) error {
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE wf.outbox SET published_at=now(),owner_id=NULL,lease_until=NULL
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4`, p.Tenant, p.Namespace, d.ID, d.Owner)
		if err == nil && tag.RowsAffected() != 1 {
			return ErrStale
		}
		return err
	})
}

// Rebuild only on startup or stream recovery. Republishing an eligible
// dispatch retains its ID. Claimed and terminal work is never reset.
func (db Store) Rebuild(ctx context.Context, p Principal) error {
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		// Index integrity applies to every writer, including hosts without operator routes.
		var complete bool
		if err := tx.QueryRow(ctx, "SELECT wf.chain_complete()").Scan(&complete); err != nil {
			return err
		}
		if !complete {
			return ErrEvidence
		}
		_, err := tx.Exec(ctx, `UPDATE wf.outbox o SET published_at=NULL FROM wf.agent_turn a
 WHERE o.tenant=$1 AND o.ns=$2 AND o.subject=$3 AND o.published_at IS NOT NULL
 AND (a.tenant,a.ns,a.id,a.state)=(o.tenant,o.ns,o.envelope->>'turn',o.envelope->>'stage')
 AND a.lease IS NULL AND a.state IN ('model','tool')`, p.Tenant, p.Namespace, AgentSubject(p))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE wf.outbox o SET published_at=NULL
 FROM wf.tasks t JOIN wf.runs r ON (t.tenant,t.ns,t.run_id)=(r.tenant,r.ns,r.id)
 WHERE o.tenant=$1 AND o.ns=$2 AND (o.tenant,o.ns,o.id)=(t.tenant,t.ns,t.dispatch_id)
 AND t.state='QUEUED' AND r.state='RUNNING' AND o.published_at IS NOT NULL`, p.Tenant, p.Namespace)
		return err
	})
}

// Expire fences one attempt under the run lock and replaces only the
// dispatch. The visit, branch and logical task identity survive retries.
func (db Store) Expire(ctx context.Context, p Principal) error {
	var progress bool
	return db.expire(ctx, p, &progress, &timerSweep{})
}
func (db Store) expire(ctx context.Context, p Principal, progress *bool, sweep *timerSweep) error {
	if p.Pool != "" {
		return ErrDenied
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		sweep.selected = ""
		*progress = false
		var run, id string
		var epoch int
		var pool string
		err := tx.QueryRow(ctx, `SELECT r.id,t.id,t.epoch,t.pool FROM wf.tasks t JOIN wf.runs r
 ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id)
 WHERE t.tenant=$1 AND t.ns=$2 AND t.state='RUNNING' AND t.due_at<=now() AND t.id <> ALL(COALESCE($4::text[], ARRAY[]::text[]))
 AND NOT EXISTS(SELECT FROM wf.sweep_retry x WHERE (x.tenant,x.ns,x.lane,x.item,x.generation)=(t.tenant,t.ns,'lease',t.id,t.epoch) AND x.retry_at>$3)
 AND r.state IN ('RUNNING','PAUSING') AND NOT `+closedWindow("r.id", "$3")+` ORDER BY t.due_at LIMIT 1 FOR UPDATE OF r SKIP LOCKED`, p.Tenant, p.Namespace, db.now(), sweep.skipped).Scan(&run, &id, &epoch, &pool)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		sweep.selected = id
		sweep.generation = int64(epoch)
		r, err := lockState(ctx, tx, p, run, execution)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE wf.attempts SET disposition='EXPIRED'
 WHERE tenant=$1 AND ns=$2 AND task_id=$3 AND epoch=$4 AND disposition IS NULL AND expires_at<=clock_timestamp()`, p.Tenant, p.Namespace, id, epoch)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		s := r.state
		*progress = true
		db.event(&s, "TASK_EXPIRED", Object{"taskId": id, "epoch": epoch})
		if epoch >= MaxAttempts {
			_, readErr := db.readPlan(ctx, tx, p, r.release, s.Digest)
			// No successor or application code runs on terminal expiry.
			// The same attempt limit applies even if this local reader is absent.
			broken := errors.Is(readErr, errBrokenPin)
			if readErr != nil && !broken && !errors.Is(readErr, errReaderMissing) {
				return readErr
			}
			s, err = (kernel.Reducer{ID: db.ID}).ExhaustedWithoutPlan(s, id, broken)
			if err != nil {
				return err
			}
			// The reducer cancels unfinished siblings. Fence their open
			// leases under the same run lock as the expired attempt.
			if _, err = tx.Exec(ctx, `UPDATE wf.attempts a SET disposition='CANCELLED' FROM wf.tasks t
 WHERE (a.tenant,a.ns,a.task_id)=(t.tenant,t.ns,t.id) AND t.tenant=$1 AND t.ns=$2 AND t.run_id=$3 AND a.disposition IS NULL`, p.Tenant, p.Namespace, run); err != nil {
				return err
			}
		} else {
			if err = db.requeuePure(ctx, tx, p, run, id, pool, &s); err != nil {
				return err
			}
			if s.Status == "PAUSING" {
				if err = settle(ctx, tx, p, run, &s); err != nil {
					return err
				}
			}
		}
		return db.persistTransition(ctx, tx, p, run, r, s)
	})
	return db.backoff(ctx, p, "lease", *sweep, err)
}

func (db Store) DeferDelivery(ctx context.Context, p Principal, d Delivery) error {
	return db.scoped(ctx, p, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE wf.outbox SET owner_id=NULL,lease_until=clock_timestamp()+interval '100 milliseconds'
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND owner_id=$4 AND published_at IS NULL`, p.Tenant, p.Namespace, d.ID, d.Owner)
		return err
	})
}

// ReconcileDispatch records a quarantined WORK delivery against the immutable
// outbox envelope. A committed frame is not a PubAck or a new worker grant.
func (db Store) ReconcileDispatch(ctx context.Context, p Principal, epoch string, seq uint64, d Delivery) error {
	if p.Role != "recovery" || p.Pool != "" || epoch == "" {
		return ErrDenied
	}
	if seq == 0 || d.ID == "" || d.Pool == "" || d.Subject != "cmd.v1."+p.Tenant+"."+d.Pool+".pure" {
		return ErrEvidence
	}
	return db.transaction(ctx, p, func(tx pgx.Tx) error {
		if err := lockOps(ctx, tx, p, "restore", true); err != nil {
			return err
		}
		if err := verifyFence(ctx, tx, p, epoch); err != nil {
			return err
		}
		var envelope Object
		err := tx.QueryRow(ctx, `SELECT envelope FROM wf.outbox
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND subject=$4 AND envelope->>'kind'='dispatch'`, p.Tenant, p.Namespace, d.ID, d.Subject).Scan(&envelope)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrEvidence
		}
		if err != nil {
			return err
		}
		// Use the exact encoding used by Take, including the original input.
		wire, err := json.Marshal(envelope)
		if err != nil || !bytes.Equal(wire, d.Data) {
			return ErrEvidence
		}
		scope, err := registry.Digest([]string{"late-work", epoch})
		if err != nil {
			return err
		}
		source := scope + "/" + strconv.FormatUint(seq, 10)
		digest, err := registry.Digest(envelope)
		if err != nil {
			return err
		}
		var conflict bool
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM wf.quarantine
 WHERE tenant=$1 AND ns=$2 AND starts_with(source,$6)
 AND (source=$3 OR id=$4) AND (source<>$3 OR id<>$4 OR digest<>$5))`, p.Tenant, p.Namespace, source, d.ID, digest, scope+"/").Scan(&conflict)
		if err != nil {
			return err
		}
		if conflict {
			return ErrEvidence
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.quarantine(tenant,ns,source,id,digest) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, p.Tenant, p.Namespace, source, d.ID, digest)
		return err
	})
}

func (db Store) requeuePure(ctx context.Context, tx pgx.Tx, p Principal, run, id, pool string, s *kernel.State) error {
	return db.requeue(ctx, tx, p, run, id, pool, s, time.Time{})
}

// requeue replaces the dispatch of a task. With due set, the relay leaves
// the new dispatch in the outbox until then.
func (db Store) requeue(ctx context.Context, tx pgx.Tx, p Principal, run, id, pool string, s *kernel.State, due time.Time) error {
	dispatch := db.ID()
	b := &pgx.Batch{}
	b.Queue("UPDATE wf.tasks SET state='QUEUED',dispatch_id=$4,due_at=NULL WHERE tenant=$1 AND ns=$2 AND id=$3", p.Tenant, p.Namespace, id, dispatch)
	task := s.Tasks[id]
	if err := queue(ctx, b, p, run, id, dispatch, pool, task.Uses, s.Visits[task.Visit].Input); err != nil {
		return err
	}
	if !due.IsZero() {
		b.Queue("UPDATE wf.outbox SET due_at=$4 WHERE tenant=$1 AND ns=$2 AND id=$3 AND published_at IS NULL", p.Tenant, p.Namespace, dispatch, due)
	}
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	db.event(s, "TASK_QUEUED", Object{"taskId": id, "node": task.Node})
	return nil
}
