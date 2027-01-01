package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
)

// results runs the kernel's result consumer, as the scheduler does.
func (l *runtimeLab) results() {
	l.t.Helper()
	c, err := l.b.JS.Consumer(l.ctx, "RESULTS", "kernel-"+l.b.Service.Tenant)
	check(l.t, err)
	go l.b.RunResults(l.ctx, c, func(jetstream.Msg, error) {})
}

func (l *runtimeLab) until(what string, ok func() bool) {
	l.t.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	l.t.Fatal("timed out waiting for ", what)
}

func (l *runtimeLab) count(query string, args ...any) func() bool {
	return func() bool { return testSQL(l.t, l.b, "SELECT count(*) FROM wf."+query, args...) == 1 }
}

type testRuntime struct {
	*runtime.Runtime
	stop context.CancelFunc
	done chan error
}

// runtime starts a Runtime with short periods on its own connection.
func (l *runtimeLab) runtime(pool, instance, url string, change func(*runtime.Options)) testRuntime {
	l.t.Helper()
	nc, err := nats.Connect(url, nats.MaxReconnects(-1), nats.ReconnectWait(100*time.Millisecond), nats.ReconnectBufSize(-1),
		nats.PingInterval(time.Second), nats.MaxPingsOutstanding(2), nats.RetryOnFailedConnect(true))
	check(l.t, err)
	l.t.Cleanup(nc.Close)
	js, err := jetstream.New(nc)
	check(l.t, err)
	o := runtime.Options{NC: nc, JS: js, Tenant: l.b.Service.Tenant, Namespace: "lab", Pool: pool, Instance: instance, Mode: "sidecar", Version: "1.0.0",
		Slots: 2, Tick: 50 * time.Millisecond, Renew: 300 * time.Millisecond, Observe: 200 * time.Millisecond, Deliver: 5 * time.Second}
	if change != nil {
		change(&o)
	}
	rt, err := runtime.New(o)
	check(l.t, err)
	ctx, stop := context.WithCancel(l.ctx)
	l.t.Cleanup(stop)
	out := testRuntime{rt, stop, make(chan error, 1)}
	go func() { out.done <- rt.Run(ctx) }()
	return out
}

func (l *runtimeLab) active(rts ...testRuntime) {
	l.t.Helper()
	for _, rt := range rts {
		l.until("an active Runtime", func() bool { return rt.State() == "active" })
	}
}

func (l *runtimeLab) take(rt testRuntime) *runtime.Task {
	l.t.Helper()
	task, state := rt.Next(l.ctx, 10*time.Second)
	if task == nil {
		l.t.Fatal("no task, state ", state)
	}
	return task
}

// A Runtime whose Controller stopped answering stays registered and
// connected, and is not ready as an embedded worker until one answers.
func TestRuntimeSilentControllerNotServing(t *testing.T) {
	l := newRuntimeLab(t)
	nc, err := nats.Connect(l.url)
	check(t, err)
	t.Cleanup(nc.Close)
	s := RuntimeService{NC: nc, DB: l.b.DB, Service: l.b.Service, Workers: l.b.Workers}
	sub, err := s.Start(l.ctx)
	check(t, err)
	l.results()
	echo := l.runtime("echo", "pod-a", l.url, nil)
	l.active(echo)
	if !echo.Ready() || !echo.Serving() {
		t.Fatal("an active Runtime is not ready: ", echo.Health())
	}
	check(t, sub.Unsubscribe())
	check(t, nc.Flush())
	l.start()
	if task, state := echo.Next(l.ctx, 20*time.Second); task != nil || state != "unreachable" {
		t.Fatal("claim without a Controller: ", task, state)
	}
	if !echo.Ready() || echo.Serving() {
		t.Fatal("ready without a Controller that answers: ", echo.Health())
	}
	_, err = s.Start(l.ctx)
	check(t, err)
	l.until("a Controller that answers", echo.Serving)
	task := l.take(echo)
	if _, err = echo.Complete(l.ctx, task.ID, map[string]any{"text": "hello"}); err != nil {
		t.Fatal(err)
	}
	l.until("the stored result", l.count("outputs WHERE task_id=$1", task.Context.TaskID))
}

