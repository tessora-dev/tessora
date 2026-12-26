package transport

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"github.com/nats-io/nats.go/jetstream"
)

func TestMixedSoak(t *testing.T) {
	if os.Getenv("TESSORA_LOAD") != "mixed" {
		t.Skip("opt-in mixed soak")
	}
	dur, e := time.ParseDuration(os.Getenv("TESSORA_MIXED_DURATION"))
	check(t, e)
	if dur <= 0 {
		t.Fatal("duration")
	}
	ctx := t.Context()
	url := localNATS(t)
	type lane struct {
		b                  Broker
		work, results      jetstream.Consumer
		echo, window, undo string
		n, count           int
	}
	lanes := map[string]*lane{}
	var brokers []Broker
	for _, n := range []int{3, 1} {
		b := testBroker(t, strings.ToLower(rand.Text()), url)
		b.RedeliverEcho = true
		c, e := b.Setup(ctx)
		check(t, e)
		work, e := b.JS.Consumer(ctx, "WORK", "work-"+b.Service.Tenant+"-echo")
		check(t, e)
		l := lab{t: t, db: b.DB, scope: b.Service}
		pub := func(src string) store.Release { v, e := l.publishChild(src); check(t, e); return v }
		leaf := pub(immediateChild)
		task := pub(undoChild)
		win := pub(strings.Replace(windowFlow(leaf.Digest), "limit: 128, window: 8", "limit: 3, window: 2", 1))
		undo := pub(`- {id: first, kind: call, deadline: 1h, uses: "release:` + leaf.Digest + `", bind: {input: {text: one}, compensate: "release:` + task.Digest + `"}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`)
		lanes[b.Service.Tenant] = &lane{b, work, c, task.ID, win.ID, undo.ID, n, 0}
		brokers = append(brokers, b)
	}
	if _, e = NewTenantScheduler([]Broker{brokers[0], brokers[0]}); e == nil {
		t.Fatal("duplicate tenant")
	}
	s, e := NewTenantScheduler(brokers)
	check(t, e)
	start := time.Now()
	var longest time.Duration
	turns, cycles, deliveries := 0, 0, 0
	for time.Since(start) < dur {
		begin := time.Now()
		pending := map[string]map[string]string{}
		for tenant, l := range lanes {
			pending[tenant] = map[string]string{}
			launch := func(rel string, input obj, want string) {
				r, e := l.b.DB.Start(ctx, l.b.Service, rand.Text(), rel, rand.Text(), input)
				check(t, e)
				pending[tenant][r.ID] = want
			}
			for range l.n {
				launch(l.echo, obj{"text": "sample"}, "COMPLETED")
			}
			launch(l.window, obj{"items": []any{obj{"text": "one"}, obj{"text": "two"}, obj{"text": "three"}}}, "COMPLETED")
			launch(l.undo, obj{}, "REJECTED")
			if cycles%10 == 0 {
				check(t, l.b.DB.Rebuild(ctx, l.b.Service))
			}
		}
		for i := 0; ; i++ {
			if i >= 20 {
				t.Fatal("stalled cycle", cycles)
			}
			batch := s.Round(ctx)
			if len(batch) != 2 || batch[0].Tenant != brokers[turns%2].Service.Tenant || batch[0].Tenant == batch[1].Tenant {
				t.Fatal("tenant rotation")
			}
			turns++
			for _, v := range batch {
				if v.Err != nil {
					t.Fatalf("cycle %d round %d tenant %s elapsed %s: %v", cycles, i, v.Tenant, time.Since(begin), v.Err)
				}
				l := lanes[v.Tenant]
				if i == 0 && v.Delivery.ID == "" {
					t.Fatal("eligible queue missed first turn")
				}
				if v.Delivery.ID == "" || v.Delivery.Pool == "" {
					continue
				}
				m, e := l.work.Next(jetstream.FetchMaxWait(3 * time.Second))
				check(t, e)
				var f result
				check(t, json.Unmarshal(m.Data(), &f))
				p := l.b.Workers["echo"]
				if f.ID != v.Delivery.ID || f.Tenant != p.Tenant || f.Namespace != p.Namespace {
					t.Fatal("crossed dispatch")
				}
				a, e := l.b.DB.Claim(ctx, p, rand.Text(), f.TaskID, f.DispatchID)
				check(t, e)
				id := rand.Text()
				data, e := json.Marshal(obj{"id": id, "kind": "result", "version": 1, "tenant": p.Tenant, "namespace": p.Namespace, "pool": p.Pool, "executionId": f.ExecutionID, "taskId": f.TaskID, "dispatchId": f.DispatchID, "attemptId": a.Attempt, "epoch": a.Epoch, "status": "success", "payload": obj{"text": "ok"}})
				check(t, e)
				pub, e := l.b.JS.Publish(ctx, "evt.v1."+p.Tenant+".echo.result", data, jetstream.WithMsgID(id))
				check(t, e)
				check(t, m.DoubleAck(ctx))
				for j := 1; j <= 2; j++ {
					r, e := l.results.Next(jetstream.FetchMaxWait(3 * time.Second))
					check(t, e)
					meta, e := r.Metadata()
					check(t, e)
					if meta.Sequence.Stream != pub.Sequence || int(meta.NumDelivered) != j {
						t.Fatal("result delivery")
					}
					check(t, l.b.Receive(ctx, r))
				}
				deliveries++
				l.count++
			}
			left := 0
			for tenant, runs := range pending {
				b := lanes[tenant].b
				for id, want := range runs {
					r, e := b.DB.Get(ctx, b.Service, id)
					check(t, e)
					if r.Status == want {
						delete(runs, id)
					} else if r.Status == "INCIDENT" {
						t.Fatal("incident", id)
					}
				}
				left += len(runs)
			}
			if left == 0 {
				break
			}
		}
		cycles++
		longest = max(longest, time.Since(begin))
		if cycles%20 == 0 || cycles == 1 {
			t.Logf("cycles=%d elapsed=%s longest=%s", cycles, time.Since(start), longest)
		}
		time.Sleep(min(3*time.Second-time.Since(begin), dur-time.Since(start)))
	}
	for _, l := range lanes {
		if l.count != cycles*(l.n+1) || testSQL(t, l.b, "SELECT count(*) FROM wf.outputs") != l.count || testSQL(t, l.b, "SELECT count(*) FROM wf.history WHERE event_type='COMPENSATION_COMPLETED'") != cycles {
			t.Fatal("incomplete or duplicate results", l.count)
		}
	}
	t.Logf("elapsed=%s cycles=%d roots=%d results=%d redeliveries=%d rounds=%d longest=%s", time.Since(start), cycles, 8*cycles, deliveries, deliveries, turns, longest)
}
