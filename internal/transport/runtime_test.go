package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
)

// leaseRoute is one way for a worker to claim and renew. The fencing suite
// below runs unchanged over each route. A call returns the refusal code, or
// the empty string when it was granted.
type leaseRoute struct {
	claim func(pool, key, task, dispatch string) (store.Lease, string)
	renew func(pool, key, task, attempt string, epoch int) (time.Time, string)
	// What a claim on a paused pool answers.
	paused string
}

func key() string { return "k" + strings.ToLower(rand.Text()) }

type runtimeLab struct {
	t       *testing.T
	ctx     context.Context
	b       Broker
	url     string
	release string
	runs    int
}

func newRuntimeLab(t *testing.T) *runtimeLab {
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires ephemeral PostgreSQL and nats-server")
	}
	return newRuntimeLabAt(t, localNATS(t))
}

// newRuntimeLabAt builds the lab on a broker that the test started.
func newRuntimeLabAt(t *testing.T, url string) *runtimeLab {
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	// The tenant fits a deployed cell's scope name, so that the sidecar
	// binary accepts it.
	b := testBroker(t, "t"+strings.ToLower(rand.Text()), url)
	_, err := b.Setup(ctx)
	check(t, err)
	src, err := os.ReadFile("../../examples/fork.yaml")
	check(t, err)
	plan, err := compiler.Compile(src)
	check(t, err)
	rel, err := b.DB.Publish(ctx, b.Service, rand.Text(), src, plan.LockDigest())
	check(t, err)
	return &runtimeLab{t: t, ctx: ctx, b: b, url: url, release: rel.ID}
}

// start runs the fork workflow once and publishes its two dispatches, with
// whatever else waits in the outbox, as the scheduler does.
func (l *runtimeLab) start() store.Run {
	l.t.Helper()
	l.runs++
	run, err := l.b.DB.Start(l.ctx, l.b.Service, rand.Text(), l.release, "run-"+rand.Text(), store.Object{"text": "hello"})
	check(l.t, err)
	for range 6 {
		check(l.t, l.b.Relay(l.ctx, nil))
	}
	return run
}

// next takes the pool's next dispatch from the broker, as a worker does.
func (l *runtimeLab) next(pool string) result {
	l.t.Helper()
	c, err := l.b.JS.Consumer(l.ctx, "WORK", "work-"+l.b.Service.Tenant+"-"+pool)
	check(l.t, err)
	m, err := c.Next(jetstream.FetchMaxWait(5 * time.Second))
	check(l.t, err)
	var f result
	check(l.t, json.Unmarshal(m.Data(), &f))
	check(l.t, m.DoubleAck(l.ctx))
	return f
}

func (l *runtimeLab) expire(task string) {
	l.t.Helper()
	testSQL(l.t, l.b, `WITH expired AS (UPDATE wf.attempts SET expires_at=now()-interval '1 second' WHERE task_id=$1 RETURNING task_id),
 due AS (UPDATE wf.tasks SET due_at=now()-interval '1 second' WHERE id IN (SELECT task_id FROM expired) RETURNING id) SELECT count(*) FROM due`, task)
}

func (l *runtimeLab) operator() store.Principal {
	return store.Principal{Tenant: l.b.Service.Tenant, Namespace: "lab", Actor: "operator", Role: "workflow-operator"}
}

func (l *runtimeLab) set(c store.RuntimeChange) store.Desired {
	l.t.Helper()
	d, err := l.b.DB.SetRuntime(l.ctx, l.operator(), rand.Text(), c)
	check(l.t, err)
	return d
}

// storeRoute is what the retired HTTP binding called: the store's claim and
// renewal without a Runtime session. ADR 007 removed the routes. These
// functions remain, because an attempt that was claimed through them before
// the change must still end by the same rules.
func (l *runtimeLab) storeRoute() leaseRoute {
	code := func(err error) string {
		if err == nil {
			return ""
		}
		for _, known := range []error{store.ErrHidden, store.ErrDenied, store.ErrStale, store.ErrReused, store.ErrPaused, store.ErrDisabled} {
			if errors.Is(err, known) {
				return known.Error()
			}
		}
		l.t.Fatal("refusal without a code: ", err)
		return ""
	}
	return leaseRoute{paused: store.ErrPaused.Error(),
		claim: func(pool, key, task, dispatch string) (store.Lease, string) {
			lease, err := l.b.DB.Claim(l.ctx, l.b.Workers[pool], key, task, dispatch)
			return lease, code(err)
		},
		renew: func(pool, key, task, attempt string, epoch int) (time.Time, string) {
			until, err := l.b.DB.Renew(l.ctx, l.b.Workers[pool], key, task, attempt, epoch)
			return until, code(err)
		}}
}

// service starts the Controller's listener on its own connection.
func (l *runtimeLab) service(sidecarOnly ...string) RuntimeService {
	l.t.Helper()
	nc, err := nats.Connect(l.url)
	check(l.t, err)
	l.t.Cleanup(nc.Close)
	s := RuntimeService{NC: nc, DB: l.b.DB, Service: l.b.Service, Workers: l.b.Workers, SidecarOnly: sidecarOnly}
	_, err = s.Start(l.ctx)
	check(l.t, err)
	return s
}

// call repeats a request that got no reply, with the same ID, as the
// contract tells a Runtime to do.
func (l *runtimeLab) call(c runtime.Client, op, id string, path map[string]string, body, out any) string {
	l.t.Helper()
	for range 10 {
		err := c.Call(l.ctx, op, id, path, body, out)
		if errors.Is(err, runtime.ErrNoReply) {
			continue
		}
		if err == nil {
			return ""
		}
		if code := runtime.Code(err); code != "" {
			return code
		}
		l.t.Fatal(op, ": ", err)
	}
	l.t.Fatal(op, ": no reply")
	return ""
}

type registered struct {
	Session string
	Desired store.Desired
	Observe int `json:"observeSeconds"`
	Lease   int `json:"leaseSeconds"`
	Renew   int `json:"renewSeconds"`
}