// A worker completes work through the Runtime with two calls, and the
// Runtime keeps lease, epoch and attempt to itself.
func TestRuntimeCompletesWork(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	s := l.service()
	l.results()
	length, echo := l.runtime("length", "pod-a", l.url, nil), l.runtime("echo", "pod-a", l.url, nil)
	l.active(length, echo)
	if h := length.Health(); h != (runtime.Health{Live: true, Broker: "connected", Registered: true, State: "active"}) || !length.Ready() {
		t.Fatal(h)
	}
	if task, state := length.Next(l.ctx, 0); task != nil || state != "active" {
		t.Fatal("task without a run: ", task, state)
	}

	run := l.start()
	began := time.Now()
	task := l.take(length)
	if task.Context != (runtime.TaskContext{ExecutionID: run.ID, TaskID: task.Context.TaskID, Attempt: 1, Capability: "text.length@1.0.0", Traceparent: task.Context.Traceparent}) ||
		task.Input["text"] != "hello" || task.ID == "" || task.ID == task.Context.TaskID ||
		task.Deadline.Before(began.Add(44*time.Second)) || task.Deadline.After(time.Now().Add(46*time.Second)) {
		t.Fatal(task)
	}
	raw, err := json.Marshal(task)
	check(t, err)
	for _, secret := range []string{"attemptId", "epoch", "dispatch", "grant", "expiresAt"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("the task shows the worker its ", secret)
		}
	}
	m := length.Metadata()
	if m.Session == nil || len(m.Tasks) != 1 || m.Tasks[0].ID != task.ID || m.Tasks[0].TaskID != task.Context.TaskID || m.Tasks[0].Attempt != 1 || m.Tasks[0].HeartbeatAt != nil ||
		m.Pool != "length" || m.Instance != "pod-a" || m.Mode != "sidecar" || m.Desired != (runtime.Desired{State: "ACTIVE", Slots: 2}) {
		t.Fatal(m)
	}
	// The Controller reads what the Runtime holds without the worker's help.
	l.until("a report", l.count("runtime_session WHERE id=$1 AND sequence>0 AND report->>'state'='READY' AND jsonb_array_length(report->'tasks')=1 AND report->'tasks'->0->>'task'=$2", *m.Session, task.Context.TaskID))
	if cancelled, reason := length.Heartbeat(task.ID); cancelled || reason != "" {
		t.Fatal("heartbeat: ", reason)
	}
	if length.Metadata().Tasks[0].HeartbeatAt == nil {
		t.Fatal("heartbeat not recorded")
	}

	delivered, err := length.Complete(l.ctx, task.ID, map[string]any{"length": 5})
	if err != nil || !delivered {
		t.Fatal("complete: ", delivered, err)
	}
	// A repeated call returns the first answer. Another body is refused.
	if delivered, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || !delivered {
		t.Fatal("repeated complete: ", delivered, err)
	}
	if _, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 6}); !errors.Is(err, runtime.ErrKeyReused) {
		t.Fatal("complete with another output: ", err)
	}
	if _, err = length.Fail(l.ctx, task.ID, false); !errors.Is(err, runtime.ErrKeyReused) {
		t.Fatal("fail after complete: ", err)
	}
	if _, err = length.Complete(l.ctx, "unknown", map[string]any{}); !errors.Is(err, runtime.ErrTaskLost) {
		t.Fatal("unknown task: ", err)
	}
	if cancelled, reason := length.Heartbeat("unknown"); !cancelled || reason != "lease_lost" {
		t.Fatal("heartbeat for an unknown task")
	}
	other := l.take(echo)
	if delivered, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	l.until("the run to complete", l.count("runs WHERE id=$1 AND state='COMPLETED'", run.ID))
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_hold") != 2 || testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE epoch=1") != 2 || len(length.Metadata().Tasks) != 0 {
		t.Fatal("holds or outputs")
	}

	// A result that is too large to send is refused, and the task stays.
	run = l.start()
	task, other = l.take(length), l.take(echo)
	if _, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": strings.Repeat("x", 70000)}); !errors.Is(err, runtime.ErrLimit) {
		t.Fatal("oversized result: ", err)
	}
	if delivered, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	// A failure is a result too. On the wf/v1 line it opens an incident.
	if delivered, err = length.Fail(l.ctx, task.ID, false); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	l.until("the failure", l.count("attempts WHERE task_id=$1 AND disposition='failure'", task.Context.TaskID))

	// Pause reaches a Runtime through the hint, and the worker is not asked.
	d := l.set(store.RuntimeChange{Pool: "length", State: "PAUSED", Reason: "test"})
	check(t, s.Hint("length", d.Generation))
	l.until("the pause", func() bool { return length.State() == "paused" })
	run = l.start()
	began = time.Now()
	if task, state := length.Next(l.ctx, 10*time.Second); task != nil || state != "paused" || time.Since(began) > 2*time.Second {
		t.Fatal("paused Runtime handed out work or waited: ", task, state)
	}
	if h := length.Health(); h.State != "paused" || !h.Registered {
		t.Fatal(h)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE run_id=$1 AND pool='length' AND state='QUEUED'", run.ID) != 1 {
		t.Fatal("paused pool claimed")
	}
	d = l.set(store.RuntimeChange{Pool: "length", State: "ACTIVE", Reason: "test"})
	check(t, s.Hint("length", d.Generation))
	l.active(length)
	task = l.take(length)
	if task.Context.ExecutionID != run.ID {
		t.Fatal(task)
	}

	// Renewal keeps the lease while the worker works.
	expiry := func() int {
		return testSQL(t, b, "SELECT (extract(epoch FROM expires_at)*1000)::bigint FROM wf.attempts WHERE task_id=$1 AND epoch=1", task.Context.TaskID)
	}
	first := expiry()
	l.until("a renewal", func() bool { return expiry() > first+250 })
	// A lease that the Controller ended is lost here too, and the worker
	// learns it at its next heartbeat.
	l.expire(task.Context.TaskID)
	l.until("the lost lease", func() bool {
		cancelled, reason := length.Heartbeat(task.ID)
		return cancelled && reason == "lease_lost"
	})
	if _, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 5}); !errors.Is(err, runtime.ErrTaskLost) {
		t.Fatal("complete after a lost lease: ", err)
	}

	// Slots: with one slot the Runtime takes no second task.
	one := l.runtime("echo", "pod-b", l.url, func(o *runtime.Options) { o.Slots = 1 })
	l.active(one)
	echo.stop()
	l.start()
	held := l.take(one)
	if task, state := one.Next(l.ctx, 300*time.Millisecond); task != nil || state != "active" {
		t.Fatal("task beyond the slots: ", task, state)
	}
	if delivered, err = one.Complete(l.ctx, held.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	held = l.take(one)
	if delivered, err = one.Complete(l.ctx, held.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}

	// A disabled pool keeps its session and comes back without registering.
	session := *one.Metadata().Session
	d = l.set(store.RuntimeChange{Pool: "echo", State: "DISABLED", Reason: "test"})
	check(t, s.Hint("echo", d.Generation))
	l.until("the disabling", func() bool { return one.State() == "disabled" })
	d = l.set(store.RuntimeChange{Pool: "echo", State: "ACTIVE", Reason: "test"})
	check(t, s.Hint("echo", d.Generation))
	l.active(one)
	if *one.Metadata().Session != session {
		t.Fatal("registered again after being disabled")
	}
	// A session that the Controller closed is replaced by a new one.
	testSQL(t, b, "UPDATE wf.runtime_session SET closed_at=clock_timestamp(),closed_reason='test' WHERE id=$1 RETURNING 1", session)
	l.until("a new session", func() bool {
		m := one.Metadata()
		return m.Session != nil && *m.Session != session && one.State() == "active"
	})

	// Drain: no new work, the Controller is told, and Run ends.
	cutoff := one.Drain()
	if task, state := one.Next(l.ctx, time.Second); task != nil || state != "draining" || time.Until(cutoff) > 31*time.Second {
		t.Fatal("draining Runtime handed out work: ", task, state)
	}
	select {
	case err = <-one.done:
		check(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("drain did not end")
	}
}

// link is a TCP path to the broker that a test can cut, as a failed
// connection between two sites does.
type link struct {
	listener net.Listener
	target   string
	mu       sync.Mutex
	down     bool
	conns    map[net.Conn]bool
}

func newLink(t *testing.T, url string) *link {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	k := &link{listener: listener, target: strings.TrimPrefix(url, "nats://"), conns: map[net.Conn]bool{}}
	t.Cleanup(func() { listener.Close(); k.cut() })
	go func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", k.target)
			k.mu.Lock()
			if k.down || err != nil {
				k.mu.Unlock()
				in.Close()
				if out != nil {
					out.Close()
				}
				continue
			}
			k.conns[in], k.conns[out] = true, true
			k.mu.Unlock()
			go func() { io.Copy(out, in); out.Close(); in.Close() }()
			go func() { io.Copy(in, out); out.Close(); in.Close() }()
		}
	}()
	return k
}

