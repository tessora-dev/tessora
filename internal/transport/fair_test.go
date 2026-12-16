package transport

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/store"
)

func TestT38(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	t.Logf("binarySHA256=%s", buildDigest(t))
	ctx := t.Context()
	b := testBroker(t, strings.ToLower(rand.Text()), localNATS(t))
	_, err := b.Setup(ctx)
	check(t, err)
	c, err := b.JS.Consumer(ctx, "WORK", "work-"+b.Service.Tenant+"-echo")
	check(t, err)
	var ring []Partition
	workers := map[string]store.Principal{}
	type sample struct {
		count, last, gap int
		total, oldest    time.Duration
		first            string
	}
	samples := map[string]*sample{}
	for _, q := range []struct {
		ns, class    string
		weight, size int
	}{
		{"bulk", "batch", 4, 150}, {"urgent", "interactive", 2, 40}, {"small", "batch", 1, 20},
	} {
		scope := b
		scope.Service.Namespace = q.ns
		worker := b.Workers["echo"]
		worker.Namespace = q.ns
		workers[q.ns] = worker
		samples[q.ns] = &sample{}
		ring = append(ring, Partition{Broker: scope, Class: q.class, Weight: q.weight, Cost: 1})
		plan, e := compiler.Child(q.ns, "lab.echo@1.0.0")
		check(t, e)
		rel, e := b.DB.Publish(ctx, scope.Service, rand.Text(), plan.Graph(), plan.LockDigest())
		check(t, e)
		for range q.size {
			_, e = b.DB.Start(ctx, scope.Service, rand.Text(), rel.ID, rand.Text(), obj{"text": "sample"})
			check(t, e)
		}
	}
	for _, q := range ring {
		stats, e := b.DB.Backlog(ctx, q.Broker.Service)
		check(t, e)
		if len(stats) != 2 || stats[0].Pending+stats[1].Pending == 0 {
			t.Fatal("missing eligible backlog")
		}
	}
	d, err := NewDispatcher(ring, 1)
	check(t, err)
	for i := 1; i <= 147; i++ {
		item, e := d.Dispatch(ctx)
		check(t, e)
		if item.ID == "" {
			t.Fatalf("idle turn %d", i)
		}
		age := time.Since(item.Ready)
		m, e := c.Next(jetstream.FetchMaxWait(2 * time.Second))
		check(t, e)
		var f result
		check(t, json.Unmarshal(m.Data(), &f))
		w, ok := workers[f.Namespace]
		if !ok || f.ID != item.ID || f.Tenant != w.Tenant {
			t.Fatal("unexpected dispatch")
		}
		if i <= 140 {
			s := samples[f.Namespace]
			if s.first == "" {
				s.first = f.ID
			}
			s.count++
			s.gap = max(s.gap, i-s.last)
			s.last = i
			s.total += age
			s.oldest = max(s.oldest, age)
		} else if f.Namespace != "bulk" {
			t.Fatal("unused share not borrowed")
		}
		lease, e := b.DB.Claim(ctx, w, rand.Text(), f.TaskID, f.DispatchID)
		check(t, e)
		check(t, b.DB.Apply(ctx, w, rand.Text(), store.Result{Run: f.ExecutionID, Task: f.TaskID, Dispatch: f.DispatchID, Attempt: lease.Attempt, Epoch: lease.Epoch, Status: "success", Payload: obj{"text": "sample"}}))
		check(t, m.DoubleAck(ctx))
	}
	for _, q := range ring {
		ns := q.Broker.Service.Namespace
		s := samples[ns]
		if s.count != 20*q.Weight || s.gap > 7 {
			t.Fatalf("%s unfair %+v", ns, s)
		}
		t.Logf("T38 ns=%s class=%s share=%d/140 mean_age=%s max_age=%s max_gap=%d dispatch=%s", ns, q.Class, s.count, s.total/time.Duration(s.count), s.oldest, s.gap, s.first)
	}
	// Even when SQL has more work, hold the next publication until ack.
	a, err := d.Dispatch(ctx)
	check(t, err)
	z, err := d.Dispatch(ctx)
	check(t, err)
	if a.ID == "" || z.ID != "" {
		t.Fatal("pending limit bypassed")
	}
}
