package transport

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Count relational rows actually returned by the warm read path, rather
// than relying on a timing threshold that changes across machines.
type denseProbe struct {
	frames, ranges, rows    atomic.Int64
	beforeView, beforeFrame func()
}
type rangeKey struct{}

func (p *denseProbe) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if p.beforeView != nil && strings.Contains(q.SQL, "r.event_stamp END,l.digest") {
		p.beforeView()
	}
	if strings.Contains(q.SQL, "ledger.sequence, ledger.id, ledger.event_type, ledger.payload") {
		p.frames.Add(1)
		if p.beforeFrame != nil {
			p.beforeFrame()
		}
	}
	if strings.Contains(q.SQL, "SELECT sequence,id,event_type,payload FROM wf.history") {
		p.ranges.Add(1)
		return context.WithValue(ctx, rangeKey{}, true)
	}
	return ctx
}
func (p *denseProbe) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryEndData) {
	if ctx.Value(rangeKey{}) != nil {
		p.rows.Add(q.CommandTag.RowsAffected())
	}
}
func TestDenseReadBudget(t *testing.T) {
	l := operatorLab(t)
	w := denseWalk{l: l, n: 2000}
	l.seedDense(w.n)
	cfg := l.db.Pool.Config()
	probe := new(denseProbe)
	cfg.ConnConfig.Tracer = probe
	pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
	check(t, e)
	defer pool.Close()
	l.db.Pool = pool
	l.api = AccessHandler(l.db, l.scope, nil)
	w.page(1)
	if probe.frames.Load() != 1 {
		t.Fatal("first read must validate the frame")
	}
	pool.Reset()
	for range 10 {
		w.page(7)
	}
	if probe.frames.Load() != 1 || probe.ranges.Load() != 10 || probe.rows.Load() != 70 {
		t.Fatal("unexpected hot read cost", probe.frames.Load(), probe.ranges.Load(), probe.rows.Load())
	}
	l.exec("UPDATE wf.runs SET snapshot=snapshot WHERE ns=$1 AND id='0'")
	w.page(1)
	if probe.frames.Load() != 2 {
		t.Fatal("changed layout reused a cached frame")
	}
}

// Commit a genuine worker result between headFor and the first view query.
// The trace hook runs on the reader, the writer uses its original pool.
func TestDenseConcurrentAppend(t *testing.T) {
	l := operatorLab(t)
	id := l.startFlow(undoChild, obj{"text": "interleave"}).ID
	first := l.page(id, obj{"action": "events", "limit": 1}, 200)
	cmd := obj{"action": "events", "limit": 256, "cursor": first["cursor"]}
	reader := *l
	cfg := l.db.Pool.Config()
	var fired atomic.Bool
	cfg.ConnConfig.Tracer = &denseProbe{beforeView: func() {
		if fired.CompareAndSwap(false, true) {
			l.applyItem("interleave", "success")
		}
	}}
	pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
	check(t, e)
	defer pool.Close()
	reader.db.Pool = pool
	reader.api = AccessHandler(reader.db, l.scope, nil)
	if got := reader.page(id, cmd, 409)["code"]; !fired.Load() || got != "REVISION_CONFLICT" {
		t.Fatalf("append reported as %v", got)
	}
	l.count("evidence_incident WHERE ns=$1", 0)
	page := reader.page(id, cmd, 200)
	events := page["events"].([]any)
	if events[0].(obj)["sequence"] != float64(2) || events[len(events)-1].(obj)["type"] != "RUN_COMPLETED" {
		t.Fatal("retry lost append")
	}
}