// client registers one Runtime instance of a pool and returns its client.
func (l *runtimeLab) client(pool, instance, mode string, slots int) (runtime.Client, registered, string) {
	l.t.Helper()
	nc, err := nats.Connect(l.url)
	check(l.t, err)
	l.t.Cleanup(nc.Close)
	c := runtime.Client{NC: nc, Address: runtime.Address{Tenant: l.b.Service.Tenant, Namespace: "lab", Worker: pool, Instance: instance}}
	var out registered
	code := l.call(c, "register", key(), nil, store.Object{"mode": mode, "version": "1.0.0", "slots": slots}, &out)
	c.Address.Session = out.Session
	return c, out, code
}

type claimed struct {
	Attempt  string    `json:"attemptId"`
	Epoch    int       `json:"epoch"`
	Expires  time.Time `json:"expiresAt"`
	Deadline time.Time `json:"deadline"`
}

func (l *runtimeLab) claim(c runtime.Client, id, task, dispatch string) (claimed, string) {
	l.t.Helper()
	var out claimed
	code := l.call(c, "claim", id, map[string]string{"task": task}, store.Object{"dispatch": dispatch}, &out)
	return out, code
}

func (l *runtimeLab) renew(c runtime.Client, id, task, attempt string, epoch int) (time.Time, string) {
	l.t.Helper()
	var out struct{ ExpiresAt time.Time }
	code := l.call(c, "renew", id, map[string]string{"task": task}, store.Object{"attemptId": attempt, "epoch": epoch}, &out)
	return out.ExpiresAt, code
}

// natsRoute is the Runtime protocol, with one registered session per pool.
func (l *runtimeLab) natsRoute() leaseRoute {
	l.service()
	clients := map[string]runtime.Client{}
	for _, pool := range []string{"length", "echo"} {
		c, _, code := l.client(pool, "pod-a", "sidecar", 8)
		if code != "" {
			l.t.Fatal("register: ", code)
		}
		clients[pool] = c
	}
	return leaseRoute{paused: "RUNTIME_PAUSED",
		claim: func(pool, key, task, dispatch string) (store.Lease, string) {
			out, code := l.claim(clients[pool], key, task, dispatch)
			return store.Lease{Attempt: out.Attempt, Epoch: out.Epoch, Expires: out.Expires}, code
		},
		renew: func(pool, key, task, attempt string, epoch int) (time.Time, string) {
			return l.renew(clients[pool], key, task, attempt, epoch)
		}}
}

// The lease fence. Claim and renewal moved from HTTP to NATS in phase 2, and
// every rule here holds over the Runtime protocol and in the store alone.
func TestLeaseFence(t *testing.T) {
	for name, route := range map[string]func(*runtimeLab) leaseRoute{"store": (*runtimeLab).storeRoute, "nats": (*runtimeLab).natsRoute} {
		t.Run(name, func(t *testing.T) {
			l := newRuntimeLab(t)
			leaseFence(l, route(l))
		})
	}
}

// A run in flight across the change of ADR 007. A worker claimed its task
// over the HTTP binding, so the attempt names no Runtime session. Its lease
// is a row in the database, and the Controller that no longer has the route
// ends that attempt by the same rules: the result counts while the lease is
// valid, a Runtime cannot take the task before the lease ends, and after it
// ends the next dispatch goes to a Runtime session.
func TestAttemptClaimedBeforeRetirement(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	run := l.start()
	length, echo := l.next("length"), l.next("echo")
	// Before the change: what the two retired routes did in the store.
	old := map[string]store.Lease{}
	for pool, f := range map[string]result{"length": length, "echo": echo} {
		lease, err := b.DB.Claim(l.ctx, b.Workers[pool], key(), f.TaskID, f.DispatchID)
		check(t, err)
		if _, err = b.DB.Renew(l.ctx, b.Workers[pool], key(), f.TaskID, lease.Attempt, lease.Epoch); err != nil {
			t.Fatal("renewal before the change: ", err)
		}
		old[pool] = lease
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_hold") != 0 || testSQL(t, b, "SELECT count(*) FROM wf.attempts") != 2 {
		t.Fatal("an attempt without a session has no hold")
	}

	// After the change: the Controller answers Runtimes only.
	l.service()
	rt := map[string]runtime.Client{}
	for _, pool := range []string{"length", "echo"} {
		c, _, code := l.client(pool, "pod-new", "sidecar", 8)
		if code != "" {
			t.Fatal("register: ", code)
		}
		rt[pool] = c
	}
	// A Runtime cannot take or renew a task that the old attempt holds.
	for pool, f := range map[string]result{"length": length, "echo": echo} {
		if _, code := l.claim(rt[pool], key(), f.TaskID, f.DispatchID); code != "STALE_LEASE" {
			t.Fatal("a Runtime took a task under a valid lease: ", code)
		}
		if _, code := l.renew(rt[pool], key(), f.TaskID, old[pool].Attempt, old[pool].Epoch); code != "STALE_LEASE" {
			t.Fatal("a Runtime renewed an attempt that it does not hold: ", code)
		}
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.attempts") != 2 || testSQL(t, b, "SELECT count(*) FROM wf.runtime_hold") != 0 {
		t.Fatal("a refused claim left an attempt")
	}

	// The old worker's result arrives over the broker, as it always did,
	// and counts while its lease is valid.
	done := store.Result{Run: run.ID, Task: length.TaskID, Dispatch: length.DispatchID, Attempt: old["length"].Attempt, Epoch: old["length"].Epoch, Status: "success", Payload: store.Object{"length": 5}}
	check(t, b.DB.Apply(l.ctx, b.Workers["length"], rand.Text(), done))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'length'='5' AND epoch=1") != 1 {
		t.Fatal("the result of an attempt from before the change was not recorded")
	}

	// The other worker never comes back: it can no longer renew. Its lease
	// ends by its deadline, and its late result is refused.
	l.expire(echo.TaskID)
	late := store.Result{Run: run.ID, Task: echo.TaskID, Dispatch: echo.DispatchID, Attempt: old["echo"].Attempt, Epoch: old["echo"].Epoch, Status: "success", Payload: store.Object{"text": "late"}}
	if err := b.DB.Apply(l.ctx, b.Workers["echo"], rand.Text(), late); !errors.Is(err, store.ErrStale) {
		t.Fatal("expired lease delivered a result: ", err)
	}
	check(t, b.DB.Expire(l.ctx, b.Service))
	check(t, b.Relay(l.ctx, nil))
	retry := l.next("echo")
	if retry.TaskID != echo.TaskID || retry.DispatchID == echo.DispatchID {
		t.Fatal("retry identity: ", retry)
	}
	// The first delivery is gone for a Runtime too. The retry is claimed
	// by a session, which holds it and renews it.
	if _, code := l.claim(rt["echo"], key(), echo.TaskID, echo.DispatchID); code != "STALE_LEASE" {
		t.Fatal("replaced dispatch claimed: ", code)
	}
	current, code := l.claim(rt["echo"], key(), retry.TaskID, retry.DispatchID)
	if code != "" || current.Epoch != 2 || current.Attempt == old["echo"].Attempt {
		t.Fatal("retry by a Runtime: ", code, current)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_hold WHERE task_id=$1 AND epoch=2 AND session=$2", echo.TaskID, rt["echo"].Address.Session) != 1 {
		t.Fatal("the retry is not held by the session")
	}
	if _, code = l.renew(rt["echo"], key(), echo.TaskID, current.Attempt, current.Epoch); code != "" {
		t.Fatal("renewal by the session: ", code)
	}
	// The attempt from before the change cannot renew or deliver any more.
	if _, err := b.DB.Renew(l.ctx, b.Workers["echo"], key(), echo.TaskID, old["echo"].Attempt, old["echo"].Epoch); !errors.Is(err, store.ErrStale) {
		t.Fatal("first epoch renewed after the retry: ", err)
	}
	if err := b.DB.Apply(l.ctx, b.Workers["echo"], rand.Text(), late); !errors.Is(err, store.ErrStale) {
		t.Fatal("late result accepted: ", err)
	}
	late.Dispatch, late.Attempt, late.Epoch, late.Payload = retry.DispatchID, current.Attempt, current.Epoch, store.Object{"text": "hello"}
	check(t, b.DB.Apply(l.ctx, b.Workers["echo"], rand.Text(), late))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'text'='hello' AND epoch=2") != 1 ||
		testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'text'='late'") != 0 ||
		testSQL(t, b, "SELECT count(*) FROM wf.runs WHERE id=$1 AND state='COMPLETED'", run.ID) != 1 {
		t.Fatal("the run did not complete with the winning attempts")
	}
}

