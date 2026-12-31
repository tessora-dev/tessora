package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"example.com/tessora/internal/store"
	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/trigger"
	"fmt"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// The kill point is after a real committed HTTP claim, before computation.
// holdClaim runs when the Controller has granted a claim. With active it
// reports the claim and lets the worker go on. Without, it records the claim
// and holds it until the worker stops, and the claim is never used.
type holdClaim struct {
	path   string
	active func()
}

func (x holdClaim) claimed(ctx context.Context) bool {
	if x.active != nil {
		x.active()
		return true
	}
	if os.WriteFile(x.path, []byte("claimed"), 0600) != nil {
		os.Exit(75)
	}
	<-ctx.Done()
	return false
}

func TestDistributedProcess(t *testing.T) {
	role := os.Getenv("T21_ROLE")
	if role == "" {
		t.Skip("process helper")
	}
	tenant, url, token, file := os.Getenv("T21_TENANT"), os.Getenv("T21_NATS"), os.Getenv("T21_TOKEN"), os.Getenv("T21_FILE")
	ctx := t.Context()
	announce := func(value string) { check(t, os.WriteFile(file, []byte(value), 0600)) }
	var active sync.Once
	worked := func() {
		active.Do(func() {
			if os.WriteFile(file+".worked", []byte("1"), 0600) != nil {
				os.Exit(75)
			}
		})
	}
	switch role {
	case "server":
		b := testBroker(t, tenant, url)
		mux := http.NewServeMux()
		mux.Handle("/", Handler(b.DB, map[string]store.Principal{token: b.Workers["echo"]}))
		serveRuntime(t, b)
		check(t, b.MountTriggers(ctx, mux, []store.Trigger{{ID: "load", Version: 1, Release: os.Getenv("T21_RELEASE"), Kind: "webhook", Limit: 64, Quota: 64}}, eventKey))
		server := httptest.NewServer(mux)
		defer server.Close()
		announce(server.URL)
		<-ctx.Done()
	case "schedule":
		b := testBroker(t, tenant, url)
		c, e := b.JS.Consumer(ctx, "RESULTS", "kernel-"+tenant)
		check(t, e)
		go b.RunResults(ctx, c, func(m jetstream.Msg, e error) {
			if e == nil {
				worked()
			}
		})
		d, e := NewDispatcher([]Partition{{Broker: b, Class: "interactive", Weight: 1, Cost: 1}}, 32)
		check(t, e)
		go d.Run(ctx, func(error) {})
		announce("up")
		for ctx.Err() == nil {
			_, e = b.DB.Drain(ctx, b.Service, 4)
			check(t, e)
			time.Sleep(200 * time.Millisecond)
		}
	case "worker", "hold":
		if os.Getenv("TESSORA_TEST_DATABASE") != "" || os.Getenv("TESSORA_TEST_ADMIN") != "" {
			t.Fatal("worker must not inherit database access")
		}
		nc, e := nats.Connect(url)
		check(t, e)
		defer nc.Close()
		js, e := jetstream.New(nc)
		check(t, e)
		w := sdk.Worker{JS: js, Tenant: tenant, Namespace: "lab", Pool: "echo", API: os.Getenv("T21_API"), Session: token, Duplicate: true, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}
		if role == "hold" {
			w.Claimed = holdClaim{path: file}.claimed
		} else {
			w.Claimed = holdClaim{active: worked}.claimed
			announce("up")
		}
		check(t, w.Run(ctx))
	default:
		t.Fatal("unknown process")
	}
}

