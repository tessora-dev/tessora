package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A single changing root. Read the original prefix and follow the writer
// with the same cursor, without increasing the compiler's execution limits.
func TestLiveFollow(t *testing.T) {
	n, writes := 1024, 40
	if os.Getenv("TESSORA_LIVE_SCALE") == "1" {
		n, writes = 100000, 6000
	}
	l, r := liveFixture(t, n)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	original := l.liveSize(r.ID)
	end := capacityPhase(l, "dense-convert")
	start := time.Now()
	r, e := l.flip(r, rand.Text())
	check(t, e)
	end()
	small := l.liveSize(r.ID)
	if small >= original/4 {
		t.Fatal("no savings")
	}
	t.Logf("events=%d inline=%d live=%d conversion=%s", n, original, small, time.Since(start))
	read := l.db
	cfg := read.Pool.Config()
	trace := new(denseProbe)
	cfg.ConnConfig.Tracer = trace
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(t, e)
	defer pool.Close()
	read.Pool = pool
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	cmd := store.RecoveryCommand{Action: "events", Limit: 256}
	seen, conflicts, reads := 0, 0, 0
	page := func() {
		t.Helper()
		v, err := read.RecoverWorkflow(ctx, l.scope, creds, r.ID, rand.Text(), cmd)
		if errors.Is(err, kernel.ErrConflict) {
			if cmd.Cursor == "" {
				t.Fatal("cold conflict")
			}
			conflicts++
			return
		}
		check(t, err)
		b, err := json.Marshal(v)
		check(t, err)
		var p struct {
			Cursor string
			Events []struct {
				Run, Type            string
				Sequence, Generation int
			}
		}
		check(t, json.Unmarshal(b, &p))
		if p.Cursor == "" || len(p.Cursor) > 512 || len(p.Events) > cmd.Limit {
			t.Fatal("bad page")
		}
		cmd.Cursor = p.Cursor
		for _, ev := range p.Events {
			seen++
			want := "STEP"
			switch {
			case seen == 1:
				want = "RUN_STARTED"
			case seen == 2:
				want = "TASK_QUEUED"
			case seen > n && (seen-n)%2 == 1:
				want = "RUN_PAUSED"
			case seen > n:
				want = "RUN_RUNNING"
			}
			if ev.Generation != 0 || ev.Run != r.ID || ev.Type != want || ev.Sequence != seen {
				t.Fatalf("wrong event at %d: %v", seen, ev)
			}
		}
		reads++
	}
	end = capacityPhase(l, "dense-page", pool)
	page()
	end()
	if seen != 256 {
		t.Fatal("cold count")
	}
	pool.Reset()
	type report struct {
		times []time.Duration
		err   error
	}
	done := make(chan report, 1)
	stop, halt := context.WithCancel(ctx)
	defer halt()
	start = time.Now()
	go func(cur store.Run) {
		var out report
		defer func() { done <- out }()
		for range writes {
			select {
			case <-stop.Done():
				out.err = stop.Err()
				return
			case <-time.After(10 * time.Millisecond):
			}
			begin := time.Now()
			cur, out.err = l.flip(cur, rand.Text())
			if out.err != nil {
				return
			}
			out.times = append(out.times, time.Since(begin))
		}
	}(r)
	var result report
	during := 0
	for done != nil || seen < n+1+writes {
		select {
		case <-ctx.Done():
			t.Fatal("timeout", seen)
		case result = <-done:
			check(t, result.err)
			during = seen
			done = nil
		default:
			last := seen
			page()
			if seen == last {
				time.Sleep(3 * time.Millisecond)
			}
		}
	}
	if seen != n+1+writes || during <= n+1 || trace.frames.Load() != 1 || len(result.times) != writes || conflicts != 0 {
		t.Fatal("progress", seen, during, trace.frames.Load(), conflicts)
	}
	s := l.liveSize(r.ID)
	if s > small+32 {
		t.Fatal("growing restart image", s)
	}
	slices.Sort(result.times)
	t.Logf("writer elapsed=%s writes=%d p50=%s p99=%s latest bytes=%d events=%d pages=%d retries=%d frames=%d seenDuring=%d", time.Since(start), writes, result.times[writes/2], result.times[(writes*99+99)/100-1], s, seen, reads, conflicts, trace.frames.Load(), during)
	l.count("evidence_incident WHERE ns=$1", 0)
	l.count("history WHERE ns=$1", seen)
	l.chainTrace(r.ID, 200)
}