func (k *link) url() string { return "nats://" + k.listener.Addr().String() }

func (k *link) cut() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.down = true
	for c := range k.conns {
		c.Close()
	}
	k.conns = map[net.Conn]bool{}
}

func (k *link) restore() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.down = false
}

// A worker whose site loses the Controller in the middle of a task: the
// work goes on locally, and what happens to the result depends only on
// whether the lease is still valid when the connection returns.
func TestRuntimeSurvivesDisconnect(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	l.service()
	l.results()
	far := newLink(t, l.url)
	quick := func(o *runtime.Options) { o.Deliver = 300 * time.Millisecond }
	length, echo := l.runtime("length", "site-b", far.url(), quick), l.runtime("echo", "site-a", l.url, nil)
	l.active(length, echo)

	// Within the lease. The result waits in the spool and arrives once.
	run := l.start()
	task := l.take(length)
	far.cut()
	l.until("the disconnect", func() bool { return length.State() == "disconnected" })
	if h := length.Health(); !h.Live || h.Broker != "disconnected" || h.State != "active" || length.Ready() {
		t.Fatal(h)
	}
	if next, state := length.Next(l.ctx, 5*time.Second); next != nil || state != "disconnected" {
		t.Fatal("disconnected Runtime handed out work: ", next, state)
	}
	// The worker finishes while the site is cut off, and may go on.
	if cancelled, _ := length.Heartbeat(task.ID); cancelled {
		t.Fatal("cancelled while the lease was valid")
	}
	delivered, err := length.Complete(l.ctx, task.ID, map[string]any{"length": 5})
	if err != nil || delivered {
		t.Fatal("complete while disconnected: ", delivered, err)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE task_id=$1", task.Context.TaskID) != 0 {
		t.Fatal("result arrived through a cut connection")
	}
	far.restore()
	l.until("the stored result", l.count("outputs WHERE task_id=$1 AND epoch=1 AND payload->>'length'='5'", task.Context.TaskID))
	if delivered, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || !delivered {
		t.Fatal("repeated complete after delivery: ", delivered, err)
	}
	other := l.take(echo)
	if _, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil {
		t.Fatal(err)
	}
	l.until("the run to complete", l.count("runs WHERE id=$1 AND state='COMPLETED'", run.ID))

	// Beyond the lease. The Controller gave the task to a new attempt, so
	// the late result of the first one is dropped and the work is done again.
	l.active(length)
	run = l.start()
	task = l.take(length)
	far.cut()
	l.until("the disconnect", func() bool { return length.State() == "disconnected" })
	if delivered, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 99}); err != nil || delivered {
		t.Fatal(delivered, err)
	}
	l.expire(task.Context.TaskID)
	check(t, b.DB.Expire(l.ctx, b.Service))
	// The scheduler relays whatever is waiting, not only this dispatch.
	for range 4 {
		check(t, b.Relay(l.ctx, nil))
	}
	far.restore()
	l.active(length)
	again := l.take(length)
	if again.Context.TaskID != task.Context.TaskID || again.Context.Attempt != 2 || again.ID == task.ID {
		t.Fatal("second attempt: ", again)
	}
	if delivered, err = length.Complete(l.ctx, again.ID, map[string]any{"length": 5}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	l.until("the second attempt's result", l.count("outputs WHERE task_id=$1 AND epoch=2 AND payload->>'length'='5'", task.Context.TaskID))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE task_id=$1", task.Context.TaskID) != 1 {
		t.Fatal("the late result of the first attempt was accepted")
	}
}

// freeAddress is a loopback address that nothing listens on yet.
func freeAddress(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	check(t, err)
	addr := l.Addr().String()
	check(t, l.Close())
	return addr
}

