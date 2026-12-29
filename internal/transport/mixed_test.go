package transport

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"slices"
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
	governed := os.Getenv("TESSORA_GOVERNANCE") == "1"
	capacity := os.Getenv("TESSORA_CAPACITY") == "1"
	ctx := t.Context()
	url := localNATS(t)
	type lane struct {
		b                  Broker
		work, results      jetstream.Consumer
		echo, window, undo string
		n, count           int
		h                  *triggerHost
		op                 store.Session
		killed             bool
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
		l2 := &lane{b: b, work: work, results: c, echo: task.ID, window: win.ID, undo: undo.ID, n: n}
		if governed {
			l2.h, l2.op = governedHost(t, b, pub(parallelEcho).ID)
			cfg := c.CachedInfo().Config
			cfg.AckWait = 3 * time.Second
			l2.results, e = b.JS.UpdateConsumer(ctx, "RESULTS", cfg)
			check(t, e)
		}
		lanes[b.Service.Tenant] = l2
		brokers = append(brokers, b)
	}
	if _, e = NewTenantScheduler([]Broker{brokers[0], brokers[0]}); e == nil {
		t.Fatal("duplicate tenant")
	}
	s, e := NewTenantScheduler(brokers)
	check(t, e)
	var dense *denseWalk
	if os.Getenv("TESSORA_DENSE_MIX") == "1" {
		dense = &denseWalk{l: operatorLab(t), n: 100000}
		dense.l.seedDense(dense.n)
		end := capacityPhase(dense.l, "mixed-page")
		t.Logf("first dense page with verification %s", dense.page(192))
		end()
		defer capacityPhase(dense.l, "mixed", brokers[0].DB.Pool, brokers[1].DB.Pool)()
	}
	start := time.Now()
	var longest time.Duration
	var timings, light []time.Duration
	turns, cycles, deliveries := 0, 0, 0
	for time.Since(start) < dur {
		// Reproduce the same launch order in each pair of measurements.
		// A separate scope converts a legacy prefix during every 20th
		// cycle. Seed outside the timed section, then overlap the flip
		// with real tenant work. It never publishes to either tenant.
		var other *lab
		var old store.Run
		if capacity && cycles%20 == 0 {
			other, old = liveFixture(t, 4096)
		}
		begin := time.Now()
		var conversion chan error
		if other != nil {
			conversion = make(chan error, 1)
			go func() {
				_, err := other.flip(old, rand.Text())
				conversion <- err
			}()
		}
		var lightStart time.Time
		pending := map[string]map[string]string{}
		var order []string
		if capacity {
			for j := range brokers {
				order = append(order, brokers[(cycles+j)%len(brokers)].Service.Tenant)
			}
		} else {
			for tenant := range lanes {
				order = append(order, tenant)
			}
		}
		for _, tenant := range order {
			l := lanes[tenant]
			if capacity && l.n == 1 {
				lightStart = time.Now()
			}
			pending[tenant] = map[string]string{}
			if governed {
				triggered := l.h.mixedTurn(t, l.op, cycles)
				pending[tenant][triggered.ID] = "COMPLETED"
			}
			launch := func(rel string, input obj, want string) {
				r, e := l.b.DB.Start(ctx, l.b.Service, rand.Text(), rel, rand.Text(), input)
				check(t, e)
				if governed && rel == l.window && r.Status != "WAITING" {
					t.Fatal("no durable wait", r.Status)
				}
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
		if dense != nil {
			dense.page(192)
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
				first := 1
				if governed && !l.killed && cycles == 3 {
					killResult(t, l.b, url, l.results, pub.Sequence)
					l.killed = true
					first = 2
				}
				for j := first; j <= 2; j++ {
					r, e := l.results.Next(jetstream.FetchMaxWait(8 * time.Second))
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
				if lanes[tenant].n == 1 && len(runs) == 0 && !lightStart.IsZero() {
					light = append(light, time.Since(lightStart))
					lightStart = time.Time{}
				}
				left += len(runs)
			}
			if left == 0 {
				break
			}
		}
		if other != nil {
			check(t, <-conversion)
			other.count("runs WHERE ns=$1 AND snapshot#>>'{Live,Count}'='4097'", 1)
			other.db.Pool.Close()
			other.admin.Close()
		}
		cycles++
		timings = append(timings, time.Since(begin))
		longest = max(longest, time.Since(begin))
		if cycles%20 == 0 || cycles == 1 {
			t.Logf("cycles=%d elapsed=%s longest=%s", cycles, time.Since(start), longest)
		}
		time.Sleep(min(3*time.Second-time.Since(begin), dur-time.Since(start)))
	}
	for _, l := range lanes {
		extra := 0
		if governed {
			extra = 2
			if !l.killed || testSQL(t, l.b, "SELECT count(*) FROM wf.trigger_firing") != cycles || testSQL(t, l.b, "SELECT count(*) FROM wf.history WHERE event_type='JOIN_RELEASED'") != cycles {
				t.Fatal("mixed ledger mismatch")
			}
			for _, c := range []jetstream.Consumer{l.results, l.work} {
				info, err := c.Info(ctx)
				check(t, err)
				if info.NumPending != 0 || info.NumAckPending != 0 {
					t.Fatal("broker backlog")
				}
			}
		}
		if l.count != cycles*(l.n+1+extra) || testSQL(t, l.b, "SELECT count(*) FROM wf.outputs") != l.count || testSQL(t, l.b, "SELECT count(*) FROM wf.history WHERE event_type='COMPENSATION_COMPLETED'") != cycles {
			t.Fatal("incomplete or duplicate results", l.count)
		}
	}
	if dense != nil {
		t.Logf("mixed dense ordered=%d", dense.seen)
		if dur >= 30*time.Minute && dense.seen != dense.n {
			t.Fatal("incomplete dense walk")
		}
	}
	roots := 8
	if governed {
		roots = 10
		if capacity {
			if len(light) != cycles {
				t.Fatal("missing lighter tenant observations")
			}
			slices.Sort(light)
			t.Logf("lighter tenant cycles=%d p99_us=%d", cycles, light[(99*cycles+99)/100-1].Microseconds())
		}
		slices.Sort(timings)
		p99 := timings[(99*len(timings)+99)/100-1]
		t.Logf("cycle p99=%s, broker backlog=0, receiver kills=2", p99)
		if dur >= 30*time.Minute && (cycles < 540 || p99 > 5*time.Second) {
			t.Fatal("paced acceptance threshold")
		}
	}
	t.Logf("elapsed=%s cycles=%d roots=%d results=%d redeliveries=%d rounds=%d longest=%s", time.Since(start), cycles, roots*cycles, deliveries, deliveries, turns, longest)
}
