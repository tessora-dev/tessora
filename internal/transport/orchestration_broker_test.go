package transport

import (
	"context"
	"crypto/rand"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/store"
	sdk "example.com/tessora/sdk/go"
)

// A result is already durable in JetStream but not yet applied when another
// branch can win. A different scheduler consumes it over a separate connection.
func TestOrchestrationBroker(t *testing.T) {
	for _, mode := range []string{"any", "quorum:2"} {
		t.Run(mode, func(t *testing.T) { brokerRace(t, mode) })
	}
}

func brokerRace(t *testing.T, mode string) {
	l := evidenceLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	url := localNATS(t)
	startHost := func() (Broker, jetstream.Consumer) {
		b := testBroker(t, l.scope.Tenant, url)
		b.Service = l.scope
		b.DB.Pack = l.db.Pack
		for k, p := range b.Workers {
			p.Namespace = l.scope.Namespace
			b.Workers[k] = p
		}
		c, err := b.Setup(ctx)
		check(t, err)
		return b, c
	}
	b, _ := startHost()
	token := rand.Text()
	api := httptest.NewServer(Handler(b.DB, map[string]store.Principal{token: b.Workers["echo"]}))
	defer api.Close()
	serveRuntime(t, b)
	worker := sdk.Worker{JS: b.JS, Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Pool: "echo", API: api.URL, Session: token, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
	stopCtx, stop := context.WithCancel(ctx)
	ended := make(chan error, 1)
	defer func() {
		stop()
		select {
		case err := <-ended:
			if err != nil && err != context.Canceled {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("worker shutdown")
		}
	}()
	go func() { ended <- worker.Run(stopCtx) }()
	in := l.caseInput()
	r := l.startFlow(strings.Replace(parallelReview, "quorum:2", mode, 1), in)
	if mode != "any" {
		path := l.path(r.ID)
		l.call("john", path+"/decisions", decision(l.call("john", path, nil, 200)), 200)
	}
	check(t, b.Relay(ctx, nil))
	other, c := startHost()
	msg, err := c.Next(jetstream.FetchMaxWait(8 * time.Second))
	check(t, err)
	// Hold the exact run row until PostgreSQL sees *both* blocked
	// transactions. The second may queue behind the first tuple waiter.
	tx, err := l.admin.Begin(ctx)
	check(t, err)
	defer tx.Rollback(t.Context())
	var pid int
	check(t, tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM wf.runs WHERE tenant=$1 AND ns=$2 AND id=$3 FOR UPDATE", l.scope.Tenant, l.scope.Namespace, r.ID).Scan(&pid))
	done := make(chan error, 2)
	go func() { done <- other.Receive(ctx, msg) }()
	go func() { done <- l.receipt(in) }()
	for {
		var blocked int
		check(t, tx.QueryRow(ctx, `WITH RECURSIVE waiting(pid) AS (
 SELECT $1::integer UNION SELECT l.pid FROM pg_locks l JOIN waiting w ON w.pid=ANY(pg_blocking_pids(l.pid)) WHERE NOT l.granted
 ) SELECT count(*)-1 FROM waiting`, pid).Scan(&blocked))
		if blocked == 2 {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("returned before contention: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	check(t, tx.Commit(ctx))
	for range 2 {
		check(t, <-done)
	}
	run, err := other.DB.Get(ctx, l.scope, r.ID)
	check(t, err)
	if run.Status != "COMPLETED" {
		t.Fatal(run)
	}
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
	if mode == "any" {
		l.count("human_task WHERE ns=$1 AND status='CANCELLED'", 1)
	} else {
		l.count("human_task WHERE ns=$1 AND status='DECIDED'", 1)
	}
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
	prefix := ""
	if mode != "any" {
		prefix = `"a",`
	}
	l.count(`runs r WHERE ns=$1 AND ((snapshot->'Summary'->'winners'='[`+prefix+`"c"]'::jsonb AND EXISTS(SELECT FROM wf.outputs WHERE ns=r.ns) AND NOT EXISTS(SELECT FROM wf.signals WHERE ns=r.ns AND consumed_by IS NOT NULL)) OR (snapshot->'Summary'->'winners'='[`+prefix+`"b"]'::jsonb AND NOT EXISTS(SELECT FROM wf.outputs WHERE ns=r.ns) AND EXISTS(SELECT FROM wf.signals WHERE ns=r.ns AND consumed_by IS NOT NULL)))`, 1)
	info, err := c.Info(ctx)
	check(t, err)
	if info.NumAckPending != 0 || info.AckFloor.Stream != 1 {
		t.Fatal(info.AckFloor)
	}
}