// configuredNATS starts a nats-server from a configuration file, for what
// the command line cannot say.
func configuredNATS(t *testing.T, config string) {
	path := filepath.Join(t.TempDir(), "nats.conf")
	check(t, os.WriteFile(path, []byte(config), 0o600))
	cmd := exec.Command("nats-server", "-c", path)
	check(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
}

// A worker in another cluster. Its site runs a NATS server of its own, which
// joins the Controller's cluster as a leaf node, and the link between the
// two clusters is cut in the middle of a task. The worker's own connection
// never drops, so nothing but the silence of the Controller tells the
// Runtime. This is form C of ADR 006.
//
// A leaf connection does not carry the plain JetStream API, so the
// Controller's cluster names its JetStream domain and the worker's Runtime
// asks for the streams by that name. No binary has a setting for the domain
// yet: the test builds the Runtime's JetStream handle itself.
func TestRuntimeInAnotherCluster(t *testing.T) {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and nats-server")
	}
	home, leaf, site := freeAddress(t), freeAddress(t), freeAddress(t)
	configuredNATS(t, "listen: \""+home+"\"\njetstream { store_dir: \""+t.TempDir()+"\", domain: home }\nleafnodes { listen: \""+leaf+"\" }\n")
	between := newLink(t, "nats://"+leaf)
	// The site's server has no JetStream: streams and consumers stay with
	// the Controller's cluster, and the site reaches them through the leaf.
	// It uses no address but the configured one, so a cut stays a cut.
	configuredNATS(t, "listen: \""+site+"\"\nleafnodes { remotes: [ { url: \""+between.url()+"\", ignore_discovered_servers: true } ] }\n")
	l := newRuntimeLabAt(t, "nats://"+home)
	b := l.b
	l.service()
	l.results()
	remote := func(o *runtime.Options) {
		o.Deliver = 300 * time.Millisecond
		js, err := jetstream.NewWithDomain(o.NC, "home")
		check(t, err)
		o.JS = js
	}
	length, echo := l.runtime("length", "site-b", "nats://"+site, remote), l.runtime("echo", "site-a", l.url, nil)
	l.active(length, echo)
	// A second connection in the worker's site tells when the clusters
	// can reach each other.
	probe, err := nats.Connect("nats://"+site, nats.MaxReconnects(-1), nats.ReconnectWait(100*time.Millisecond))
	check(t, err)
	t.Cleanup(probe.Close)
	far, err := jetstream.NewWithDomain(probe, "home")
	check(t, err)
	reaches := func() bool {
		c, done := context.WithTimeout(l.ctx, 500*time.Millisecond)
		defer done()
		_, err := far.Stream(c, "WORK")
		return err == nil
	}
	l.until("the site to reach the streams", reaches)

	// Within the lease. The result waits in the spool and arrives once.
	run := l.start()
	task := l.take(length)
	between.cut()
	l.until("the cut between the clusters", func() bool { return !reaches() })
	if h := length.Health(); !h.Live || h.Broker != "connected" || !h.Registered {
		t.Fatal("the worker's own connection dropped: ", h)
	}
	// The worker finishes while its site is cut off, and may go on.
	if cancelled, _ := length.Heartbeat(task.ID); cancelled {
		t.Fatal("cancelled while the lease was valid")
	}
	delivered, err := length.Complete(l.ctx, task.ID, map[string]any{"length": 5})
	if err != nil || delivered {
		t.Fatal("complete while cut off: ", delivered, err)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE task_id=$1", task.Context.TaskID) != 0 {
		t.Fatal("result arrived through a cut link")
	}
	// The other cluster's worker is not held up by the cut.
	other := l.take(echo)
	if delivered, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
		t.Fatal("the Controller's own cluster: ", delivered, err)
	}
	between.restore()
	l.until("the stored result", l.count("outputs WHERE task_id=$1 AND epoch=1 AND payload->>'length'='5'", task.Context.TaskID))
	if delivered, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || !delivered {
		t.Fatal("repeated complete after delivery: ", delivered, err)
	}
	l.until("the run to complete", l.count("runs WHERE id=$1 AND state='COMPLETED'", run.ID))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE task_id=$1", task.Context.TaskID) != 1 {
		t.Fatal("the result was stored more than once")
	}

	// Beyond the lease. The Controller gave the task to a new attempt, so
	// the late result of the first one is dropped and the work is done again.
	l.until("the site to reach the streams again", reaches)
	l.active(length)
	run = l.start()
	task = l.take(length)
	between.cut()
	l.until("the second cut", func() bool { return !reaches() })
	if delivered, err = length.Complete(l.ctx, task.ID, map[string]any{"length": 99}); err != nil || delivered {
		t.Fatal(delivered, err)
	}
	l.expire(task.Context.TaskID)
	check(t, b.DB.Expire(l.ctx, b.Service))
	// The scheduler relays whatever is waiting, not only this dispatch.
	for range 4 {
		check(t, b.Relay(l.ctx, nil))
	}
	between.restore()
	l.until("the site to reach the streams a third time", reaches)
	l.active(length)
	again := l.take(length)
	if again.Context.TaskID != task.Context.TaskID || again.Context.Attempt != 2 || again.ID == task.ID {
		t.Fatal("second attempt: ", again)
	}
	if delivered, err = length.Complete(l.ctx, again.ID, map[string]any{"length": 5}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	l.until("the second attempt's result", l.count("outputs WHERE task_id=$1 AND epoch=2 AND payload->>'length'='5'", task.Context.TaskID))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE task_id=$1", task.Context.TaskID) != 1 {
		t.Fatal("the late result of the first attempt was accepted")
	}
	other = l.take(echo)
	if _, err = echo.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil {
		t.Fatal(err)
	}
	l.until("the second run to complete", l.count("runs WHERE id=$1 AND state='COMPLETED'", run.ID))
}

// A sidecar that restarts keeps the results it had stored. They are sent by
// the new process and accepted while the attempt's lease is valid.
func TestRuntimeRestartKeepsResults(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	l.service()
	l.results()
	far := newLink(t, l.url)
	dir := t.TempDir()
	disk := func(o *runtime.Options) { o.Spool, o.Deliver = runtime.Dir(dir), 300*time.Millisecond }
	first := l.runtime("length", "pod-a", far.url(), disk)
	l.active(first)
	l.start()
	task := l.take(first)
	far.cut()
	l.until("the disconnect", func() bool { return first.State() == "disconnected" })
	if delivered, err := first.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || delivered {
		t.Fatal(delivered, err)
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal("result not on disk: ", files)
	}
	// The process ends with the result undelivered.
	first.stop()
	<-first.done
	far.restore()
	second := l.runtime("length", "pod-a", far.url(), disk)
	l.active(second)
	l.until("the stored result", l.count("outputs WHERE task_id=$1 AND epoch=1 AND payload->>'length'='5'", task.Context.TaskID))
	l.until("an empty spool", func() bool { files, _ := filepath.Glob(filepath.Join(dir, "*")); return len(files) == 0 })
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_session WHERE instance='pod-a' AND closed_reason='replaced'") != 1 {
		t.Fatal("the first session was not replaced")
	}
	// A spool that cannot be written refuses the result and sends nothing.
	l.start()
	task = l.take(second)
	check(t, os.Chmod(dir, 0500))
	defer os.Chmod(dir, 0700)
	if os.Geteuid() != 0 {
		if _, err = second.Complete(l.ctx, task.ID, map[string]any{"length": 5}); !errors.Is(err, runtime.ErrSpool) {
			t.Fatal("complete without a spool: ", err)
		}
		check(t, os.Chmod(dir, 0700))
		if delivered, err := second.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || !delivered {
			t.Fatal(delivered, err)
		}
	}
}

