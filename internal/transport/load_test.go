package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/telemetry"
	sdk "example.com/tessora/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The timed window excludes provisioning, prefill and drain. Closed-loop
// concurrency counts one slot per outstanding workflow until durable success.
func TestT35(t *testing.T) {
	if os.Getenv("TESSORA_LOAD") == "" {
		t.Skip("run tests/load.sh")
	}
	duration := 30 * time.Minute
	if os.Getenv("TESSORA_LOAD") == "smoke" {
		duration = 20 * time.Second
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := testBroker(t, strings.ToLower(rand.Text()), localNATS(t))
	c, err := b.Setup(ctx)
	check(t, err)
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	defer admin.Close()
	plan, err := compiler.Child("lab", "lab.echo@1.0.0")
	check(t, err)
	rel, err := b.DB.Publish(ctx, b.Service, rand.Text(), plan.Graph(), plan.LockDigest())
	check(t, err)
	start := func() error {
		_, e := b.DB.Start(ctx, b.Service, rand.Text(), rel.ID, rand.Text(), obj{"text": "sample"})
		return e
	}
	token := rand.Text()
	api := httptest.NewServer(telemetry.HTTP(Handler(b.DB, map[string]store.Principal{token: b.Workers["echo"]})))
	defer api.Close()
	var version string
	check(t, admin.QueryRow(ctx, "SHOW server_version").Scan(&version))
	t.Logf("tenant=%s postgres=%s release=%s seed=echo-v1 duration=%s", b.Service.Tenant, version, rel.Digest, duration)
	for range 100 {
		check(t, start())
	}
	fail := make(chan error, 16)
	for range 2 {
		w := sdk.Worker{JS: b.JS, Tenant: b.Service.Tenant, Namespace: "lab", Pool: "echo", API: api.URL, Session: token, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
		go func() {
			if e := w.Run(ctx); e != nil && ctx.Err() == nil {
				fail <- e
			}
		}()
	}
	done := make(chan string, 100)
	sub, err := c.Consume(func(m jetstream.Msg) {
		var f result
		if e := json.Unmarshal(m.Data(), &f); e != nil {
			fail <- e
			return
		}
		if e := b.Receive(ctx, m); e != nil {
			fail <- e
			return
		}
		select {
		case done <- f.ExecutionID:
		case <-ctx.Done():
		}
	})
	check(t, err)
	defer sub.Stop()
	seen := map[string]bool{}
	tick := time.NewTicker(16 * time.Millisecond)
	defer tick.Stop()
	began := time.Now()
	next := began.Add(time.Minute)
	previous, duplicates := 0, 0
	var windows []int
	var backlog []int
	// Each completion starts one replacement. The rate is the offered
	// dispatch cadence. Only committed TASK_SUCCEEDED events count below.
	for time.Since(began) < duration {
		select {
		case <-tick.C:
			check(t, b.Relay(ctx, nil))
		case e := <-fail:
			t.Fatal(e)
		case id := <-done:
			if seen[id] {
				duplicates++
				continue
			}
			seen[id] = true
			check(t, start())
		}
		if !time.Now().Before(next) {
			windows = append(windows, len(seen)-previous)
			previous = len(seen)
			pending := testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE published_at IS NULL")
			backlog = append(backlog, pending)
			t.Logf("minute=%d completions=%d pending=%d", len(windows), windows[len(windows)-1], pending)
			next = next.Add(time.Minute)
		}
	}
	elapsed := time.Since(began)
	completed := len(seen)
	end := time.Now().Add(30 * time.Second)
	for len(seen) < completed+100 {
		if time.Now().After(end) {
			t.Fatal("drain timeout", len(seen), completed)
		}
		select {
		case e := <-fail:
			t.Fatal(e)
		case id := <-done:
			if seen[id] {
				duplicates++
			}
			seen[id] = true
		case <-tick.C:
			check(t, b.Relay(ctx, nil))
		}
	}
	var accepted, distinct, failed, attempts, pending int
	var quantiles []float64
	tenant := b.Service.Tenant
	check(t, admin.QueryRow(ctx, `SELECT count(*),count(DISTINCT payload->>'taskId') FROM wf.history WHERE tenant=$1 AND ns='lab' AND event_type='TASK_SUCCEEDED'`, tenant).Scan(&accepted, &distinct))
	check(t, admin.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state<>'COMPLETED') FROM wf.runs WHERE tenant=$1 AND ns='lab'`, tenant).Scan(&failed))
	check(t, admin.QueryRow(ctx, "SELECT count(*) FROM wf.attempts WHERE tenant=$1 AND ns='lab'", tenant).Scan(&attempts))
	check(t, admin.QueryRow(ctx, `SELECT count(*) FILTER(WHERE published_at IS NULL),percentile_cont(ARRAY[0.50,0.95,0.99]) WITHIN GROUP (ORDER BY extract(epoch FROM published_at-due_at)*1000) FROM wf.outbox WHERE tenant=$1 AND ns='lab'`, tenant).Scan(&pending, &quantiles))
	rate := float64(completed) / elapsed.Seconds()
	report, _ := json.Marshal(obj{"durationSeconds": elapsed.Seconds(), "concurrency": 100, "completedInWindow": completed, "tasksPerSecond": rate, "minuteCompletions": windows, "minuteBacklog": backlog, "readyToDispatchMsP50P95P99": quantiles, "acceptedIncludingDrain": accepted, "duplicateAccepted": accepted - distinct, "duplicateDeliveries": duplicates, "attempts": attempts, "failed": failed, "pendingAfterDrain": pending, "releaseDigest": rel.Digest})
	t.Logf("T35 %s", report)
	if accepted != len(seen) || accepted != distinct || failed != 0 || pending != 0 || rate < 50 || len(quantiles) != 3 || quantiles[1] >= 2000 {
		t.Fatal("load objective missed")
	}
}