func leaseFence(l *runtimeLab, r leaseRoute) {
	t, b := l.t, l.b
	run := l.start()
	length, echo := l.next("length"), l.next("echo")
	attempts := func() int { return testSQL(t, b, "SELECT count(*) FROM wf.attempts") }

	// A claim is granted once. Its key returns the same lease again.
	first := key()
	lease, code := r.claim("length", first, length.TaskID, length.DispatchID)
	if code != "" || lease.Epoch != 1 || lease.Attempt == "" || time.Until(lease.Expires) < 50*time.Second || time.Until(lease.Expires) > 61*time.Second {
		t.Fatal("claim: ", code, lease)
	}
	again, code := r.claim("length", first, length.TaskID, length.DispatchID)
	if code != "" || again.Attempt != lease.Attempt || again.Epoch != 1 || !again.Expires.Equal(lease.Expires) {
		t.Fatal("repeated claim: ", code, again)
	}
	if _, code = r.claim("length", first, length.TaskID, "other"); code != "KEY_REUSED" {
		t.Fatal("key reused with another dispatch: ", code)
	}
	// A running task has one lease. A second delivery cannot take it.
	if _, code = r.claim("length", key(), length.TaskID, length.DispatchID); code != "STALE_LEASE" {
		t.Fatal("running task claimed again: ", code)
	}
	if _, code = r.claim("length", key(), length.TaskID, "unknown"); code != "STALE_LEASE" {
		t.Fatal("unknown dispatch claimed: ", code)
	}
	// A pool sees only its own tasks.
	if _, code = r.claim("echo", key(), length.TaskID, length.DispatchID); code != "HIDDEN_RESOURCE" {
		t.Fatal("task of another pool claimed: ", code)
	}
	if _, code = r.renew("echo", key(), length.TaskID, lease.Attempt, lease.Epoch); code != "HIDDEN_RESOURCE" {
		t.Fatal("lease of another pool renewed: ", code)
	}
	if attempts() != 1 {
		t.Fatal("a refused claim left an attempt")
	}

	// Renewal extends the one lease, by its attempt and epoch only.
	renewal := key()
	until, code := r.renew("length", renewal, length.TaskID, lease.Attempt, lease.Epoch)
	if code != "" || until.Before(lease.Expires) {
		t.Fatal("renew: ", code, until)
	}
	if same, code := r.renew("length", renewal, length.TaskID, lease.Attempt, lease.Epoch); code != "" || !same.Equal(until) {
		t.Fatal("repeated renew: ", code, same)
	}
	if _, code = r.renew("length", renewal, length.TaskID, lease.Attempt, 2); code != "KEY_REUSED" {
		t.Fatal("key reused with another epoch: ", code)
	}
	if _, code = r.renew("length", key(), length.TaskID, lease.Attempt, 2); code != "STALE_LEASE" {
		t.Fatal("wrong epoch renewed: ", code)
	}
	if _, code = r.renew("length", key(), length.TaskID, "other", lease.Epoch); code != "STALE_LEASE" {
		t.Fatal("wrong attempt renewed: ", code)
	}

	// An operator's pause holds on the Controller's side, whatever the
	// worker does. It stops new claims and leaves work in hand alone.
	l.set(store.RuntimeChange{Pool: "echo", State: "PAUSED", Reason: "test"})
	l.set(store.RuntimeChange{Pool: "length", State: "PAUSED", Reason: "test"})
	held := key()
	if _, code = r.claim("echo", held, echo.TaskID, echo.DispatchID); code != r.paused {
		t.Fatal("paused pool claimed: ", code)
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.tasks WHERE id=$1 AND state='QUEUED' AND epoch=0", echo.TaskID) != 1 || attempts() != 1 {
		t.Fatal("a paused claim changed the task")
	}
	if _, code = r.renew("length", key(), length.TaskID, lease.Attempt, lease.Epoch); code != "" {
		t.Fatal("paused pool lost its lease in hand: ", code)
	}
	l.set(store.RuntimeChange{Pool: "echo", State: "ACTIVE", Reason: "test"})
	l.set(store.RuntimeChange{Pool: "length", State: "ACTIVE", Reason: "test"})
	// The refusal recorded nothing, so the same request now succeeds.
	other, code := r.claim("echo", held, echo.TaskID, echo.DispatchID)
	if code != "" || other.Epoch != 1 {
		t.Fatal("claim after resume: ", code)
	}
	check(t, b.DB.Apply(l.ctx, b.Workers["echo"], rand.Text(), store.Result{Run: run.ID, Task: echo.TaskID, Dispatch: echo.DispatchID, Attempt: other.Attempt, Epoch: other.Epoch, Status: "success", Payload: store.Object{"text": "hello"}}))

	// The deadline ends the lease by itself, before any reaper runs.
	l.expire(length.TaskID)
	if _, code = r.renew("length", key(), length.TaskID, lease.Attempt, lease.Epoch); code != "STALE_LEASE" {
		t.Fatal("expired lease renewed: ", code)
	}
	late := store.Result{Run: run.ID, Task: length.TaskID, Dispatch: length.DispatchID, Attempt: lease.Attempt, Epoch: lease.Epoch, Status: "success", Payload: store.Object{"length": 99}}
	if err := b.DB.Apply(l.ctx, b.Workers["length"], rand.Text(), late); !errors.Is(err, store.ErrStale) {
		t.Fatal("expired lease delivered a result: ", err)
	}
	check(t, b.DB.Expire(l.ctx, b.Service))
	check(t, b.Relay(l.ctx, nil))
	// The retry has a new dispatch. The first delivery cannot claim it.
	if _, code = r.claim("length", key(), length.TaskID, length.DispatchID); code != "STALE_LEASE" {
		t.Fatal("replaced dispatch claimed: ", code)
	}
	retry := l.next("length")
	current, code := r.claim("length", key(), retry.TaskID, retry.DispatchID)
	if code != "" || retry.TaskID != length.TaskID || retry.DispatchID == length.DispatchID || current.Epoch != 2 || current.Attempt == lease.Attempt {
		t.Fatal("retry identity: ", code, current)
	}
	if _, code = r.renew("length", key(), length.TaskID, lease.Attempt, lease.Epoch); code != "STALE_LEASE" {
		t.Fatal("first epoch renewed after the retry: ", code)
	}
	if err := b.DB.Apply(l.ctx, b.Workers["length"], rand.Text(), late); !errors.Is(err, store.ErrStale) {
		t.Fatal("late result accepted: ", err)
	}
	if _, code = r.renew("length", key(), length.TaskID, current.Attempt, current.Epoch); code != "" {
		t.Fatal("current epoch not renewed: ", code)
	}
	late.Dispatch, late.Attempt, late.Epoch, late.Payload = retry.DispatchID, current.Attempt, current.Epoch, store.Object{"length": 5}
	check(t, b.DB.Apply(l.ctx, b.Workers["length"], rand.Text(), late))
	if testSQL(t, b, "SELECT count(*) FROM wf.outputs WHERE payload->>'length'='5' AND epoch=2") != 1 ||
		testSQL(t, b, "SELECT count(*) FROM wf.runs WHERE id=$1 AND state='COMPLETED'", run.ID) != 1 {
		t.Fatal("winning epoch not recorded")
	}
}