// The local REST interface, as contracts/runtime-local.openapi.json has it.
func TestRuntimeLocalInterface(t *testing.T) {
	l := newRuntimeLab(t)
	l.service()
	l.results()
	rt := l.runtime("echo", "pod-a", l.url, nil)
	l.active(rt)
	token := "local-token-of-this-pod"
	api := httptest.NewServer(runtime.Local{Runtime: rt.Runtime, Token: func() string { return token }}.Handler())
	defer api.Close()
	call := func(method, path, bearer, body string) (*http.Response, map[string]any) {
		t.Helper()
		req, err := http.NewRequestWithContext(l.ctx, method, api.URL+path, strings.NewReader(body))
		check(t, err)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res, err := http.DefaultClient.Do(req)
		check(t, err)
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		check(t, err)
		var out map[string]any
		if len(bytes.TrimSpace(raw)) > 0 {
			check(t, json.Unmarshal(raw, &out))
		}
		return res, out
	}
	for _, path := range []string{"POST /v1/tasks/next", "POST /v1/tasks/x/complete", "POST /v1/tasks/x/fail", "POST /v1/tasks/x/heartbeat", "GET /v1/tasks/x/inputs/file", "GET /v1/health", "GET /v1/metadata", "POST /v1/drain"} {
		method, path, _ := strings.Cut(path, " ")
		for _, bearer := range []string{"", "wrong", token + "x"} {
			if res, out := call(method, path, bearer, ""); res.StatusCode != 401 || out["code"] != "UNAUTHENTICATED" {
				t.Fatal(method, path, " without the token: ", res.StatusCode)
			}
		}
	}
	if res, out := call("GET", "/v1/health", token, ""); res.StatusCode != 200 || out["live"] != true || out["broker"] != "connected" || out["registered"] != true || out["state"] != "active" || len(out) != 4 {
		t.Fatal(out)
	}
	if res, _ := call("POST", "/v1/tasks/next", token, `{"waitSeconds":0}`); res.StatusCode != 204 || res.Header.Get("Tessora-Runtime-State") != "active" {
		t.Fatal("next without work: ", res.StatusCode, res.Header)
	}
	for name, body := range map[string]string{"unknown field": `{"wait":1}`, "range": `{"waitSeconds":31}`, "negative": `{"waitSeconds":-1}`, "not an object": `[1]`, "not JSON": `{`} {
		if res, out := call("POST", "/v1/tasks/next", token, body); res.StatusCode != 400 || out["code"] != "INVALID_REQUEST" {
			t.Fatal("next with ", name, ": ", res.StatusCode)
		}
	}
	if res, out := call("POST", "/v1/tasks/next", token, `{"waitSeconds":`+strings.Repeat(" ", 70000)+`1}`); res.StatusCode != 413 || out["code"] != "LIMIT_EXCEEDED" {
		t.Fatal("oversized request: ", res.StatusCode)
	}

	run := l.start()
	res, task := call("POST", "/v1/tasks/next", token, "")
	id, _ := task["id"].(string)
	context, _ := task["context"].(map[string]any)
	if res.StatusCode != 200 || id == "" || res.Header.Get("Tessora-Task-Id") != id || len(task) != 4 || task["input"].(map[string]any)["text"] != "hello" || task["deadline"] == nil ||
		context["executionId"] != run.ID || context["attempt"] != float64(1) || context["capability"] != "text.echo@1.0.0" || context["taskId"] == "" || len(context) != 4 {
		t.Fatal(res.StatusCode, task)
	}
	if res, out := call("GET", "/v1/metadata", token, ""); res.StatusCode != 200 || out["pool"] != "echo" || out["mode"] != "sidecar" || len(out["tasks"].([]any)) != 1 ||
		out["tasks"].([]any)[0].(map[string]any)["id"] != id || out["desired"].(map[string]any)["state"] != "ACTIVE" || out["session"] == nil {
		t.Fatal(out)
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/heartbeat", token, `{"progress":{"percent":50}}`); res.StatusCode != 200 || out["cancelled"] != false || len(out) != 1 {
		t.Fatal(out)
	}
	if res, out := call("POST", "/v1/tasks/unknown/heartbeat", token, ""); res.StatusCode != 200 || out["cancelled"] != true || out["reason"] != "lease_lost" {
		t.Fatal(out)
	}
	for name, body := range map[string]string{"no output": `{}`, "empty": ``, "null": `{"output":null}`, "array": `{"output":[]}`, "extra": `{"output":{},"epoch":2}`} {
		if res, out := call("POST", "/v1/tasks/"+id+"/complete", token, body); res.StatusCode != 400 || out["code"] != "INVALID_REQUEST" {
			t.Fatal("complete with ", name, ": ", res.StatusCode)
		}
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/complete", token, `{"output":{"text":"`+strings.Repeat("x", 66000)+`"}}`); res.StatusCode != 413 || out["code"] != "LIMIT_EXCEEDED" {
		t.Fatal("oversized result: ", res.StatusCode)
	}
	if res, out := call("POST", "/v1/tasks/unknown/complete", token, `{"output":{}}`); res.StatusCode != 409 || out["code"] != "TASK_LOST" {
		t.Fatal("unknown task: ", res.StatusCode)
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/complete", token, `{"output":{"text":"hello"}}`); res.StatusCode != 200 || out["delivered"] != true || len(out) != 1 {
		t.Fatal(res.StatusCode, out)
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/complete", token, `{"output": {"text": "hello"}}`); res.StatusCode != 200 || out["delivered"] != true {
		t.Fatal("repeated complete: ", res.StatusCode)
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/complete", token, `{"output":{"text":"other"}}`); res.StatusCode != 409 || out["code"] != "KEY_REUSED" {
		t.Fatal("complete with another output: ", res.StatusCode)
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/fail", token, `{"retryable":true,"message":"late"}`); res.StatusCode != 409 || out["code"] != "KEY_REUSED" {
		t.Fatal("fail after complete: ", res.StatusCode)
	}
	l.until("the output", l.count("outputs WHERE payload->>'text'='hello'"))

	l.start()
	_, task = call("POST", "/v1/tasks/next", token, `{"waitSeconds":10}`)
	id, _ = task["id"].(string)
	if res, out := call("POST", "/v1/tasks/"+id+"/fail", token, `{"message":"`+strings.Repeat("x", 1025)+`"}`); res.StatusCode != 400 {
		t.Fatal("long message: ", res.StatusCode, out)
	}
	if res, out := call("POST", "/v1/tasks/"+id+"/fail", token, `{"retryable":false,"message":"no such customer"}`); res.StatusCode != 200 || out["delivered"] != true {
		t.Fatal(res.StatusCode, out)
	}
	// The probes need no token and say nothing else.
	probes := httptest.NewServer(rt.Probes())
	defer probes.Close()
	for _, path := range []string{"/live", "/ready"} {
		res, err := http.Get(probes.URL + path)
		check(t, err)
		raw, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || len(raw) != 0 {
			t.Fatal(path, res.StatusCode)
		}
	}
	if res, _ := http.Get(probes.URL + "/v1/metadata"); res.StatusCode != 404 {
		t.Fatal("the probe listener serves the interface")
	}
	// A rotated token takes effect at once.
	old := token
	token = "another-token-of-this-pod"
	if res, _ := call("GET", "/v1/health", old, ""); res.StatusCode != 401 {
		t.Fatal("old token accepted")
	}
	token = ""
	if res, _ := call("GET", "/v1/health", "", ""); res.StatusCode != 401 {
		t.Fatal("empty token accepted")
	}
	token = old
	res, out := call("POST", "/v1/drain", token, "")
	cutoff, err := time.Parse(time.RFC3339Nano, out["cutoff"].(string))
	if res.StatusCode != 202 || err != nil || time.Until(cutoff) > 31*time.Second || time.Until(cutoff) < 20*time.Second {
		t.Fatal(res.StatusCode, out)
	}
	if res, _ := call("POST", "/v1/tasks/next", token, ""); res.StatusCode != 204 || res.Header.Get("Tessora-Runtime-State") != "draining" {
		t.Fatal("draining sidecar handed out work")
	}
}

