package store

import (
	"context"
	"errors"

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
	var sweep timerSweep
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
			if e := db.expire(ctx, p, &leases); e != nil {
				err = errors.Join(err, e)
				leases = false
			} else if leases {
				stats.Expired++
			}
		}
	}
	return stats, err
}
