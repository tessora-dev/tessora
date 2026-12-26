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
	r := l.startFlow(strings.Replace(parallelReview, "quorum:2", "any", 1), in)
	check(t, b.Relay(ctx, nil))
	other, c := startHost()
	msg, err := c.Next(jetstream.FetchMaxWait(8 * time.Second))
	check(t, err)
	// Either the verified signal or the real worker can take the last slot.
	begin := make(chan struct{})
	done := make(chan error, 1)
	go func() { <-begin; done <- other.Receive(ctx, msg) }()
	close(begin)
	l.sendReceipt(in)
	check(t, <-done)
	run, err := other.DB.Get(ctx, l.scope, r.ID)
	check(t, err)
	if run.Status != "COMPLETED" {
		t.Fatal(run)
	}
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
	l.count("human_task WHERE ns=$1 AND status='CANCELLED'", 1)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
	l.count(`runs r WHERE ns=$1 AND ((snapshot->'Summary'->'winners'='["c"]'::jsonb AND EXISTS(SELECT FROM wf.outputs WHERE ns=r.ns) AND NOT EXISTS(SELECT FROM wf.signals WHERE ns=r.ns AND consumed_by IS NOT NULL)) OR (snapshot->'Summary'->'winners'='["b"]'::jsonb AND NOT EXISTS(SELECT FROM wf.outputs WHERE ns=r.ns) AND EXISTS(SELECT FROM wf.signals WHERE ns=r.ns AND consumed_by IS NOT NULL)))`, 1)
	info, err := c.Info(ctx)
	check(t, err)
	if info.NumAckPending != 0 || info.AckFloor.Stream != 1 {
		t.Fatal(info.AckFloor)
	}
}