// The phase 2 gate without a cluster: a worker that has only curl completes
// tasks through the sidecar binary, holds no broker credential, and is
// paused without being asked. tests/staging/deployed.py runs the same on
// the deployed composition.
func TestSidecarWithCurlWorker(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	s := l.service()
	l.results()
	dir := t.TempDir()
	bin := filepath.Join(dir, "runtime")
	build := exec.CommandContext(l.ctx, "go", "build", "-o", bin, "../../cmd/runtime")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
	port := func() string {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		check(t, err)
		defer listener.Close()
		return listener.Addr().String()
	}
	listen, probe := port(), port()
	check(t, os.WriteFile(filepath.Join(dir, "session"), []byte("unused-by-an-open-test-broker"), 0600))
	check(t, os.Mkdir(filepath.Join(dir, "shared"), 0755))
	token := filepath.Join(dir, "shared", "token")
	// One file takes the output of every process of the test.
	output, err := os.Create(filepath.Join(dir, "log"))
	check(t, err)
	defer output.Close()
	logged := func() string {
		raw, _ := os.ReadFile(output.Name())
		return string(raw)
	}
	sidecar := exec.Command(bin, "-pool", "echo", "-instance", "pod-a", "-listen", listen, "-probe", probe, "-token", token,
		"-spool", filepath.Join(dir, "spool"), "-slots", "1", "-drain-seconds", "5", "-lab-broker", l.url, "-lab-session", filepath.Join(dir, "session"))
	sidecar.Env = []string{"TESSORA_TENANT=" + b.Service.Tenant, "TESSORA_NAMESPACE=lab"}
	sidecar.Stdout, sidecar.Stderr = output, output
	check(t, sidecar.Start())
	exited := make(chan error, 1)
	go func() { exited <- sidecar.Wait() }()
	t.Cleanup(func() { sidecar.Process.Kill() })
	probed := func(name string) bool {
		c := exec.Command(bin, name)
		c.Env = []string{"TESSORA_RUNTIME_PROBE=" + probe}
		return c.Run() == nil
	}
	l.until("the sidecar to be ready", func() bool { return probed("ready") })
	if !probed("live") {
		t.Fatal("not live: ", logged())
	}
	if info, err := os.Stat(token); err != nil || info.Size() < 32 {
		t.Fatal("no token file: ", err)
	}

	// The whole worker. It has curl, sed and the token file, and nothing of
	// the broker: not its address, not a credential.
	script := filepath.Join(dir, "worker.sh")
	check(t, os.WriteFile(script, []byte(`set -u
token=$(cat "$TOKEN")
api=http://$LISTEN/v1/tasks
n=0
while [ "$n" -lt "$COUNT" ]; do
  id=$(curl -s -X POST -H "Authorization: Bearer $token" -D - -o "$DIR/task" --data '{"waitSeconds":2}' "$api/next" |
       tr -d '\r' | sed -n 's/^[Tt]essora-[Tt]ask-[Ii]d: //p')
  [ -n "$id" ] || continue
  text=$(sed -n 's/.*"input":{"text":"\([^"]*\)"}.*/\1/p' "$DIR/task")
  printf '{"output":{"text":"%s"}}' "$text" > "$DIR/out"
  curl -s -f -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
       --data-binary @"$DIR/out" "$api/$id/complete" >> "$DIR/answers" || exit 1
  n=$((n+1))
done
`), 0700))
	worker := func(count string) *exec.Cmd {
		c := exec.CommandContext(l.ctx, "sh", script)
		c.Env = []string{"PATH=" + os.Getenv("PATH"), "TOKEN=" + token, "LISTEN=" + listen, "DIR=" + dir, "COUNT=" + count}
		c.Stdout, c.Stderr = output, output
		return c
	}
	first, second := l.start(), l.start()
	check(t, worker("2").Run())
	for _, run := range []store.Run{first, second} {
		l.until("the echo output", l.count("outputs o JOIN wf.tasks t ON (t.tenant,t.ns,t.id)=(o.tenant,o.ns,o.task_id) WHERE t.run_id=$1 AND t.pool='echo' AND o.payload->>'text'='hello'", run.ID))
	}
	answers, err := os.ReadFile(filepath.Join(dir, "answers"))
	check(t, err)
	if strings.Count(string(answers), `{"delivered":true}`) != 2 {
		t.Fatal("answers: ", string(answers))
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_session WHERE pool='echo' AND instance='pod-a' AND mode='sidecar' AND closed_at IS NULL") != 1 {
		t.Fatal("the sidecar has no session")
	}

	// Pause, against a worker that keeps asking for work and is told nothing.
	d := l.set(store.RuntimeChange{Pool: "echo", State: "PAUSED", Reason: "test"})
	check(t, s.Hint("echo", d.Generation))
	state := func() string {
		req, err := http.NewRequestWithContext(l.ctx, "POST", "http://"+listen+"/v1/tasks/next", strings.NewReader(`{"waitSeconds":0}`))
		check(t, err)
		raw, err := os.ReadFile(token)
		check(t, err)
		req.Header.Set("Authorization", "Bearer "+string(raw))
		res, err := http.DefaultClient.Do(req)
		check(t, err)
		res.Body.Close()
		if res.StatusCode != 204 {
			t.Fatal("next: ", res.StatusCode)
		}
		return res.Header.Get("Tessora-Runtime-State")
	}
	l.until("the sidecar to pause", func() bool { return state() == "paused" })
	busy := worker("1")
	check(t, busy.Start())
	third := l.start()
	time.Sleep(2 * time.Second)
	if testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE run_id=$1 AND pool='echo' AND state='QUEUED' AND epoch=0", third.ID) != 1 {
		t.Fatal("a paused pool took work")
	}
	d = l.set(store.RuntimeChange{Pool: "echo", State: "ACTIVE", Reason: "test"})
	check(t, s.Hint("echo", d.Generation))
	check(t, busy.Wait())
	l.until("the output after the pause", l.count("outputs o JOIN wf.tasks t ON (t.tenant,t.ns,t.id)=(o.tenant,o.ns,o.task_id) WHERE t.run_id=$1 AND t.pool='echo'", third.ID))

	// SIGTERM drains and ends the process, and the Controller was told.
	check(t, sidecar.Process.Signal(syscall.SIGTERM))
	select {
	case err = <-exited:
		if err != nil {
			t.Fatal("sidecar exit: ", err, logged())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("sidecar did not stop: ", logged())
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_session WHERE pool='echo' AND instance='pod-a' AND drain_cutoff IS NOT NULL") != 1 {
		t.Fatal("the Controller was not told of the drain")
	}
	if strings.Contains(logged(), "hello") {
		t.Fatal("the sidecar logged a payload")
	}
}

