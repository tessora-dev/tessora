package transport

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/compiler"
	sdk "example.com/tessora/sdk/go"
)

func buildDigest(t *testing.T) string {
	path, err := os.Executable()
	check(t, err)
	exe, err := os.Open(path)
	check(t, err)
	defer exe.Close()
	h := sha256.New()
	_, err = io.Copy(h, exe)
	check(t, err)
	return fmt.Sprintf("%x", h.Sum(nil))
}

// smokeFloor is the rate in tasks per second under which the 20 s run of
// TestT35 fails.
const smokeFloor = 40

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
	binary := buildDigest(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	url := localNATS(t)
	scope := strings.ToLower(rand.Text())
	if os.Getenv("TESSORA_T35_BOUND") == "1" {
		scope = "t35"
	}
	b := testBroker(t, scope, url)
	replica := testBroker(t, b.Service.Tenant, url)
	replica.Service.Actor = "dispatcher-2"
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
	serveRuntime(t, b)
	var version string
	check(t, admin.QueryRow(ctx, "SHOW server_version").Scan(&version))
	var settings string
	check(t, admin.QueryRow(ctx, `SELECT concat_ws('/',current_setting('fsync'),current_setting('synchronous_commit'),current_setting('max_wal_size'),current_setting('wal_compression'))`).Scan(&settings))
	t.Logf("fsync/synchronous_commit/max_wal_size/wal_compression=%s", settings)
	if !strings.HasPrefix(settings, "on/on/") {
		t.Fatal("durability disabled")
	}
	t.Logf("tenant=%s postgres=%s release=%s seed=echo-v1 duration=%s", b.Service.Tenant, version, rel.Digest, duration)
	for range 100 {
		check(t, start())
	}
	fail := make(chan error, 16)
	for range 2 {
		w := sdk.Worker{JS: b.JS, Tenant: b.Service.Tenant, Namespace: "lab", Pool: "echo", Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
		go func() {
			if e := w.Run(ctx); e != nil && ctx.Err() == nil {
				fail <- e
			}
		}()
	}
	done := make(chan string, 100)
	// Two receivers, as in the two staging schedulers. Each settles one result at
	// a time, so a single receiver would cap the rate at its commit latency.
	peer, err := replica.Setup(ctx)
	check(t, err)
	for _, r := range []struct {
		broker   Broker
		consumer jetstream.Consumer
	}{{b, c}, {replica, peer}} {
		sub, err := r.consumer.Consume(func(m jetstream.Msg) {
			var f result
			if e := json.Unmarshal(m.Data(), &f); e != nil {
				fail <- e
				return
			}
			if e := r.broker.Receive(ctx, m); e != nil {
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
	}
	seen := map[string]bool{}
	// Match the two staging publishers with separate database pools,
	// NATS connections and ring state. Stagger the offered work evenly.
	// Each replica can catch up at most six turns after a scheduling stall.
	var publishers sync.WaitGroup
	defer func() { cancel(); publishers.Wait() }()
	const interval = 25 * time.Millisecond
	var refused atomic.Int64
	began := time.Now()
	for i, broker := range []Broker{b, replica} {
		dispatcher, err := NewDispatcher([]Partition{{Broker: broker, Class: "interactive", Weight: 1, Cost: 1}}, 32)
		check(t, err)
		publishers.Add(1)
		go func() {
			defer publishers.Done()
			next := began.Add(time.Duration(i) * interval / 2)
			for ctx.Err() == nil {
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Until(next)):
					_, e := dispatcher.Dispatch(ctx)
					// Both replicas can see 31 queued tasks and publish. The
					// stream then refuses one, which stays in the outbox. Wait
					// as Dispatcher.Run does and let it be offered again.
					var api *jetstream.APIError
					if errors.As(e, &api) && api.ErrorCode == 10077 {
						refused.Add(1)
						next = time.Now().Add(time.Second)
						continue
					}
					if e != nil {
						select {
						case fail <- e:
						case <-ctx.Done():
						}
						return
					}
					next = next.Add(interval)
					if time.Since(next) > 6*interval {
						next = time.Now().Add(-6 * interval)
					}
				}
			}
		}()
	}
	// Clients start replacements in parallel. One serial client would cap the
	// rate at its own Start latency, about 60/s on two cores, and the test
	// would measure that client instead of dispatch.
	replace := make(chan struct{}, 100)
	defer close(replace)
	for range 8 {
		go func() {
			for range replace {
				if e := start(); e != nil {
					select {
					case fail <- e:
					case <-ctx.Done():
					}
					return
				}
			}
		}()
	}
	var cold time.Duration
	next := began.Add(time.Minute)
	previous, duplicates := 0, 0
	var windows []int
	var backlog []int
	// Each completion starts one replacement. The rate is the offered
	// dispatch cadence. Only committed TASK_SUCCEEDED events count below.
	for time.Since(began) < duration {
		select {
		case e := <-fail:
			t.Fatal(e)
		case id := <-done:
			if seen[id] {
				duplicates++
				continue
			}
			if len(seen) == 0 {
				cold = time.Since(began)
			}
			seen[id] = true
			replace <- struct{}{}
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
	drain := time.NewTimer(30 * time.Second)
	defer drain.Stop()
	for len(seen) < completed+100 {
		select {
		case <-drain.C:
			t.Fatal("drain timeout", len(seen), completed)
		case e := <-fail:
			t.Fatal(e)
		case id := <-done:
			if seen[id] {
				duplicates++
			}
			seen[id] = true
		}
	}
	var accepted, distinct, failed, attempts, pending int
	var quantiles []float64
	tenant := b.Service.Tenant
	check(t, admin.QueryRow(ctx, `SELECT count(*),count(DISTINCT payload->>'taskId') FROM wf.history WHERE tenant=$1 AND ns='lab' AND event_type='TASK_SUCCEEDED'`, tenant).Scan(&accepted, &distinct))
	check(t, admin.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state<>'COMPLETED') FROM wf.runs WHERE tenant=$1 AND ns='lab'`, tenant).Scan(&failed))
	check(t, admin.QueryRow(ctx, "SELECT count(*) FROM wf.attempts WHERE tenant=$1 AND ns='lab'", tenant).Scan(&attempts))
	check(t, admin.QueryRow(ctx, `SELECT count(*) FILTER(WHERE published_at IS NULL),percentile_cont(ARRAY[0.50,0.95,0.99]) WITHIN GROUP (ORDER BY extract(epoch FROM published_at-due_at)*1000) FROM wf.outbox WHERE tenant=$1 AND ns='lab'`, tenant).Scan(&pending, &quantiles))
	var event string
	check(t, admin.QueryRow(ctx, "SELECT id FROM wf.history WHERE tenant=$1 AND ns='lab' AND event_type='TASK_SUCCEEDED' LIMIT 1", tenant).Scan(&event))
	rate := float64(completed) / elapsed.Seconds()
	report, _ := json.Marshal(obj{
		"dispatchers":                2,
		"binarySHA256":               binary,
		"firstCompletionMs":          cold.Milliseconds(),
		"sampleEvent":                event,
		"durationSeconds":            elapsed.Seconds(),
		"concurrency":                100,
		"completedInWindow":          completed,
		"tasksPerSecond":             rate,
		"minuteCompletions":          windows,
		"minuteBacklog":              backlog,
		"readyToDispatchMsP50P95P99": quantiles,
		"acceptedIncludingDrain":     accepted,
		"duplicateAccepted":          accepted - distinct,
		"duplicateDeliveries":        duplicates,
		"refusedPublications":        refused.Load(),
		"attempts":                   attempts,
		"failed":                     failed,
		"pendingAfterDrain":          pending,
		"releaseDigest":              rel.Digest,
	})
	t.Logf("T35 %s", report)
	if accepted != len(seen) || accepted != distinct || failed != 0 || pending != 0 || completed == 0 || len(quantiles) != 3 {
		t.Fatal("lost, repeated, failed or unpublished work")
	}
	// The smoke run holds a floor of its own, half of the 80 tasks/s that
	// the two dispatchers offer. Runs on hosted runners and in containers
	// gave 43 to 80, and the runs for two pull requests of phase 2 gave 26: see
	// design/r03-operations.md. The full run, on one known machine at the
	// end of a phase, holds the objective.
	if duration != 30*time.Minute {
		if rate < smokeFloor {
			t.Fatalf("smoke under %d tasks/s: %.1f", smokeFloor, rate)
		}
		return
	}
	if len(windows) != 30 {
		t.Fatal("missing minute samples")
	}
	for i, n := range windows {
		if n < 3000 {
			t.Fatalf("minute %d under 50 tasks/s: %d", i+1, n)
		}
	}
	if rate < 50 || quantiles[1] >= 2000 {
		t.Fatal("load objective missed")
	}
}