// The rules that only a session can break.
func TestRuntimeSessions(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	l.service()
	sessions := func(where string, args ...any) int {
		t.Helper()
		return testSQL(t, b, "SELECT count(*) FROM wf.runtime_session WHERE "+where, args...)
	}

	a, reg, code := l.client("length", "pod-a", "sidecar", 1)
	if code != "" || reg.Session == "" || reg.Session == "boot" || reg.Desired != (store.Desired{State: "ACTIVE", Slots: 1}) || reg.Observe != 15 || reg.Lease != 60 || reg.Renew != 20 {
		t.Fatal("register: ", code, reg)
	}
	// A repeated registration returns the session it opened.
	boot := a
	boot.Address.Session = ""
	id := key()
	var one, two registered
	body := store.Object{"mode": "embedded", "version": "1.0.0", "slots": 2}
	if l.call(boot, "register", id, nil, body, &one) != "" || l.call(boot, "register", id, nil, body, &two) != "" || one.Session != two.Session || one.Session == reg.Session {
		t.Fatal("repeated register: ", one, two)
	}
	// It replaced the first session of the instance, which never reopens.
	if sessions("id=$1 AND closed_reason='replaced'", reg.Session) != 1 || sessions("instance='pod-a' AND closed_at IS NULL") != 1 {
		t.Fatal("older session left open")
	}
	if code = l.call(a, "sync", key(), nil, nil, nil); code != "SESSION_CLOSED" {
		t.Fatal("replaced session synced: ", code)
	}
	a.Address.Session = one.Session
	var synced struct{ Desired store.Desired }
	if code = l.call(a, "sync", key(), nil, nil, &synced); code != "" || synced.Desired != (store.Desired{State: "ACTIVE", Slots: 2}) {
		t.Fatal("sync: ", code, synced)
	}

	// A session is bound to its pool and its instance.
	unknown := a
	unknown.Address.Session = "s" + strings.ToLower(rand.Text())
	if code = l.call(unknown, "sync", key(), nil, nil, nil); code != "SESSION_CLOSED" {
		t.Fatal("unknown session: ", code)
	}
	for _, address := range []runtime.Address{
		{Tenant: b.Service.Tenant, Namespace: "lab", Worker: "echo", Instance: "pod-a", Session: one.Session},
		{Tenant: b.Service.Tenant, Namespace: "lab", Worker: "length", Instance: "pod-b", Session: one.Session},
	} {
		thief := a
		thief.Address = address
		if code = l.call(thief, "sync", key(), nil, nil, nil); code != "ACCESS_DENIED" {
			t.Fatal("session used from ", address, ": ", code)
		}
	}
	for _, pool := range []string{"unknown", "dp_" + strings.Repeat("0", 64)} {
		stranger := boot
		stranger.Address.Worker = pool
		if code = l.call(stranger, "register", key(), nil, body, nil); code != "ACCESS_DENIED" {
			t.Fatal("pool outside the cell registered: ", code)
		}
	}
	for name, bad := range map[string]store.Object{
		"mode": {"mode": "direct", "version": "1.0.0", "slots": 1}, "slots": {"mode": "sidecar", "version": "1.0.0", "slots": 0},
		"version": {"mode": "sidecar", "version": "", "slots": 1}, "extra": {"mode": "sidecar", "version": "1.0.0", "slots": 1, "pool": "echo"},
	} {
		if code = l.call(boot, "register", key(), nil, bad, nil); code != "INVALID_SCHEMA" {
			t.Fatal("register with bad ", name, ": ", code)
		}
	}
	if code = l.call(a, "register", key(), nil, body, nil); code != "ACCESS_DENIED" {
		t.Fatal("register on a session subject: ", code)
	}
	if code = l.call(boot, "sync", key(), nil, nil, nil); code != "ACCESS_DENIED" {
		t.Fatal("sync on the boot subject: ", code)
	}
	if code = l.call(a, "sync", key(), map[string]string{"task": "x"}, nil, nil); code != "INVALID_SCHEMA" {
		t.Fatal("sync with a path: ", code)
	}
	if code = l.call(a, "advertise", key(), nil, nil, nil); code != "INVALID_SCHEMA" {
		t.Fatal("unknown operation: ", code)
	}

	// Slots bound what one session holds. Two runs give two length tasks.
	l.start()
	l.start()
	first, second := l.next("length"), l.next("length")
	l.next("echo")
	l.next("echo")
	if synced.Desired.Slots != 2 {
		t.Fatal(synced)
	}
	l.set(store.RuntimeChange{Pool: "length", State: "ACTIVE", Slots: 1, Reason: "one at a time"})
	if code = l.call(a, "sync", key(), nil, nil, &synced); code != "" || synced.Desired != (store.Desired{State: "ACTIVE", Generation: 1, Slots: 1}) {
		t.Fatal("pool cap not reported: ", code, synced)
	}
	lease, code := l.claim(a, key(), first.TaskID, first.DispatchID)
	if code != "" || lease.Epoch != 1 || !lease.Deadline.Equal(lease.Expires.Add(-15*time.Second)) {
		t.Fatal("claim: ", code, lease)
	}
	waiting := key()
	if _, code = l.claim(a, waiting, second.TaskID, second.DispatchID); code != "RUNTIME_FULL" {
		t.Fatal("claim beyond slots: ", code)
	}

	// Only the session that claimed an attempt renews it.
	peer, _, code := l.client("length", "pod-b", "sidecar", 4)
	if code != "" {
		t.Fatal(code)
	}
	if _, code = l.renew(peer, key(), first.TaskID, lease.Attempt, lease.Epoch); code != "STALE_LEASE" {
		t.Fatal("lease renewed by another session: ", code)
	}
	if _, code = l.renew(a, key(), first.TaskID, lease.Attempt, lease.Epoch); code != "" {
		t.Fatal("renew: ", code)
	}

	// A session that has been silent for 45 seconds claims nothing until it
	// speaks again. Renewal of work in hand does not depend on it.
	testSQL(t, b, "UPDATE wf.runtime_session SET seen_at=clock_timestamp()-interval '46 seconds' WHERE id=$1 RETURNING 1", peer.Address.Session)
	if _, code = l.claim(peer, waiting, second.TaskID, second.DispatchID); code != "RUNTIME_UNOBSERVED" {
		t.Fatal("silent session claimed: ", code)
	}
	if code = l.call(peer, "sync", key(), nil, nil, nil); code != "" {
		t.Fatal(code)
	}

	// An instance can be paused alone. The pool's other instances work on.
	if d := l.set(store.RuntimeChange{Pool: "length", Instance: "pod-b", State: "PAUSED", Reason: "test"}); d != (store.Desired{State: "PAUSED", Generation: 2, Slots: 1}) {
		t.Fatal(d)
	}
	if _, code = l.claim(peer, waiting, second.TaskID, second.DispatchID); code != "RUNTIME_PAUSED" {
		t.Fatal("paused instance claimed: ", code)
	}
	if code = l.call(a, "sync", key(), nil, nil, &synced); code != "" || synced.Desired != (store.Desired{State: "ACTIVE", Generation: 2, Slots: 1}) {
		t.Fatal("pause of one instance reached another: ", code, synced)
	}
	l.set(store.RuntimeChange{Pool: "length", Instance: "pod-b", State: "ACTIVE", Reason: "test"})
	other, code := l.claim(peer, waiting, second.TaskID, second.DispatchID)
	if code != "" {
		t.Fatal("claim after resume: ", code)
	}

	// Reports are stored in order and carry no authority.
	report := func(sequence int, state string) store.Object {
		return store.Object{"sequence": sequence, "state": state, "slots": 4, "tasks": []any{}, "observedAt": time.Now().UTC(), "version": "1.0.0"}
	}
	if code = l.call(peer, "observe", key(), nil, report(2, "READY"), &synced); code != "" || synced.Desired.State != "ACTIVE" {
		t.Fatal("observe: ", code)
	}
	if code = l.call(peer, "observe", key(), nil, report(1, "STOPPED"), nil); code != "" {
		t.Fatal("older report refused: ", code)
	}
	if sessions("id=$1 AND sequence=2 AND report->>'state'='READY'", peer.Address.Session) != 1 {
		t.Fatal("an older report replaced a newer one")
	}
	if code = l.call(peer, "observe", key(), nil, report(3, "FENCED"), nil); code != "INVALID_SCHEMA" {
		t.Fatal("unknown observed state: ", code)
	}

	// Drain: no new work at once, work in hand until the cutoff, then closed.
	var drained struct{ Cutoff time.Time }
	if code = l.call(peer, "drain", key(), nil, store.Object{"reason": "shutdown"}, &drained); code != "" || time.Until(drained.Cutoff) < 50*time.Second || time.Until(drained.Cutoff) > 61*time.Second {
		t.Fatal("drain: ", code, drained)
	}
	var twice struct{ Cutoff time.Time }
	if code = l.call(peer, "drain", key(), nil, store.Object{"reason": "again"}, &twice); code != "" || !twice.Cutoff.Equal(drained.Cutoff) {
		t.Fatal("a second drain moved the cutoff: ", code)
	}
	if code = l.call(peer, "sync", key(), nil, nil, &synced); code != "" || synced.Desired.State != "DRAINING" {
		t.Fatal("drain not reported: ", code, synced)
	}
	if _, code = l.claim(peer, key(), first.TaskID, first.DispatchID); code != "RUNTIME_PAUSED" {
		t.Fatal("draining session claimed: ", code)
	}
	if _, code = l.renew(peer, key(), second.TaskID, other.Attempt, other.Epoch); code != "" {
		t.Fatal("draining session lost its lease in hand: ", code)
	}
	testSQL(t, b, "UPDATE wf.runtime_session SET drain_cutoff=clock_timestamp() WHERE id=$1 RETURNING 1", peer.Address.Session)
	if _, code = l.renew(peer, key(), second.TaskID, other.Attempt, other.Epoch); code != "SESSION_CLOSED" {
		t.Fatal("renewed past the drain cutoff: ", code)
	}
	if code = l.call(peer, "sync", key(), nil, nil, nil); code != "SESSION_CLOSED" {
		t.Fatal("synced past the drain cutoff: ", code)
	}

	// An operator's drain of one instance sets the same cutoff.
	l.set(store.RuntimeChange{Pool: "length", Instance: "pod-a", State: "DRAINING", Reason: "node maintenance"})
	if sessions("id=$1 AND drain_cutoff>clock_timestamp()+interval '50 seconds' AND closed_at IS NULL", a.Address.Session) != 1 {
		t.Fatal("operator drain set no cutoff")
	}
	if _, code = l.renew(a, key(), first.TaskID, lease.Attempt, lease.Epoch); code != "" {
		t.Fatal(code)
	}
	// Disabling stops everything of the pool, work in hand included.
	l.set(store.RuntimeChange{Pool: "length", State: "DISABLED", Reason: "test"})
	if _, code = l.renew(a, key(), first.TaskID, lease.Attempt, lease.Epoch); code != "RUNTIME_DISABLED" {
		t.Fatal("disabled pool renewed: ", code)
	}
	if _, code = l.claim(a, key(), second.TaskID, second.DispatchID); code != "RUNTIME_DISABLED" {
		t.Fatal("disabled pool claimed: ", code)
	}
	// A disabled session keeps reporting, so that it learns of the end.
	if code = l.call(a, "sync", key(), nil, nil, &synced); code != "" || synced.Desired.State != "DISABLED" {
		t.Fatal("disabled pool not reported: ", code, synced)
	}
	// Every change is on record under its own generation.
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_change WHERE pool='length' AND actor='operator'") != 5 ||
		testSQL(t, b, "SELECT max(generation) FROM wf.runtime_change WHERE pool='length'") != 5 {
		t.Fatal("changes of desired state not recorded")
	}

	// A worker identity cannot change desired state, and neither can a
	// request for a pool outside the cell.
	if _, err := b.DB.SetRuntime(l.ctx, b.Workers["echo"], rand.Text(), store.RuntimeChange{Pool: "echo", State: "ACTIVE"}); !errors.Is(err, store.ErrDenied) {
		t.Fatal("worker changed desired state: ", err)
	}
	plain := l.operator()
	plain.Role = ""
	if _, err := b.DB.SetRuntime(l.ctx, plain, rand.Text(), store.RuntimeChange{Pool: "echo", State: "PAUSED"}); !errors.Is(err, store.ErrDenied) {
		t.Fatal("desired state changed without the operator role: ", err)
	}
	for _, c := range []store.RuntimeChange{{Pool: "unknown", State: "PAUSED"}, {Pool: "echo", State: "FENCED"}, {Pool: "echo", State: "DRAINING"}, {Pool: "echo", Instance: "pod-a", State: "ACTIVE", Slots: 2}} {
		if _, err := b.DB.SetRuntime(l.ctx, l.operator(), rand.Text(), c); err == nil {
			t.Fatal("accepted ", c)
		}
	}
}