func TestDistributedLoad(t *testing.T) {
	if os.Getenv("TESSORA_DISTRIBUTED") != "1" {
		t.Skip("dedicated multi-process drill")
	}
	ctx := t.Context()
	url := localNATS(t)
	type lane struct {
		b              Broker
		release, token string
		api            [2]string
		count          int
	}
	var verify []func()
	start := func(l *lane, role string, index int) (*exec.Cmd, string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDistributedProcess$", "-test.timeout=5m")
		path := t.TempDir() + "/ready"
		cmd.Env = []string{"GOMAXPROCS=2", "T21_ROLE=" + role, "T21_TENANT=" + l.b.Service.Tenant, "T21_NATS=" + url, "T21_TOKEN=" + l.token, "T21_FILE=" + path, "T21_API=" + l.api[index], "T21_RELEASE=" + l.release, "TMPDIR=" + os.TempDir()}
		if role == "schedule" || role == "server" {
			cmd.Env = append(cmd.Env, "TESSORA_TEST_DATABASE="+os.Getenv("TESSORA_TEST_DATABASE"))
		}
		var log bytes.Buffer
		cmd.Stdout = &log
		cmd.Stderr = &log
		check(t, cmd.Start())
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		for until := time.Now().Add(20 * time.Second); time.Now().Before(until); {
			if v, e := os.ReadFile(path); e == nil && len(v) > 0 {
				if role != "hold" {
					verify = append(verify, func() {
						if role != "server" {
							if _, e := os.Stat(path + ".worked"); e != nil {
								t.Fatal("no activity", role)
							}
						}
						check(t, cmd.Process.Kill())
						if cmd.Wait() == nil || cmd.ProcessState.ExitCode() != -1 {
							t.Fatal("early exit", role, log.String())
						}
					})
				}
				return cmd, string(v)
			}
			time.Sleep(15 * time.Millisecond)
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatal(role, "failed to start", log.String())
		return nil, ""
	}
	var lanes []*lane
	for range 2 {
		b := testBroker(t, strings.ToLower(rand.Text()), url)
		_, e := b.Setup(ctx)
		check(t, e)
		lab := lab{t: t, scope: b.Service, db: b.DB}
		rel, e := lab.publishChild(undoChild)
		check(t, e)
		l := &lane{b: b, release: rel.ID, token: rand.Text()}
		lanes = append(lanes, l)
		for i := range 2 {
			_, l.api[i] = start(l, "server", i)
			start(l, "schedule", i)
		}
	}
	hot, cold := lanes[0], lanes[1]
	key, _ := eventKey("")
	submit := func(l *lane, id int, want int) string {
		t.Helper()
		addr := trigger.Address{Tenant: l.b.Service.Tenant, Namespace: "lab", ID: "load", Kind: "webhook"}.Versioned(1)
		r, e := addr.Request(ctx, l.api[id%2], trigger.Event{ID: fmt.Sprint(id), Input: obj{"text": "load"}}, key, time.Now())
		check(t, e)
		resp, e := http.DefaultClient.Do(r)
		check(t, e)
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("id %d got %d want %d", id, resp.StatusCode, want)
		}
		var run store.Run
		if want == 200 {
			check(t, json.NewDecoder(resp.Body).Decode(&run))
			if run.ID == "" {
				t.Fatal("empty receipt")
			}
		}
		return run.ID
	}
	done := func(l *lane) int { return testSQL(t, l.b, "SELECT count(*) FROM wf.runs WHERE state='COMPLETED'") }
	wait := func(d time.Duration, ok func() bool) {
		t.Helper()
		for until := time.Now().Add(d); time.Now().Before(until); {
			if ok() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("progress deadline", done(hot), done(cold), hot.count, cold.count)
	}
	for hot.count < 64 {
		hot.count++
		submit(hot, hot.count, 200)
	}
	submit(hot, 65, 429)
	start(cold, "worker", 0)
	cold.count++
	submit(cold, 1, 200)
	wait(12*time.Second, func() bool { return done(cold) == 1 && done(hot) == 0 })
	crash, _ := start(hot, "hold", 0)
	check(t, crash.Process.Kill())
	if crash.Wait() == nil {
		t.Fatal("worker survived")
	}
	if testSQL(t, hot.b, "SELECT count(*) FROM wf.attempts WHERE disposition IS NULL") != 1 {
		t.Fatal("no interrupted claim")
	}
	start(hot, "worker", 1)
	start(hot, "worker", 0)
	start(cold, "worker", 1)
	wait(30*time.Second, func() bool { return done(hot) >= 63 })
	startCount := done(hot) + done(cold)
	begin := time.Now()
	over := 0
	duplicates := 0
	for time.Since(begin) < time.Minute {
		for _, l := range lanes {
			if l.count%8 == 0 && l.count-done(l) >= 50 {
				over++
				continue
			}
			l.count++
			if l.count%20 == 0 {
				// Submit identical signed events concurrently through both actual servers.
				ids := make(chan string, 1)
				n := l.count
				addr := trigger.Address{Tenant: l.b.Service.Tenant, Namespace: "lab", ID: "load", Kind: "webhook"}.Versioned(1)
				req, e := addr.Request(ctx, l.api[1-n%2], trigger.Event{ID: fmt.Sprint(n), Input: obj{"text": "load"}}, key, time.Now())
				check(t, e)
				go func() {
					defer close(ids)
					resp, e := http.DefaultClient.Do(req)
					if e != nil {
						return
					}
					defer resp.Body.Close()
					var got store.Run
					if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&got) == nil {
						ids <- got.ID
					}
				}()
				if submit(l, n, 200) != <-ids {
					t.Fatal("duplicate execution")
				}
				duplicates++
			} else {
				submit(l, l.count, 200)
			}
		}
		time.Sleep(12 * time.Millisecond)
	}
	elapsed := time.Since(begin)
	completed := done(hot) + done(cold) - startCount
	t.Log("window end", hot.count, cold.count, completed, elapsed)
	wait(100*time.Second, func() bool {
		for _, l := range lanes {
			if done(l) != l.count {
				return false
			}
			for _, pair := range [][2]string{{"WORK", "work-" + l.b.Service.Tenant + "-echo"}, {"RESULTS", "kernel-" + l.b.Service.Tenant}} {
				c, e := l.b.JS.Consumer(ctx, pair[0], pair[1])
				check(t, e)
				i, e := c.Info(ctx)
				check(t, e)
				if i.NumPending != 0 || i.NumAckPending != 0 {
					return false
				}
			}
		}
		return true
	})
	for _, l := range lanes {
		if l.count < 100 {
			t.Fatal("insufficient progress", hot.count, cold.count, elapsed)
		}
		for _, table := range []string{"runs", "tasks", "outputs", "trigger_firing", "history WHERE event_type='RUN_COMPLETED'"} {
			if n := testSQL(t, l.b, "SELECT count(*) FROM wf."+table); n != l.count {
				t.Fatal(table, n, l.count)
			}
		}
	}
	if testSQL(t, hot.b, "SELECT count(*) FROM wf.attempts WHERE disposition='EXPIRED'") != 1 || testSQL(t, hot.b, "SELECT count(*) FROM wf.outputs WHERE epoch=2") != 1 {
		t.Fatal("lease was not replaced")
	}
	for _, verifyProcess := range verify {
		verifyProcess()
	}
	if len(verify) != 12 {
		t.Fatal("missing process")
	}
	t.Logf("window=%v completions=%d rate=%.2f/s hot=%d cold=%d duplicates=%d client_backpressure=%d drain=%v", elapsed, completed, float64(completed)/elapsed.Seconds(), hot.count, cold.count, duplicates, over, time.Since(begin)-elapsed)
}
