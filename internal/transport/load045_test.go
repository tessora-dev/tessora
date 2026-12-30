package transport

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

// Run real 0.44 clients against separate authenticated services. Only
// dispatch grants are shared. Quota and downstream pressure must return
// the original outbox lease without acknowledging or replacing its work.
func TestPressure045(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" || os.Getenv("TESSORA_LOAD") != "" {
		t.Skip("requires ordinary tests/integration.sh")
	}
	b := testBroker(t, "pressure", localNATS(t))
	ctx := t.Context()
	_, e := b.Setup(ctx)
	check(t, e)
	l := lab{t: t, db: b.DB, scope: b.Service}
	rel, e := l.publishChild(undoChild)
	check(t, e)
	for i := range 3 {
		_, e = b.DB.Start(ctx, b.Service, rand.Text(), rel.ID, fmt.Sprint(i), obj{"text": "one"})
		check(t, e)
	}
	gate, e := NewFairGate(8, map[string]Share{"pressure": {Weight: 1, Rate: 1}})
	check(t, e)
	lane, e := NewFairLane(b, gate, 1)
	check(t, e)
	next := func() Turn { turn := lane.Round(ctx)[0]; check(t, turn.Err); return turn }
	if next().Delivery.ID == "" {
		t.Fatal("no first delivery")
	}
	if blocked := next(); !blocked.BrokerBlocked || blocked.Delivery.ID != "" {
		t.Fatal("missing broker pressure")
	}
	c, e := b.JS.Consumer(ctx, "WORK", "work-pressure-echo")
	check(t, e)
	m, e := c.Next(jetstream.FetchMaxWait(time.Second))
	check(t, e)
	check(t, m.DoubleAck(ctx))
	if blocked := next(); !blocked.QuotaBlocked || blocked.Delivery.ID != "" {
		t.Fatal("missing quota pressure")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE published_at IS NULL AND owner_id IS NULL") != 2 {
		t.Fatal("lost deferred work")
	}
	time.Sleep(550 * time.Millisecond)
	if next().Delivery.ID == "" {
		t.Fatal("no progress after deferral")
	}
	m, e = c.Next(jetstream.FetchMaxWait(time.Second))
	check(t, e)
	check(t, m.DoubleAck(ctx))
	// Cancel after Take while the gate is waiting. Do not wait five
	// seconds for an orphaned delivery lease to expire.
	dispatch, cancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() { _, err := lane.lanes[0].dispatcher.Dispatch(dispatch); result <- err }()
	defer cancel()
	for start := time.Now(); ; {
		gate.mu.Lock()
		waiting := gate.lanes["pressure"].waiter != nil
		gate.mu.Unlock()
		if waiting {
			break
		}
		if time.Since(start) > 2*time.Second {
			t.Fatal("missing grant waiter")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("cancel", err)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE published_at IS NULL AND owner_id IS NULL") != 1 {
		t.Fatal("cancel retained delivery lease")
	}
}

type stats045 struct {
	latency              []time.Duration
	published, throttled int
	oldest               time.Duration
}

// A dedicated pump per tenant matches the server's independent I/O loops.
func runLane045(t *testing.T, p *pilot044, s *TenantScheduler, totals *stats045) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 2)
	go func() {
		var failure error
		p.broker.RunResults(ctx, p.consumer, func(_ jetstream.Msg, e error) {
			if e != nil {
				failure = e
				cancel()
			}
		})
		done <- failure
	}()
	go func() {
		for ctx.Err() == nil {
			turns := s.Round(ctx)
			if ctx.Err() != nil || len(turns) == 0 {
				break
			}
			turn := turns[0]
			if turn.Err != nil {
				done <- turn.Err
				cancel()
				return
			}
			if turn.QuotaBlocked {
				totals.throttled++
			}
			if turn.Delivery.ID != "" {
				totals.published++
				totals.oldest = max(totals.oldest, time.Since(turn.Delivery.Ready))
				continue
			}
			time.Sleep(100 * time.Millisecond)
		}
		done <- nil
	}()
	t.Cleanup(func() {
		cancel()
		for range 2 {
			if e := <-done; e != nil {
				t.Error(e)
			}
		}
		t.Logf("%s published=%d quota_deferrals=%d max_ready_to_publish=%s", p.scope.Tenant, totals.published, totals.throttled, totals.oldest)
	})
}

func (s *stats045) percentile(n int) time.Duration {
	x := slices.Clone(s.latency)
	slices.Sort(x)
	return x[(len(x)*n+99)/100-1]
}

