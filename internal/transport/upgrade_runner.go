package transport

import (
	"context"
	"math/rand/v2"
	"time"
)

const maxUpgradeBatch = 32

// upgradeLoop paces one tenant. The clock, pause and jitter are fields so a
// test can drive them. It holds no authority and no state between runs.
type upgradeLoop struct {
	// timeout bounds one batch. A batch faster than quick grows the next
	// one, a batch slower than slow shrinks it.
	timeout, quick, slow time.Duration
	// First and longest pause after an empty batch and after a failure.
	idle, failure [2]time.Duration
	now           func() time.Time
	pause         func(context.Context, time.Duration) bool
	jitter        func(time.Duration) time.Duration
}

// RunUpgrades drives one tenant's upgrade batches until ctx ends. Start one
// goroutine per tenant. A slow or failing tenant then delays only itself.
//
// step receives a context that expires after a fixed bound and a batch size
// from 1 through 32. It returns true when it found work. The next call
// starts only after the previous one returned, so batches never overlap. A
// step that ignores its context delays the loop but cannot make it overlap.
//
// The size doubles after a quick batch and halves after a slow one or an
// error. Errors and empty batches back off separately, each doubling up to
// its own ceiling with jitter. Any batch with work clears both. The error
// value is used for pacing only. step owns its reporting, database locks
// and any limit shared between replicas.
func RunUpgrades(ctx context.Context, step func(context.Context, int) (bool, error)) {
	upgradeLoop{
		timeout: 30 * time.Second, quick: 250 * time.Millisecond, slow: 2 * time.Second,
		idle:    [2]time.Duration{time.Second, 30 * time.Second},
		failure: [2]time.Duration{time.Second, time.Minute},
		now:     time.Now, pause: pauseUpgrade, jitter: spreadUpgrade,
	}.run(ctx, step)
}

func (l upgradeLoop) run(ctx context.Context, step func(context.Context, int) (bool, error)) {
	size := 1
	var idle, failed time.Duration
	for ctx.Err() == nil {
		began := l.now()
		bounded, cancel := context.WithTimeout(ctx, l.timeout)
		worked, err := step(bounded, size)
		cancel()
		took := l.now().Sub(began)
		if ctx.Err() != nil {
			return
		}
		var wait time.Duration
		switch {
		case err != nil:
			size = max(1, size/2)
			idle, failed = 0, backoff(failed, l.failure)
			wait = failed
		case !worked:
			failed, idle = 0, backoff(idle, l.idle)
			wait = idle
		default:
			idle, failed = 0, 0
			if took > l.slow {
				size = max(1, size/2)
			} else if took <= l.quick {
				size = min(maxUpgradeBatch, size*2)
			}
		}
		if wait > 0 && !l.pause(ctx, l.jitter(wait)) {
			return
		}
	}
}

func backoff(current time.Duration, bounds [2]time.Duration) time.Duration {
	if current <= 0 {
		return bounds[0]
	}
	return min(current*2, bounds[1])
}

// pauseUpgrade reports false when ctx ended before the pause did.
func pauseUpgrade(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// spreadUpgrade keeps at least half of the pause, so tenants that failed
// together do not all return in the same instant.
func spreadUpgrade(d time.Duration) time.Duration {
	if d < 2 {
		return d
	}
	return d/2 + rand.N(d/2+1)
}
