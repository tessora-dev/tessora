package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"example.com/tessora/internal/kernel"
)

type SweepStats struct{ Timers, Expired int }

// Drain services both queues fairly. Every claim and transition commits
// independently. Failure in one lane does not starve the other lanes.
func (db Store) Drain(ctx context.Context, p Principal, limit int) (SweepStats, error) {
	var stats SweepStats
	if p.Pool != "" {
		return stats, ErrDenied
	}
	if limit < 1 || limit > 64 {
		return stats, kernel.ErrInput
	}
	err := db.alertSignal(ctx, p)
	var sweep, expired timerSweep
	timers, leases := true, true
	for i := 0; i < limit && (timers || leases); i++ {
		if ctx.Err() != nil {
			return stats, errors.Join(err, ctx.Err())
		}
		if timers {
			e := db.tick(ctx, p, &sweep)
			timers = sweep.selected != ""
			if e != nil {
				err = errors.Join(err, e)
				if timers {
					sweep.skipped = append(sweep.skipped, sweep.selected)
				}
			} else if timers {
				stats.Timers++
			}
		}
		if leases {
			if e := db.expire(ctx, p, &leases, &expired); e != nil {
				err = errors.Join(err, e)
				leases = expired.selected != ""
				if leases {
					expired.skipped = append(expired.skipped, expired.selected)
				}
			} else if leases {
				stats.Expired++
			}
		}
	}
	return stats, err
}

// Retries are scoped to a timer's current parent revision or a lease epoch.
// An old failure cannot suppress a newer claim. Never retain error payloads.
func (db Store) backoff(ctx context.Context, p Principal, lane string, s timerSweep, cause error) error {
	if cause == nil || s.selected == "" || ctx.Err() != nil {
		return cause
	}
	err := db.scoped(ctx, p, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO wf.sweep_retry AS r VALUES($1,$2,$3,$4,$5,1,$6::timestamptz + interval '1 second')
 ON CONFLICT (tenant,ns,lane,item) DO UPDATE SET generation=excluded.generation,
 failures=CASE WHEN r.generation=excluded.generation THEN least(7,r.failures+1) ELSE 1 END,
 retry_at=$6::timestamptz + CASE WHEN r.generation=excluded.generation THEN least(60,1<<r.failures) ELSE 1 END * interval '1 second'
 WHERE r.generation <= excluded.generation`, p.Tenant, p.Namespace, lane, s.selected, s.generation, db.now())
		return e
	})
	if err != nil {
		return errors.Join(cause, err)
	}
	return cause
}
