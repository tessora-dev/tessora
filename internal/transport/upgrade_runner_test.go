package transport

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// upgradeTurn is one scripted batch: how long it takes and what it returns.
type upgradeTurn struct {
	took   time.Duration
	worked bool
	err    error
}

// upgradeScript runs a loop on a manual clock. It records the size of every
// batch and every pause, then cancels the loop after the last turn.
type upgradeScript struct {
	at     time.Time
	sizes  []int
	pauses []time.Duration
}

func (s *upgradeScript) play(t *testing.T, turns ...upgradeTurn) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.at = time.Unix(1_700_000_000, 0)
	l := upgradeLoop{
		timeout: time.Minute, quick: 100 * time.Millisecond, slow: time.Second,
		idle:    [2]time.Duration{time.Second, 4 * time.Second},
		failure: [2]time.Duration{2 * time.Second, 10 * time.Second},
		now:     func() time.Time { return s.at },
		pause: func(ctx context.Context, d time.Duration) bool {
			s.pauses = append(s.pauses, d)
			s.at = s.at.Add(d)
			return ctx.Err() == nil
		},
		jitter: func(d time.Duration) time.Duration { return d },
	}
	l.run(ctx, func(ctx context.Context, size int) (bool, error) {
		turn := turns[len(s.sizes)]
		s.sizes = append(s.sizes, size)
		s.at = s.at.Add(turn.took)
		if len(s.sizes) == len(turns) {
			cancel()
		}
		return turn.worked, turn.err
	})
	if len(s.sizes) != len(turns) {
		t.Fatalf("ran %d of %d batches", len(s.sizes), len(turns))
	}
}

func TestUpgradeRunnerBatchSize(t *testing.T) {
	quick := upgradeTurn{took: 50 * time.Millisecond, worked: true}
	edge := upgradeTurn{took: 100 * time.Millisecond, worked: true}
	steady := upgradeTurn{took: 500 * time.Millisecond, worked: true}
	limit := upgradeTurn{took: time.Second, worked: true}
	slow := upgradeTurn{took: 3 * time.Second, worked: true}
	var s upgradeScript
	s.play(t, quick, quick, quick, edge, quick, quick, quick, steady, limit, slow, slow, steady, slow, slow, slow, slow, slow, quick, quick)
	want := []int{1, 2, 4, 8, 16, 32, 32, 32, 32, 32, 16, 8, 8, 4, 2, 1, 1, 1, 2}
	if !slices.Equal(s.sizes, want) {
		t.Fatalf("sizes %v, want %v", s.sizes, want)
	}
	if len(s.pauses) != 0 {
		t.Fatalf("paused %v between batches that found work", s.pauses)
	}
}

func TestUpgradeRunnerIdleBackoff(t *testing.T) {
	work := upgradeTurn{took: 50 * time.Millisecond, worked: true}
	empty := upgradeTurn{took: 10 * time.Millisecond}
	var s upgradeScript
	// The final empty batch ends the script before its pause.
	s.play(t, work, work, empty, empty, empty, empty, work, empty, empty, empty)
	if want := []int{1, 2, 4, 4, 4, 4, 4, 8, 8, 8}; !slices.Equal(s.sizes, want) {
		t.Fatalf("sizes %v, want %v", s.sizes, want)
	}
	second := time.Second
	if want := []time.Duration{second, 2 * second, 4 * second, 4 * second, second, 2 * second}; !slices.Equal(s.pauses, want) {
		t.Fatalf("pauses %v, want %v", s.pauses, want)
	}
}

func TestUpgradeRunnerErrorBackoff(t *testing.T) {
	work := upgradeTurn{took: 50 * time.Millisecond, worked: true}
	empty := upgradeTurn{took: 10 * time.Millisecond}
	bad := upgradeTurn{took: 10 * time.Millisecond, err: errors.New("storage")}
	// An error wins over a positive result from the same batch.
	mixed := upgradeTurn{took: 10 * time.Millisecond, worked: true, err: context.DeadlineExceeded}
	var s upgradeScript
	s.play(t, work, work, work, bad, mixed, bad, bad, bad, empty, bad, work, bad, empty)
	if want := []int{1, 2, 4, 8, 4, 2, 1, 1, 1, 1, 1, 2, 1}; !slices.Equal(s.sizes, want) {
		t.Fatalf("sizes %v, want %v", s.sizes, want)
	}
	second := time.Second
	want := []time.Duration{2 * second, 4 * second, 8 * second, 10 * second, 10 * second, second, 2 * second, 2 * second}
	if !slices.Equal(s.pauses, want) {
		t.Fatalf("pauses %v, want %v", s.pauses, want)
	}
}