// A pool that accepts sidecars only refuses an embedded Runtime at the
// Controller, whatever the worker image contains.
func TestSidecarOnlyPool(t *testing.T) {
	l := newRuntimeLab(t)
	l.service("echo")
	if _, _, code := l.client("echo", "pod-a", "embedded", 1); code != "SIDECAR_ONLY" {
		t.Fatal("embedded Runtime registered in a sidecar-only pool: ", code)
	}
	if testSQL(t, l.b, "SELECT count(*) FROM wf.runtime_session") != 0 {
		t.Fatal("a refused registration opened a session")
	}
	if _, _, code := l.client("echo", "pod-a", "sidecar", 1); code != "" {
		t.Fatal(code)
	}
	if _, _, code := l.client("length", "pod-a", "embedded", 1); code != "" {
		t.Fatal(code)
	}
}

// The subject carries the identity that the broker checked. The envelope
// can neither change it nor choose where the answer goes.
func TestRuntimeEnvelope(t *testing.T) {
	l := newRuntimeLab(t)
	s := l.service()
	c, _, code := l.client("length", "pod-a", "sidecar", 1)
	if code != "" {
		t.Fatal(code)
	}
	nc, a := c.NC, c.Address
	envelope := func(change func(store.Object)) (string, []byte) {
		id := key()
		now := time.Now().UTC()
		r := store.Object{"protocol": 1, "requestId": id, "tenant": a.Tenant, "namespace": a.Namespace, "worker": a.Worker, "instance": a.Instance,
			"session": a.Session, "operation": "sync", "issuedAt": now, "expires": now.Add(10 * time.Second), "path": store.Object{}, "body": store.Object{}}
		change(r)
		raw, err := json.Marshal(r)
		check(t, err)
		return id, raw
	}
	send := func(subject string, change func(store.Object)) (runtime.Reply, []byte) {
		t.Helper()
		id, raw := envelope(change)
		sub, err := nc.SubscribeSync(a.Reply(id))
		check(t, err)
		defer sub.Unsubscribe()
		check(t, nc.Publish(subject, raw))
		msg, err := sub.NextMsg(5 * time.Second)
		check(t, err)
		var reply runtime.Reply
		check(t, json.Unmarshal(msg.Data, &reply))
		if reply.RequestID != id || reply.ServerTime.IsZero() {
			t.Fatal(reply)
		}
		return reply, raw
	}
	code = ""
	status := func(change func(store.Object)) int {
		t.Helper()
		reply, _ := send(a.RPC("sync"), change)
		var e runtime.Error
		_ = json.Unmarshal(reply.Body, &e)
		code = e.Code
		return reply.Status
	}
	reply, raw := send(a.RPC("sync"), func(store.Object) {})
	if digest, _ := runtime.Digest(raw); reply.Status != 200 || reply.RequestDigest != digest || !strings.HasPrefix(digest, "sha256:") {
		t.Fatal("reply does not prove its request: ", reply)
	}
	for field, value := range map[string]any{"tenant": "other", "namespace": "other", "worker": "echo", "instance": "pod-b", "session": "sother", "operation": "drain"} {
		if status(func(r store.Object) { r[field] = value }) != 403 || code != "ACCESS_DENIED" {
			t.Fatal("body named another ", field, ": ", code)
		}
	}
	if status(func(r store.Object) { r["session"] = nil }) != 403 {
		t.Fatal("session omitted: ", code)
	}
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		issued, expires time.Time
		status          int
		code            string
	}{
		"expired":     {now.Add(-20 * time.Second), now.Add(-5 * time.Second), 408, "REQUEST_EXPIRED"},
		"early":       {now.Add(10 * time.Second), now.Add(20 * time.Second), 408, "REQUEST_NOT_YET_VALID"},
		"long":        {now, now.Add(16 * time.Second), 422, "INVALID_SCHEMA"},
		"backwards":   {now, now.Add(-time.Second), 422, "INVALID_SCHEMA"},
		"within skew": {now.Add(time.Second), now.Add(11 * time.Second), 200, ""},
	} {
		if got := status(func(r store.Object) { r["issuedAt"], r["expires"] = tc.issued, tc.expires }); got != tc.status || code != tc.code {
			t.Fatal(name, ": ", got, code)
		}
	}
	for name, change := range map[string]func(store.Object){
		"unknown property": func(r store.Object) { r["actor"] = "operator" },
		"protocol":         func(r store.Object) { r["protocol"] = 2 },
		"no path":          func(r store.Object) { delete(r, "path") },
		"body":             func(r store.Object) { r["body"] = []any{} },
		"unknown in body":  func(r store.Object) { r["body"] = store.Object{"pool": "echo"} },
	} {
		if status(change) != 422 || code != "INVALID_SCHEMA" {
			t.Fatal(name, ": ", code)
		}
	}

	// The answer goes to the reply subject of the sender's own address. A
	// reply subject named by the message gets nothing.
	inbox, err := nc.SubscribeSync("stolen.reply")
	check(t, err)
	id, raw := envelope(func(store.Object) {})
	own, err := nc.SubscribeSync(a.Reply(id))
	check(t, err)
	check(t, nc.PublishMsg(&nats.Msg{Subject: a.RPC("sync"), Reply: "stolen.reply", Data: raw}))
	if _, err = own.NextMsg(5 * time.Second); err != nil {
		t.Fatal("no answer on the computed subject: ", err)
	}
	if _, err = inbox.NextMsg(300 * time.Millisecond); !errors.Is(err, nats.ErrTimeout) {
		t.Fatal("answered on a subject that the message named")
	}
	// A request on the subject of another instance is answered there, and
	// its body cannot borrow this session.
	other := a
	other.Instance = "pod-b"
	id, raw = envelope(func(store.Object) {})
	elsewhere, err := nc.SubscribeSync(other.Reply(id))
	check(t, err)
	check(t, nc.Publish(other.RPC("sync"), raw))
	msg, err := elsewhere.NextMsg(5 * time.Second)
	check(t, err)
	check(t, json.Unmarshal(msg.Data, &reply))
	if reply.Status != 403 {
		t.Fatal("body borrowed another subject's identity: ", reply.Status)
	}

	// A desired-state hint reaches the pool's subject and names no state.
	hints, err := nc.SubscribeSync(runtime.Hint(a.Tenant, a.Namespace, "length"))
	check(t, err)
	check(t, nc.Flush())
	check(t, s.Hint("length", 7))
	hint, err := hints.NextMsg(5 * time.Second)
	check(t, err)
	if string(hint.Data) != `{"generation":7}` || !errors.Is(s.Hint("unknown", 1), store.ErrDenied) {
		t.Fatal("hint: ", string(hint.Data))
	}
}

