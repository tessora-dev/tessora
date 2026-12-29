package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestStreamCursor(t *testing.T) {
	for _, when := range []int32{1, 2} {
		l, r := liveFixture(t, 256)
		r, e := l.flip(r, rand.Text())
		check(t, e)
		m := l.page(r.ID, obj{"action": "events", "limit": 256}, 200)
		m = l.page(r.ID, obj{"action": "events", "cursor": m["cursor"], "limit": 1}, 200)
		reader := *l
		cfg := l.db.Pool.Config()
		var n atomic.Int32
		cfg.ConnConfig.Tracer = &denseProbe{beforeView: func() {
			if n.Add(1) == when {
				_, err := l.flip(r, rand.Text())
				check(t, err)
			}
		}}
		pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
		check(t, e)
		defer pool.Close()
		reader.db.Pool = pool
		reader.api = AccessHandler(reader.db, l.scope, nil)
		for i := 0; i < 2; i++ {
			m = reader.page(r.ID, obj{"action": "events", "cursor": m["cursor"], "limit": 10}, 200)
			events, _ := m["events"].([]any)
			if int32(i+1) == when {
				if len(events) != 1 || events[0].(obj)["sequence"] != float64(258) || m["status"] != "RUNNING" {
					t.Fatal(m)
				}
			} else if len(events) != 0 {
				t.Fatal("duplicate or premature append", m)
			}
		}
		if n.Load() != 4 {
			t.Fatal(n.Load())
		}
	}
}

func TestStreamClose(t *testing.T) {
	n := 512
	if os.Getenv("TESSORA_STREAM_SCALE") == "1" {
		n = 100000
	}
	l, r := liveFixture(t, n)
	for range 2 {
		var e error
		r, e = l.flip(r, rand.Text())
		check(t, e)
	}
	p, f := l.claimEcho("live")
	f.Status = "success"
	key := rand.Text()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	started := time.Now()
	check(t, l.db.Apply(t.Context(), p, key, f))
	elapsed := time.Since(started)
	runtime.ReadMemStats(&after)
	alloc := after.TotalAlloc - before.TotalAlloc
	size := l.liveSize(r.ID)
	t.Logf("prefix=%d final=%d alloc=%d apply=%s", n, size, alloc, elapsed)
	if size > 4096 || n == 100000 && alloc > 8<<20 {
		t.Fatal("unbounded close", size, alloc)
	}
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot ? 'Closed' AND NOT snapshot ? 'Live'", 1)
	check(t, l.db.Apply(t.Context(), p, key, f))
	l.count("outputs WHERE ns=$1", 1)
	l.count("history WHERE ns=$1 AND event_type='RUN_COMPLETED'", 1)
	for _, q := range []string{
		"INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload) VALUES('acme',$1,$2,200000,'late','STEP','kernel','{}')",
		"UPDATE wf.runs SET snapshot=snapshot-'Closed' WHERE ns=$1 AND id=$2",
		"UPDATE wf.history SET payload='{}' WHERE ns=$1 AND run_id=$2 AND sequence=5",
	} {
		if _, e := l.admin.Exec(t.Context(), q, l.scope.Namespace, r.ID); e == nil {
			t.Fatal("accepted sealed mutation", q)
		}
	}
	l.db.Pool.Reset()
	l.chainTrace(r.ID, 200)
	l.page(r.ID, obj{"action": "events", "limit": 10}, 200)
}

func TestStreamIncident(t *testing.T) {
	l, priv := incidentLab(t)
	r := l.startFlow(undoChild, obj{"text": "review"})
	for range 260 {
		var err error
		r, err = l.flip(r, rand.Text())
		check(t, err)
	}
	l.applyItem("review", "unknown")
	l.count("runs WHERE ns=$1 AND state='INCIDENT' AND jsonb_array_length(snapshot->'Events')>260", 1)
	approval := l.propose(priv, r.ID)
	l.call("may", reviews, approval, 200)
	out := l.call("ops", reviews, obj{"action": "inspect", "run": r.ID}, 200)
	if out["code"] != "UNKNOWN_OUTCOME" || out["closedByProposal"] != approval["proposal"] {
		t.Fatal(out)
	}
}

func TestStreamLoop(t *testing.T) {
	l := operatorLab(t)
	r := l.startControl()
	for range 260 {
		var err error
		r, err = l.flip(r, rand.Text())
		check(t, err)
	}
	for _, text := range []string{"one", "two"} {
		p, f := l.claimEcho("")
		f.Payload = obj{"text": text}
		check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	}
	l.checkControl(r.ID)
	l.count("runs WHERE ns=$1 AND snapshot ? 'Closed'", 1)
	l.chainTrace(r.ID, 200)
}

func TestStreamCloseRace(t *testing.T) {
	l, r := liveFixture(t, 260)
	p, f := l.claimEcho("live")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(t.Context())
	var pid int
	check(t, tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE", l.scope.Tenant, l.scope.Namespace, r.ID).Scan(&pid))
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- l.db.Apply(ctx, p, rand.Text(), f) }()
	}
	for {
		var n int
		check(t, tx.QueryRow(ctx, `WITH RECURSIVE waiting(pid) AS (
 SELECT $1::integer UNION SELECT l.pid FROM pg_locks l JOIN waiting w ON w.pid=ANY(pg_blocking_pids(l.pid)) WHERE NOT l.granted
 ) SELECT count(*)-1 FROM waiting`, pid).Scan(&n))
		if n == 2 {
			break
		}
		select {
		case err := <-done:
			t.Fatal("before contention", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	check(t, tx.Commit(ctx))
	a, b := <-done, <-done
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, store.ErrStale) {
		t.Fatal("expected one stale result", a, b)
	}
	l.count("outputs WHERE ns=$1", 1)
	l.count("history WHERE ns=$1 AND event_type='RUN_COMPLETED'", 1)
}

func TestStreamWait(t *testing.T) {
	for _, mode := range []string{"human", "reminder"} {
		t.Run(mode, func(t *testing.T) {
			l := cutLab(t)
			in := l.caseInput()
			r := l.startFlow(waiting, in)
			l.seedInline(r, 512)
			l.sendReceipt(in)
			l.count("runs WHERE ns=$1 AND snapshot ? 'Live' AND state='WAITING'", 1)
			if mode == "human" {
				path := l.path(r.ID)
				l.call("john", path+"/decisions", decision(l.call("john", path, nil, 200)), 200)
				l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot ? 'Closed'", 1)
			} else {
				l.now = l.now.Add(25 * time.Hour)
				check(t, l.db.Tick(t.Context(), l.scope))
				l.count("outbox WHERE ns=$1 AND envelope->>'kind'='reminder'", 1)
				l.fresh("ops")
			}
			l.chainTrace(r.ID, 200)
		})
	}
}
