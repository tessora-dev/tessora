package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
)

type Lease struct {
	Attempt string    `json:"attemptId"`
	Epoch   int       `json:"epoch"`
	Expires time.Time `json:"expiresAt"`
	Grant   string    `json:"grantId"`
}

func (db Store) Claim(ctx context.Context, p Principal, key, id, dispatch string) (Lease, error) {
	return db.claim(ctx, p, nil, key, id, dispatch)
}

// claim serves the legacy HTTP binding, which has no session, and the Runtime
// protocol, which names one. The Runtime rules are in runtime.go.
func (db Store) claim(ctx context.Context, p Principal, session *RuntimeRef, key, id, dispatch string) (Lease, error) {
	if p.Pool == "" || !slices.Contains(db.Pack.Pools(), p.Pool) {
		return Lease{}, ErrDenied
	}
	var body any = dispatch
	if session != nil {
		body = []string{dispatch, session.Instance, session.Session}
	}
	return command(ctx, db, p, "claim", id, key, body, func(tx pgx.Tx) (Lease, error) {
		if err := admitClaim(ctx, tx, p, session); err != nil {
			return Lease{}, err
		}
		if p.Pool == "echo" || p.Pool == "length" {
			if err := requireText(ctx, tx, p, true, true); err != nil {
				return Lease{}, err
			}
		}
		var run string
		err := tx.QueryRow(ctx, "SELECT run_id FROM wf.tasks WHERE tenant=$1 AND ns=$2 AND id=$3 AND pool=$4", p.Tenant, p.Namespace, id, p.Pool).Scan(&run)
		if err != nil {
			return Lease{}, err
		}
		r, err := lockState(ctx, tx, p, run, singleEvent)
		if err != nil {
			return Lease{}, err
		}
		if r.state.Status != "RUNNING" {
			return Lease{}, ErrStale
		}
		if err = db.checkWindow(ctx, tx, p, run); err != nil {
			return Lease{}, err
		}
		l := Lease{Attempt: db.ID(), Grant: db.ID(), Expires: r.now.UTC().Add(db.Lease(p.Pool))}
		err = tx.QueryRow(ctx, `UPDATE wf.tasks SET state='RUNNING',epoch=epoch+1,due_at=$5
 WHERE tenant=$1 AND ns=$2 AND id=$3 AND dispatch_id=$4 AND state='QUEUED' RETURNING epoch`, p.Tenant, p.Namespace, id, dispatch, l.Expires).Scan(&l.Epoch)
		if errors.Is(err, pgx.ErrNoRows) {
			if session == nil {
				return Lease{}, ErrStale
			}
			// The task may be in the hands of this instance's own
			// previous session, which a restart closed.
			return takeover(ctx, tx, p, *session, id, dispatch, db.Lease(p.Pool))
		}
		if err != nil {
			return Lease{}, err
		}
		_, err = tx.Exec(ctx, "INSERT INTO wf.attempts(tenant,ns,task_id,epoch,id,worker_id,grant_id,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", p.Tenant, p.Namespace, id, l.Epoch, l.Attempt, p.Actor, l.Grant, l.Expires)
		if err != nil {
			return Lease{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO wf.grants(tenant,ns,id,audience,resource,action,attempt,epoch,expiry,policy_revision)
 VALUES($1,$2,$3,$4,$5,'dispatch',$6,$7,$8,1)`, p.Tenant, p.Namespace, l.Grant, p.Actor, id, l.Attempt, l.Epoch, l.Expires)
		if err != nil {
			return Lease{}, err
		}
		if err = hold(ctx, tx, p, session, id, l.Epoch); err != nil {
			return Lease{}, err
		}
		s := r.state
		db.event(&s, "TASK_CLAIMED", Object{"taskId": id, "workerId": p.Actor, "attemptId": l.Attempt, "dispatchId": dispatch, "epoch": l.Epoch})
		return l, db.persistTransition(ctx, tx, p, run, r, s)
	})
}

type Result struct {
	Run, Task, Dispatch, Attempt, Status string
	Epoch                                int
	Payload                              Object
	// Retryable marks a failure that the worker expects to pass on another
	// try. It is left out of the request digest when false, so a result
	// that was stored before the field existed still matches its repeat.
	Retryable bool `json:",omitempty"`
}

// MaxAttempts is the most claims that one task gets without an operator:
// the first and two more. A lost lease and a retryable failure count alike.
const MaxAttempts = 3

// RetryDelay is the wait before the claim after a retryable failure at
// epoch: one second, then two, doubling up to a minute. It has no random
// part. The specification's hardening chapter gives the same rule.
func RetryDelay(epoch int) time.Duration {
	if epoch < 1 {
		epoch = 1
	}
	if epoch > 7 {
		return time.Minute
	}
	return min(time.Minute, time.Second<<(epoch-1))
}

func (db Store) Apply(ctx context.Context, p Principal, key string, f Result) error {
	if p.Pool == "" || !slices.Contains(db.Pack.Pools(), p.Pool) {
		return ErrDenied
	}
	_, err := command(ctx, db, p, "result", "", key, f, func(tx pgx.Tx) (bool, error) {
		r, err := lockState(ctx, tx, p, f.Run, execution)
		if err != nil {
			return false, err
		}
		pausing := r.state.Status == "PAUSING"
		if pausing {
			r.state.Status = "RUNNING"
		}
		if r.state.Status != "RUNNING" {
			return false, ErrStale
		}
		if err = db.checkWindow(ctx, tx, p, f.Run); err != nil {
			return false, err
		}
		plan, err := db.loadPlan(ctx, tx, p, r.release)
		if err != nil {
			return false, err
		}
		if err := workerGrant(ctx, tx, p, f.Task, f.Attempt, f.Epoch); err != nil {
			return false, err
		}
		tag, err := tx.Exec(ctx, `UPDATE wf.attempts a SET disposition=$10 FROM wf.tasks t
 WHERE (t.tenant,t.ns,t.id)=(a.tenant,a.ns,a.task_id)
 AND t.tenant=$1 AND t.ns=$2 AND t.id=$3 AND t.run_id=$4 AND t.dispatch_id=$5 AND t.pool=$6
 AND t.state='RUNNING' AND t.epoch=a.epoch AND a.epoch=$7 AND a.id=$8 AND a.worker_id=$9
 AND a.disposition IS NULL AND a.expires_at>clock_timestamp()`, p.Tenant, p.Namespace, f.Task, f.Run, f.Dispatch, p.Pool, f.Epoch, f.Attempt, p.Actor, f.Status)
		if err != nil {
			return false, err
		}
		if tag.RowsAffected() != 1 {
			return false, ErrStale
		}
		reducer := kernel.Reducer{Plan: plan, Now: r.now, ID: db.ID}
		var next kernel.State
		switch f.Status {
		case "success":
			next, err = reducer.Success(r.state, f.Task, f.Payload)
		case "unknown":
			next, err = reducer.Fail(r.state, f.Task, "UNKNOWN_OUTCOME")
		case "failure":
			if f.Retryable && f.Epoch < MaxAttempts {
				next, err = db.retryLater(ctx, tx, p, plan, r, f)
				break
			}
			// A permanent failure, or the last attempt of a retryable one.
			next, err = reducer.Fail(r.state, f.Task, "TASK_FAILED")
		default:
			return false, kernel.ErrInput
		}
		if err != nil {
			return false, err
		}
		if next.Tasks[f.Task].State == "SUCCEEDED" {
			digest, err := registry.Digest(f.Payload)
			if err != nil {
				return false, err
			}
			_, err = tx.Exec(ctx, "INSERT INTO wf.outputs VALUES($1,$2,$3,$4,$5,$6)", p.Tenant, p.Namespace, f.Task, f.Epoch, digest, f.Payload)
			if err != nil {
				return false, err
			}
		}
		if len(next.Opened) > 0 {
			next, err = db.transition(ctx, tx, p, f.Run, plan).enter(next)
			if err != nil {
				return false, err
			}
		}
		if pausing && (next.Status == "RUNNING" || next.Status == "WAITING") {
			if err = settle(ctx, tx, p, f.Run, &next); err != nil {
				return false, err
			}
		}
		return true, db.saveProgress(ctx, tx, p, f.Run, r, plan, next)
	})
	return err
}

// retryLater queues a task again after a failure that its worker called
// retryable. The attempt is closed by the caller. The task keeps its
// identity, its visit and its input, and gets a new dispatch that the relay
// publishes only when the wait is over. The wait is a row in the outbox, so
// it survives a restart of every process. Until then the task is queued: a
// pause, a cancellation or an upgrade treats it as any queued task.
func (db Store) retryLater(ctx context.Context, tx pgx.Tx, p Principal, plan *compiler.Plan, r locked, f Result) (kernel.State, error) {
	s := r.state
	if s.Tasks[f.Task].State != "QUEUED" || s.Digest != plan.Digest() {
		return s, kernel.ErrConflict
	}
	delay := RetryDelay(f.Epoch)
	due := r.now.UTC().Add(delay)
	db.event(&s, "TASK_RETRY_SCHEDULED", Object{"taskId": f.Task, "epoch": f.Epoch, "delaySeconds": int(delay / time.Second), "dueAt": due.Format(time.RFC3339Nano)})
	return s, db.requeue(ctx, tx, p, f.Run, f.Task, p.Pool, &s, due)
}