// A pause is in force once it is recorded: it waits for every claim that
// read the earlier state, so none of them commits after it.
func TestPauseWaitsForClaims(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	tx, err := b.DB.Pool.Begin(l.ctx)
	check(t, err)
	defer tx.Rollback(context.Background())
	// What a claim holds from its first statement to its commit.
	_, err = tx.Exec(l.ctx, "SELECT pg_advisory_xact_lock_shared(hashtextextended($1,1))", b.Service.Tenant+"/lab/runtime/echo")
	check(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := b.DB.SetRuntime(l.ctx, l.operator(), rand.Text(), store.RuntimeChange{Pool: "echo", State: "PAUSED", Reason: "test"})
		done <- err
	}()
	select {
	case err = <-done:
		t.Fatal("pause recorded while a claim was in flight: ", err)
	case <-time.After(500 * time.Millisecond):
	}
	// A pause of another pool does not wait.
	l.set(store.RuntimeChange{Pool: "length", State: "PAUSED", Reason: "test"})
	check(t, tx.Commit(l.ctx))
	select {
	case err = <-done:
		check(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("pause still waiting after the claim ended")
	}
	if testSQL(t, b, "SELECT count(*) FROM wf.runtime_desired WHERE pool='echo' AND instance='' AND state='PAUSED' AND generation=1") != 1 {
		t.Fatal("pause not recorded")
	}
	l.set(store.RuntimeChange{Pool: "echo", State: "ACTIVE", Reason: "test"})

	// The other way round: a claim that arrives while a pause is being
	// recorded waits for it, and then reads the state it left.
	l.start()
	echo := l.next("echo")
	tx, err = b.DB.Pool.Begin(l.ctx)
	check(t, err)
	defer tx.Rollback(context.Background())
	_, err = tx.Exec(l.ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,1))", b.Service.Tenant+"/lab/runtime/echo")
	check(t, err)
	go func() {
		_, err := b.DB.Claim(l.ctx, b.Workers["echo"], rand.Text(), echo.TaskID, echo.DispatchID)
		done <- err
	}()
	select {
	case err = <-done:
		t.Fatal("claim decided while a pause was being recorded: ", err)
	case <-time.After(500 * time.Millisecond):
	}
	check(t, tx.Commit(l.ctx))
	select {
	case err = <-done:
		check(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("claim still waiting after the pause ended")
	}
}

// A Runtime instance that restarts takes over the attempt that its previous
// session claimed, with a new lease term. Nobody else does, and nothing is
// taken over from a session that is open or from a lease that has ended.
func TestRuntimeTakeover(t *testing.T) {
	l := newRuntimeLab(t)
	b := l.b
	l.service()
	l.start()
	length, echo := l.next("length"), l.next("echo")
	count := func(query string, args ...any) int {
		t.Helper()
		return testSQL(t, b, "SELECT count(*) FROM wf."+query, args...)
	}
	register := func(pool, instance string, slots int) runtime.Client {
		t.Helper()
		c, _, code := l.client(pool, instance, "embedded", slots)
		if code != "" {
			t.Fatal("register: ", code)
		}
		return c
	}
	first, peer := register("length", "pod-a", 2), register("length", "pod-b", 2)
	lease, code := l.claim(first, key(), length.TaskID, length.DispatchID)
	if code != "" || lease.Epoch != 1 {
		t.Fatal("claim: ", code, lease)
	}
	// While its session is open, the attempt is not handed out again: not
	// to another instance, and not to the same session under another key.
	for who, c := range map[string]runtime.Client{"another instance": peer, "the open session": first} {
		if _, code = l.claim(c, key(), length.TaskID, length.DispatchID); code != "STALE_LEASE" {
			t.Fatal("running task claimed by ", who, ": ", code)
		}
	}
	// The lease has 20 seconds left when the instance restarts.
	if count("attempts WHERE id=$1 AND epoch=1", lease.Attempt) != 1 ||
		testSQL(t, b, "WITH cut AS (UPDATE wf.attempts SET expires_at=clock_timestamp()+interval '20 seconds' WHERE id=$1 RETURNING 1) SELECT count(*) FROM cut", lease.Attempt) != 1 {
		t.Fatal("no attempt to shorten")
	}
	second := register("length", "pod-a", 1)
	if count("runtime_session WHERE id=$1 AND closed_reason='replaced'", first.Address.Session) != 1 {
		t.Fatal("the restart left the earlier session open")
	}
	// Another instance still gets nothing, although the session is closed.
	if _, code = l.claim(peer, key(), length.TaskID, length.DispatchID); code != "STALE_LEASE" {
		t.Fatal("another instance took over: ", code)
	}
	if _, code = l.claim(second, key(), length.TaskID, "unknown"); code != "STALE_LEASE" {
		t.Fatal("took over under another dispatch: ", code)
	}
	id := key()
	took, code := l.claim(second, id, length.TaskID, length.DispatchID)
	if code != "" || took.Attempt != lease.Attempt || took.Epoch != 1 || time.Until(took.Expires) < 50*time.Second || time.Until(took.Expires) > 61*time.Second ||
		took.Expires.Sub(took.Deadline) != 15*time.Second {
		t.Fatal("takeover: ", code, took, lease)
	}
	again, code := l.claim(second, id, length.TaskID, length.DispatchID)
	if code != "" || again != took {
		t.Fatal("repeated takeover: ", code, again)
	}
	// One attempt, one hold, and the lease, the grant and the task's due
	// time agree on the new term.
	if count("attempts WHERE task_id=$1", length.TaskID) != 1 ||
		count("runtime_hold WHERE task_id=$1 AND epoch=1 AND session=$2", length.TaskID, second.Address.Session) != 1 || count("runtime_hold WHERE task_id=$1", length.TaskID) != 1 ||
		count("attempts a JOIN wf.grants g ON g.id=a.grant_id JOIN wf.tasks t ON t.id=a.task_id WHERE a.id=$1 AND g.expiry=a.expires_at AND t.due_at=a.expires_at AND a.expires_at>clock_timestamp()+interval '50 seconds'", lease.Attempt) != 1 {
		t.Fatal("the takeover left the lease in two minds")
	}
	// The new session renews. The earlier one is closed for good.
	if _, code = l.renew(second, key(), length.TaskID, lease.Attempt, 1); code != "" {
		t.Fatal("renewal after takeover: ", code)
	}
	if _, code = l.renew(first, key(), length.TaskID, lease.Attempt, 1); code != "SESSION_CLOSED" {
		t.Fatal("the closed session renewed: ", code)
	}
	// The attempt counts against the new session's one slot.
	l.start()
	more := l.next("length")
	if _, code = l.claim(second, key(), more.TaskID, more.DispatchID); code != "RUNTIME_FULL" {
		t.Fatal("claimed past the slots with a task taken over: ", code)
	}

	// A lease that has ended is not taken over. The kernel dispatches again.
	old := register("echo", "pod-a", 1)
	ended, code := l.claim(old, key(), echo.TaskID, echo.DispatchID)
	if code != "" {
		t.Fatal("claim: ", code)
	}
	if testSQL(t, b, "WITH cut AS (UPDATE wf.attempts SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1 RETURNING 1) SELECT count(*) FROM cut", ended.Attempt) != 1 {
		t.Fatal("no attempt to end")
	}
	restarted := register("echo", "pod-a", 1)
	if _, code = l.claim(restarted, key(), echo.TaskID, echo.DispatchID); code != "STALE_LEASE" {
		t.Fatal("took over a lease that had ended: ", code)
	}
	if count("runtime_hold WHERE task_id=$1 AND session=$2", echo.TaskID, old.Address.Session) != 1 {
		t.Fatal("the ended lease changed hands")
	}
}