// host answers Runtime requests as a Controller does, and lets a test lose
// the replies to an operation or hold an operation back.
// A Runtime with one slot works through a queue without giving a dispatch
// back. Its session is full between a result and the kernel taking it, and
// with work waiting the next claim always comes in that moment.
func TestRuntimeOneSlotQueue(t *testing.T) {
	l := newRuntimeLab(t)
	l.service()
	l.results()
	const queued = 5
	for range queued {
		l.start()
	}
	c, err := l.b.JS.Consumer(l.ctx, "WORK", "work-"+l.b.Service.Tenant+"-echo")
	check(t, err)
	l.until("the queue", func() bool {
		check(t, l.b.Relay(l.ctx, nil))
		info, err := c.Info(l.ctx)
		check(t, err)
		return info.NumPending == queued
	})
	// The tick is the longest the Runtime keeps asking before it gives a
	// dispatch back, so a slow machine does not change the outcome.
	echo := l.runtime("echo", "pod-a", l.url, func(o *runtime.Options) { o.Slots, o.Tick = 1, time.Second })
	l.active(echo)
	for range queued {
		task := l.take(echo)
		if delivered, err := echo.Complete(l.ctx, task.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
			t.Fatal("complete: ", delivered, err)
		}
	}
	l.until("the results", func() bool {
		return testSQL(t, l.b, "SELECT count(*) FROM wf.outputs o JOIN wf.tasks k ON (k.tenant,k.ns,k.id)=(o.tenant,o.ns,o.task_id) WHERE k.pool='echo'") == queued
	})
	info, err := c.Info(l.ctx)
	check(t, err)
	if info.Delivered.Consumer != queued || info.NumRedelivered != 0 || info.NumAckPending != 0 || info.NumPending != 0 {
		t.Fatalf("a dispatch went back to the broker: delivered %d times for %d dispatches, %d redelivered, %d unacknowledged",
			info.Delivered.Consumer, queued, info.NumRedelivered, info.NumAckPending)
	}
	if testSQL(t, l.b, "SELECT count(*) FROM wf.attempts a JOIN wf.tasks k ON (k.tenant,k.ns,k.id)=(a.tenant,a.ns,a.task_id) WHERE k.pool='echo'") != queued {
		t.Fatal("a task was attempted twice")
	}
}

type host struct {
	mu    sync.Mutex
	lose  map[string]int
	seen  map[string][]time.Time
	hold  map[string]chan struct{}
	done  map[string]int
	clock func() time.Time
}

func (l *runtimeLab) host(clock func() time.Time) *host {
	l.t.Helper()
	nc, err := nats.Connect(l.url)
	check(l.t, err)
	l.t.Cleanup(nc.Close)
	gone, err := nats.Connect(l.url)
	check(l.t, err)
	gone.Close()
	// The Controller's clock is the Runtime's, as the protocol requires.
	// Leases are counted by the database, whose clock no test moves.
	answers := RuntimeService{NC: nc, DB: l.b.DB, Service: l.b.Service, Workers: l.b.Workers, Now: clock}
	// The same Controller on a connection that is gone: it decides and
	// records, and its reply never arrives.
	silent := answers
	silent.NC = gone
	h := &host{lose: map[string]int{}, seen: map[string][]time.Time{}, hold: map[string]chan struct{}{}, done: map[string]int{}, clock: clock}
	sub, err := nc.Subscribe(runtime.Requests(l.b.Service.Tenant, "lab"), func(m *nats.Msg) {
		op := m.Subject[strings.LastIndex(m.Subject, ".")+1:]
		h.mu.Lock()
		h.seen[op] = append(h.seen[op], h.clock())
		s, wait := answers, h.hold[op]
		if h.lose[op] > 0 {
			h.lose[op]--
			s = silent
		}
		h.mu.Unlock()
		go func() {
			if wait != nil {
				select {
				case <-wait:
				case <-l.ctx.Done():
				}
			}
			s.Serve(l.ctx, m.Subject, m.Data)
			h.mu.Lock()
			h.done[op]++
			h.mu.Unlock()
		}()
	})
	check(l.t, err)
	l.t.Cleanup(func() { _ = sub.Unsubscribe() })
	return h
}

func (h *host) set(change func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change()
}

func (h *host) count(of map[string]int, op string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return of[op]
}