func TestUpgradeRunnerBoundedBatch(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var active, overlap, calls atomic.Int32
	var paused []time.Duration
	l := upgradeLoop{
		timeout: 20 * time.Millisecond, quick: time.Millisecond, slow: time.Second,
		idle: [2]time.Duration{time.Second, time.Second}, failure: [2]time.Duration{time.Second, time.Second},
		now: time.Now,
		pause: func(_ context.Context, d time.Duration) bool {
			paused = append(paused, d)
			return true
		},
		jitter: func(d time.Duration) time.Duration { return d },
	}
	l.run(ctx, func(batch context.Context, _ int) (bool, error) {
		if active.Add(1) != 1 {
			overlap.Add(1)
		}
		defer active.Add(-1)
		deadline, ok := batch.Deadline()
		if !ok || time.Until(deadline) > 20*time.Millisecond {
			t.Errorf("batch deadline %v, set %v", deadline, ok)
		}
		if calls.Add(1) == 3 {
			cancel()
		}
		// A stuck batch ends only through its own bound.
		<-batch.Done()
		return false, batch.Err()
	})
	if calls.Load() != 3 || overlap.Load() != 0 {
		t.Fatalf("calls %d, overlapping %d", calls.Load(), overlap.Load())
	}
	if want := []time.Duration{time.Second, time.Second}; !slices.Equal(paused, want) {
		t.Fatalf("pauses %v, want %v", paused, want)
	}
}

func TestUpgradeRunnerCancel(t *testing.T) {
	finished := func(t *testing.T, done <-chan struct{}) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("loop outlived its context")
		}
	}
	t.Run("before start", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		RunUpgrades(ctx, func(context.Context, int) (bool, error) {
			t.Error("batch after cancellation")
			return false, nil
		})
	})
	t.Run("during pause", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls atomic.Int32
		done := make(chan struct{})
		go func() {
			defer close(done)
			// The public loop pauses at least half a second after an empty batch.
			RunUpgrades(ctx, func(context.Context, int) (bool, error) {
				calls.Add(1)
				cancel()
				return false, nil
			})
		}()
		finished(t, done)
		if calls.Load() != 1 {
			t.Fatalf("%d batches", calls.Load())
		}
	})
	t.Run("during batch", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var calls atomic.Int32
		entered, done := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			RunUpgrades(ctx, func(batch context.Context, _ int) (bool, error) {
				calls.Add(1)
				close(entered)
				<-batch.Done()
				return true, nil
			})
		}()
		<-entered
		cancel()
		finished(t, done)
		if calls.Load() != 1 {
			t.Fatalf("%d batches", calls.Load())
		}
	})
}

func TestUpgradeRunnerPacing(t *testing.T) {
	bounds := [2]time.Duration{time.Second, 5 * time.Second}
	var got []time.Duration
	for d := time.Duration(0); len(got) < 5; {
		d = backoff(d, bounds)
		got = append(got, d)
	}
	second := time.Second
	if want := []time.Duration{second, 2 * second, 4 * second, 5 * second, 5 * second}; !slices.Equal(got, want) {
		t.Fatalf("backoff %v, want %v", got, want)
	}
	distinct := map[time.Duration]bool{}
	for range 200 {
		d := spreadUpgrade(time.Second)
		if d < time.Second/2 || d > time.Second {
			t.Fatalf("spread %v outside half to full pause", d)
		}
		distinct[d] = true
	}
	if len(distinct) < 2 {
		t.Fatal("spread is constant")
	}
	if spreadUpgrade(0) != 0 || spreadUpgrade(1) != 1 {
		t.Fatal("spread changed a pause too short to split")
	}
	if !pauseUpgrade(t.Context(), time.Millisecond) {
		t.Fatal("pause reported an early end")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if pauseUpgrade(ctx, time.Hour) {
		t.Fatal("pause ignored cancellation")
	}
}