// Schedule against fixed deadlines, never against prior completions.
// Poll all outstanding IDs in one round trip. Include admission delay and
// observation cost, and reject a producer that silently falls behind.
func sample045(t *testing.T, p *pilot044, release string, phase int, start time.Time, seconds, rate int) stats045 {
	t.Helper()
	step := time.Second / time.Duration(rate)
	count := rate * seconds
	pending := map[string]time.Time{}
	minutes := make([]int, (seconds+59)/60)
	var measured stats045
	var lag time.Duration
	end := start.Add(time.Duration(seconds) * time.Second)
	for i := 0; i < count || len(pending) > 0; {
		if time.Now().After(end.Add(30 * time.Second)) {
			t.Fatal("unfinished roots", len(pending))
		}
		due := start.Add(time.Duration(i) * step)
		if i < count && !time.Now().Before(due) {
			lag = max(lag, time.Since(due))
			key := fmt.Sprintf("period-%d-%d", phase, i)
			out := p.request("executions", p.owner, key, obj{"releaseId": release, "businessKey": key, "input": obj{"text": "sample"}}, 202)
			pending[out["id"].(string)] = due
			i++
		}
		if len(pending) > 0 {
			ids := make([]string, 0, len(pending))
			for id := range pending {
				ids = append(ids, id)
			}
			rows, e := p.admin.Query(t.Context(), "SELECT id,state FROM wf.runs WHERE tenant=$1 AND ns='lab' AND id=ANY($2)", p.scope.Tenant, ids)
			check(t, e)
			for rows.Next() {
				var id, state string
				check(t, rows.Scan(&id, &state))
				switch state {
				case "COMPLETED":
					now := time.Now()
					measured.latency = append(measured.latency, now.Sub(pending[id]))
					if now.Before(end) {
						minutes[int(now.Sub(start)/time.Minute)]++
					}
					delete(pending, id)
				case "RUNNING":
				default:
					rows.Close()
					t.Fatal("unexpected root state", state)
				}
			}
			check(t, rows.Err())
			rows.Close()
		}
		if len(pending) == 0 && i < count {
			time.Sleep(time.Until(start.Add(time.Duration(i) * step)))
		} else {
			time.Sleep(10 * time.Millisecond)
		}
	}
	time.Sleep(time.Until(end))
	if len(measured.latency) != count || lag >= step {
		t.Fatal("arrival/observation drift", len(measured.latency), lag)
	}
	for _, n := range minutes {
		if n == 0 {
			t.Fatal("no completions in a scheduled interval")
		}
	}
	t.Logf("phase=%d tenant=%s rate=%d roots=%d p50=%s p95=%s p99=%s max=%s worst_lag=%s per_minute=%v", phase, p.scope.Tenant, rate, count, measured.percentile(50), measured.percentile(95), measured.percentile(99), measured.percentile(100), lag, minutes)
	return measured
}