// The Controller answers a repeated request with what it granted the first
// time. A Runtime that lost the first reply counts the lease from its first
// send, so that it never believes in a lease the Controller has ended.
func TestRuntimeRepeatKeepsLeaseBoundary(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	var mu sync.Mutex
	var ahead time.Duration
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return time.Now().Add(ahead)
	}
	h := l.host(clock)
	l.results()
	// No renewal comes due by itself. The test moves the Runtime's clock.
	rt := l.runtime("length", "pod-a", l.url, func(o *runtime.Options) { o.Now, o.Renew = clock, 20*time.Second })
	l.active(rt)

	// Claim. The Controller grants the first send and all three replies of
	// the first delivery are lost. The dispatch comes again, and the repeat
	// reads the lease that is seconds old by then.
	h.set(func() { h.lose["claim"] = 3 })
	l.start()
	var task *runtime.Task
	// With no answer the Runtime stops pulling until a sync succeeds.
	l.until("the repeated claim", func() bool {
		task, _ = rt.Next(l.ctx, time.Second)
		return task != nil
	})
	h.mu.Lock()
	sends := len(h.seen["claim"])
	h.mu.Unlock()
	if sends != 4 {
		t.Fatal("sends of the claim: ", sends)
	}
	lease := func() (expires time.Time) {
		check(t, pgx.BeginFunc(l.ctx, b.DB.Pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(l.ctx, "SELECT set_config('wf.tenant',$1,true),set_config('wf.ns','lab',true)", b.Service.Tenant); err != nil {
				return err
			}
			return tx.QueryRow(l.ctx, "SELECT expires_at FROM wf.attempts WHERE task_id=$1 AND epoch=1", task.Context.TaskID).Scan(&expires)
		}))
		return expires
	}
	expires := lease()
	// The Controller stops a silent task 15 seconds before its lease ends.
	if limit := expires.Add(-15 * time.Second); task.Deadline.After(limit) {
		t.Fatal("the Runtime's deadline is ", task.Deadline.Sub(limit), " past the Controller's")
	}
	if m := rt.Metadata(); len(m.Tasks) != 1 || m.Tasks[0].ClaimedAt.After(expires.Add(-store.LeaseTime)) {
		t.Fatal("the claim counts from a later send than the first: ", m.Tasks)
	}

	// Renew. Two replies are lost, each after the Controller renewed.
	h.set(func() { h.lose["renew"] = 2 })
	mu.Lock()
	ahead = 25 * time.Second
	mu.Unlock()
	l.until("the renewal's third send", func() bool { return h.count(h.done, "renew") == 3 })
	h.mu.Lock()
	first := h.seen["renew"][0]
	h.mu.Unlock()
	time.Sleep(300 * time.Millisecond)
	if cancelled, reason := rt.Heartbeat(task.ID); cancelled || !lease().After(expires) {
		t.Fatal("the renewal was not granted: ", cancelled, reason)
	}
	// One second past the lease that the first send was granted. Counted
	// from the third send it would have four more seconds.
	mu.Lock()
	ahead = time.Until(first.Add(store.LeaseTime + time.Second))
	mu.Unlock()
	lost := false
	for end := time.Now().Add(2 * time.Second); !lost && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		lost, _ = rt.Heartbeat(task.ID)
	}
	if !lost {
		t.Fatal("the Runtime kept a lease past the one its first send was granted")
	}
}

// A drain that begins while a claim is under way waits for the claim's
// outcome, and a dispatch that arrives after the drain began is not claimed.
func TestRuntimeDrainCoversClaim(t *testing.T) {
	l := newRuntimeLab(t)
	h := l.host(time.Now)
	l.results()
	long := func(o *runtime.Options) { o.DrainTime = 20 * time.Second }
	rt := l.runtime("length", "pod-a", l.url, long)
	l.active(rt)
	release, claimed := make(chan struct{}), make(chan struct{})
	// The claim is held back, and the drain's own request behind it, so
	// that the Controller grants the claim before it hears of the drain.
	h.set(func() { h.hold["claim"], h.hold["drain"] = release, claimed })
	run := l.start()
	got := make(chan *runtime.Task, 1)
	go func() {
		task, _ := rt.Next(l.ctx, 15*time.Second)
		got <- task
	}()
	l.until("the claim", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.seen["claim"]) == 1 })
	rt.Drain()
	select {
	case err := <-rt.done:
		t.Fatal("the drain ended while a claim was under way: ", err)
	case <-time.After(500 * time.Millisecond):
	}
	close(release)
	task := <-got
	if task == nil {
		t.Fatal("the granted claim was not handed out")
	}
	l.until("the claim's reply", func() bool { return h.count(h.done, "claim") == 1 })
	close(claimed)
	select {
	case err := <-rt.done:
		t.Fatal("the drain ended with a task in hand: ", err)
	case <-time.After(300 * time.Millisecond):
	}
	if delivered, err := rt.Complete(l.ctx, task.ID, map[string]any{"length": 5}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	select {
	case err := <-rt.done:
		check(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("the drain did not end with nothing in hand")
	}
	l.until("the result", l.count("outputs WHERE task_id=$1 AND epoch=1", task.Context.TaskID))

	// A Runtime that waits for work when the drain begins claims nothing
	// that arrives afterwards. The dispatch stays for another Runtime.
	h.set(func() { h.hold = map[string]chan struct{}{} })
	spare := l.runtime("echo", "pod-b", l.url, nil)
	l.active(spare)
	other := l.take(spare)
	if delivered, err := spare.Complete(l.ctx, other.ID, map[string]any{"text": "hello"}); err != nil || !delivered {
		t.Fatal(delivered, err)
	}
	l.until("the first run to complete", l.count("runs WHERE id=$1 AND state='COMPLETED'", run.ID))
	echo := l.runtime("echo", "pod-a", l.url, long)
	l.active(echo)
	go func() {
		task, _ := echo.Next(l.ctx, 15*time.Second)
		got <- task
	}()
	time.Sleep(200 * time.Millisecond)
	echo.Drain()
	before := h.count(h.done, "claim")
	run = l.start()
	if task = <-got; task != nil {
		t.Fatal("a draining Runtime handed out new work: ", task)
	}
	other = l.take(spare)
	if n := h.count(h.done, "claim") - before; other.Context.ExecutionID != run.ID || other.Context.Attempt != 1 || n != 1 {
		t.Fatal("the dispatch was claimed before it reached the other Runtime: ", other.Context, n)
	}
}