func TestFairLoad045(t *testing.T) {
	if os.Getenv("TESSORA_LOAD") != "fair045" {
		t.Skip("requires tests/fair045.sh")
	}
	full := os.Getenv("TESSORA_FAIR_SUSTAINED") == "1"
	seconds, warm := 10, 2
	if full {
		seconds, warm = 1800, 15
	}
	t.Logf("binary=%s full=%t seconds=%d warm=%d total=32 acme_cap=8 beta_cap=28", buildDigest(t), full, seconds, warm)
	a, b := setup044(t, "acme", 30), setup044(t, "beta", 70)
	gate, e := NewFairGate(32, map[string]Share{"acme": {Weight: 1, Rate: 8}, "beta": {Weight: 1, Rate: 28}})
	check(t, e)
	releases := map[*pilot044]string{}
	for _, p := range []*pilot044{a, b} {
		rel, e := p.publishChild(undoChild)
		check(t, e)
		releases[p] = rel.ID
		lane, e := NewFairLane(p.broker, gate, 4)
		check(t, e)
		runLane045(t, p, lane, &stats045{})
	}
	var baseline stats045
	var mixed stats045
	for phase := 0; phase < 4; phase++ {
		start := time.Now().Add(200 * time.Millisecond)
		t.Run(fmt.Sprintf("period-%d", phase), func(t *testing.T) {
			for _, p := range []*pilot044{a, b} {
				if phase < 3 && p == b {
					continue
				}
				t.Run(p.scope.Tenant, func(t *testing.T) {
					t.Parallel()
					lab := *p.lab
					copyPilot := *p
					lab.t = t
					copyPilot.lab = &lab
					rate := 1
					if p == b {
						rate = 4
					}
					sample045(t, &copyPilot, releases[p], -phase-1, start, warm, rate)
					observed := sample045(t, &copyPilot, releases[p], phase, start.Add(time.Duration(warm)*time.Second), seconds, rate)
					if p == a {
						if phase == 3 {
							mixed = observed
						} else {
							baseline.latency = append(baseline.latency, observed.latency...)
						}
					}
				})
			}
		})
		if t.Failed() {
			return
		}
	}
	for _, p := range []*pilot044{a, b} {
		n := 4 * (seconds + warm)
		// Count only admissions, excluding release publication receipts. Verify
		// the original key, root, task and output together, not just totals.
		var matched int
		check(t, p.admin.QueryRow(t.Context(), `SELECT count(DISTINCT r.id)
   FROM wf.runs r JOIN wf.inbox i ON (i.tenant,i.ns,i.id)=(r.tenant,r.ns,r.business_key)
     AND i.disposition->'Value'->>'id'=r.id
   JOIN wf.tasks k ON (k.tenant,k.ns,k.run_id)=(r.tenant,r.ns,r.id)
   JOIN wf.attempts a ON (a.tenant,a.ns,a.task_id)=(k.tenant,k.ns,k.id)
   JOIN wf.outputs o ON (o.tenant,o.ns,o.task_id,o.epoch)=(a.tenant,a.ns,a.task_id,a.epoch)
   WHERE r.tenant=$1 AND r.ns='lab' AND r.state='COMPLETED'`, p.scope.Tenant).Scan(&matched))
		if matched != n {
			t.Fatal("receipt or result mismatch", matched, n)
		}
		for _, q := range []string{"runs WHERE state='COMPLETED'", "runs WHERE true", "attempts WHERE true", "outputs WHERE true", "inbox WHERE id LIKE 'period-%' AND disposition->'Value' ? 'id'"} {
			if got := p.count044(q + " AND tenant=$1 AND ns='lab'"); got != n {
				t.Fatal(p.scope.Tenant, q, got, n)
			}
		}
	}
	ratio := float64(mixed.percentile(99)) / float64(baseline.percentile(99))
	t.Logf("acme baseline_p99=%s mixed_p99=%s ratio=%.4f sustained=%t", baseline.percentile(99), mixed.percentile(99), ratio, full)
	if full && (math.IsNaN(ratio) || ratio > 1.2) {
		t.Fatal("light tenant p99 regression above 20 percent")
	}
}

// Keep both queues backlogged and the broker empty initially. With the
// gate disabled or FIFO ordering, the first 24 grants cannot satisfy both
// the 1:3 split and the rate bound. Count actual durable messages as well.
func TestWeighted045(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" || os.Getenv("TESSORA_LOAD") != "" {
		t.Skip("requires ordinary integration")
	}
	ctx := t.Context()
	gate, e := NewFairGate(16, map[string]Share{"small": {1, 16}, "large": {3, 16}})
	check(t, e)
	var lanes []*TenantScheduler
	for _, name := range []string{"small", "large"} {
		b := testBroker(t, name, localNATS(t))
		_, e = b.Setup(ctx)
		check(t, e)
		l := lab{t: t, db: b.DB, scope: b.Service}
		rel, e := l.publishChild(undoChild)
		check(t, e)
		for i := range 24 {
			_, e = b.DB.Start(ctx, b.Service, rand.Text(), rel.ID, fmt.Sprint(i), obj{"text": "sample"})
			check(t, e)
		}
		s, e := NewFairLane(b, gate, 32)
		check(t, e)
		lanes = append(lanes, s)
	}
	sent := make(chan string, 48)
	start := time.Now()
	t.Run("contend", func(t *testing.T) {
		for _, s := range lanes {
			t.Run(s.lanes[0].broker.Service.Tenant, func(t *testing.T) {
				t.Parallel()
				for i := 0; i < 24; i++ {
					turn := s.Round(t.Context())[0]
					check(t, turn.Err)
					if turn.Delivery.ID == "" {
						t.Fatal("no dispatch while saturated")
					}
					sent <- turn.Tenant
				}
			})
		}
	})
	if t.Failed() {
		return
	}
	elapsed := time.Since(start)
	if elapsed < 47*grantInterval(16) {
		t.Fatal("exceeded gate", elapsed)
	}
	var small int
	for range 24 {
		if <-sent == "small" {
			small++
		}
	}
	t.Logf("first 24 grants small=%d large=%d, 48 total in %s", small, 24-small, elapsed)
	if small < 5 || small > 7 {
		t.Fatal("unfair grants", small)
	}
	for _, s := range lanes {
		b := s.lanes[0].broker
		c, e := b.JS.Consumer(ctx, "WORK", "work-"+b.Service.Tenant+"-echo")
		check(t, e)
		info, e := c.Info(ctx)
		check(t, e)
		if info.NumPending != 24 || testSQL(t, b, "SELECT count(*) FROM wf.outbox WHERE published_at IS NOT NULL") != 24 {
			t.Fatal("broker or outbox mismatch")
		}
	}
}
