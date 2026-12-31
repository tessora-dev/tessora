package transport

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
)

// The operator's route for worker Runtimes: who may use it, what it stores,
// and that a pause, a disable and a drain set through it bind a Runtime that
// was never told, because the Controller applies them to its claims.
func TestOperatorRuntimes(t *testing.T) {
	l := operatorLab(t)
	ctx := t.Context()
	var hints []string
	l.api = OperatorHandler(l.db, l.scope, nil, func(pool string, generation int64) {
		hints = append(hints, fmt.Sprint(pool, "/", generation))
	})
	const route = "registry/runtimes"
	// post sends one request with a chosen idempotency key.
	post := func(user, key string, body obj, status int) obj {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+route, bytes.NewReader(b))
		if user != "" {
			r.Header.Set("Authorization", "Bearer "+l.sessions[user].Token)
		}
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		l.api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %v got %d want %d %s", user, body, w.Code, status, w.Body)
		}
		var out obj
		check(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out
	}
	list := func() map[string]obj {
		t.Helper()
		views := map[string]obj{}
		for _, v := range post("ops", rand.Text(), obj{"action": "list", "pool": "echo"}, 200)["runtimes"].([]any) {
			views[v.(obj)["instance"].(string)] = v.(obj)
		}
		return views
	}
	state := func(answer obj) string {
		t.Helper()
		return fmt.Sprint(answer["desired"].(obj)["state"], "/", answer["desired"].(obj)["generation"], "/", answer["desired"].(obj)["slots"])
	}

	// Only a member who is a workflow operator. A refusal is audited and
	// stores nothing.
	if got := list(); len(got) != 0 {
		t.Fatal("sessions before any Runtime registered: ", got)
	}
	pause := obj{"action": "pause", "pool": "echo", "instance": "pod-a", "reason": "node maintenance"}
	post("peter", rand.Text(), pause, 403)
	post("peter", rand.Text(), obj{"action": "list", "pool": "echo"}, 403)
	post("", rand.Text(), pause, 401)
	l.count("audit WHERE ns=$1 AND action='manageRuntimes' AND outcome='deny' AND actor='peter'", 2)
	l.count("runtime_change WHERE ns=$1", 0)
	post("ops", rand.Text(), obj{"action": "pause", "pool": "no-such-pool"}, 404)
	for name, bad := range map[string]obj{
		"unknown action":      {"action": "restart", "pool": "echo"},
		"no pool":             {"action": "pause"},
		"pool drain":          {"action": "drain", "pool": "echo"},
		"instance slots":      {"action": "slots", "pool": "echo", "instance": "pod-a", "slots": 1},
		"slots without count": {"action": "slots", "pool": "echo"},
		"no slots":            {"action": "slots", "pool": "echo", "slots": 0},
		"list of an instance": {"action": "list", "pool": "echo", "instance": "pod-a"},
		"instance name":       {"action": "pause", "pool": "echo", "instance": "Pod A"},
		"extra field":         {"action": "pause", "pool": "echo", "actor": "john"},
	} {
		if got := post("ops", rand.Text(), bad, 422); got["code"] != "INVALID_SCHEMA" {
			t.Fatal(name, got)
		}
	}
	l.count("runtime_change WHERE ns=$1", 0)

	// Two Runtimes of the pool, and one task for them.
	url := localNATS(t)
	var nc *nats.Conn
	var err error
	for range 100 {
		if nc, err = nats.Connect(url, nats.Timeout(time.Second)); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	check(t, err)
	t.Cleanup(nc.Close)
	workers := map[string]store.Principal{}
	for _, pool := range l.db.Pack.Pools() {
		workers[pool] = store.Principal{Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Actor: "worker-" + pool, Pool: pool}
	}
	_, err = RuntimeService{NC: nc, DB: l.db, Service: l.scope, Workers: workers}.Start(ctx)
	check(t, err)
	call := func(c runtime.Client, op string, path map[string]string, body, out any) string {
		t.Helper()
		id := key()
		for range 10 {
			err := c.Call(ctx, op, id, path, body, out)
			if errors.Is(err, runtime.ErrNoReply) {
				continue
			}
			if err != nil && runtime.Code(err) == "" {
				t.Fatal(op, ": ", err)
			}
			return runtime.Code(err)
		}
		t.Fatal(op, ": no reply")
		return ""
	}
	client := func(instance, mode string, slots int) runtime.Client {
		t.Helper()
		c := runtime.Client{NC: nc, Address: runtime.Address{Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Worker: "echo", Instance: instance}}
		var out registered
		if code := call(c, "register", nil, store.Object{"mode": mode, "version": "1.0.0", "slots": slots}, &out); code != "" {
			t.Fatal("register: ", code)
		}
		c.Address.Session = out.Session
		return c
	}
	a, b := client("pod-a", "sidecar", 2), client("pod-b", "embedded", 1)
	l.startFlow(undoChild, obj{"text": "held"})
	var task, dispatch string
	check(t, l.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND state='QUEUED' AND pool='echo'", l.scope.Namespace).Scan(&task, &dispatch))
	claim := func(c runtime.Client, out *claimed) string {
		t.Helper()
		return call(c, "claim", map[string]string{"task": task}, store.Object{"dispatch": dispatch}, out)
	}

	// A session that has reported nothing has no observed state.
	views := list()
	if len(views) != 2 || views["pod-a"]["mode"] != "sidecar" || views["pod-b"]["mode"] != "embedded" ||
		state(views["pod-a"]) != "ACTIVE/0/2" || state(views["pod-b"]) != "ACTIVE/0/1" ||
		views["pod-a"]["observed"] != "unknown" || views["pod-a"]["inHand"] != float64(0) || views["pod-a"]["session"] != a.Address.Session {
		t.Fatal("list: ", views)
	}
	report := store.Object{"sequence": 1, "state": "READY", "slots": 2, "tasks": []any{}, "observedAt": time.Now().UTC(), "version": "1.0.0"}
	if code := call(a, "observe", nil, report, nil); code != "" {
		t.Fatal("observe: ", code)
	}
	if views = list(); views["pod-a"]["observed"] != "READY" || views["pod-a"]["report"].(obj)["version"] != "1.0.0" || views["pod-b"]["observed"] != "unknown" {
		t.Fatal("observed: ", views)
	}

	// A pause of one instance. The change carries the member's identity and
	// a repeat of the request returns the first answer and stores nothing.
	id := rand.Text()
	first := post("ops", id, pause, 200)
	again := post("ops", id, pause, 200)
	if state(first) != "PAUSED/1/0" || state(again) != state(first) || first["instance"] != "pod-a" || !slices.Equal(hints, []string{"echo/1", "echo/1"}) {
		t.Fatal("pause: ", first, again, hints)
	}
	l.count("runtime_change WHERE ns=$1", 1)
	l.count("runtime_change WHERE ns=$1 AND pool='echo' AND generation=1 AND instance='pod-a' AND state='PAUSED' AND actor='ops' AND reason='node maintenance'", 1)
	l.count("audit WHERE ns=$1 AND action='manageRuntimes' AND outcome='allow' AND actor='ops'", 5)
	// The same key with another request is refused, and changes nothing.
	post("ops", id, obj{"action": "disable", "pool": "echo"}, 409)
	l.count("runtime_change WHERE ns=$1", 1)

	// The Runtime was not told, and its claim is refused all the same. The
	// other instance of the pool still works.
	var lease claimed
	if code := claim(a, nil); code != "RUNTIME_PAUSED" {
		t.Fatal("claim of a paused instance: ", code)
	}
	if code := claim(b, &lease); code != "" || lease.Attempt == "" {
		t.Fatal("claim of the other instance: ", code)
	}
	if views = list(); state(views["pod-a"]) != "PAUSED/1/2" || state(views["pod-b"]) != "ACTIVE/1/1" || views["pod-b"]["inHand"] != float64(1) || views["pod-a"]["inHand"] != float64(0) {
		t.Fatal("after the pause: ", views)
	}
	renew := func() string {
		t.Helper()
		return call(b, "renew", map[string]string{"task": task}, store.Object{"attemptId": lease.Attempt, "epoch": lease.Epoch}, nil)
	}

	// A paused pool lets work in hand finish. A disabled pool does not, and
	// a resume lifts both.
	if got := post("ops", rand.Text(), obj{"action": "pause", "pool": "echo"}, 200); state(got) != "PAUSED/2/0" || got["instance"] != "" {
		t.Fatal("pool pause: ", got)
	}
	if code := renew(); code != "" {
		t.Fatal("renewal in a paused pool: ", code)
	}
	// The slot limit is a setting of the pool and leaves its state alone.
	if got := post("ops", rand.Text(), obj{"action": "slots", "pool": "echo", "slots": 1}, 200); state(got) != "PAUSED/3/1" {
		t.Fatal("slots: ", got)
	}
	if views = list(); state(views["pod-a"]) != "PAUSED/3/1" || state(views["pod-b"]) != "PAUSED/3/1" {
		t.Fatal("after the slot limit: ", views)
	}
	if got := post("ops", rand.Text(), obj{"action": "disable", "pool": "echo"}, 200); state(got) != "DISABLED/4/1" {
		t.Fatal("disable: ", got)
	}
	if code := renew(); code != "RUNTIME_DISABLED" {
		t.Fatal("renewal in a disabled pool: ", code)
	}
	if got := post("ops", rand.Text(), obj{"action": "resume", "pool": "echo"}, 200); state(got) != "ACTIVE/5/1" {
		t.Fatal("resume: ", got)
	}
	if code := renew(); code != "" {
		t.Fatal("renewal after the resume: ", code)
	}
	// The instance's own pause outlives the pool's resume.
	if views = list(); state(views["pod-a"]) != "PAUSED/5/1" || state(views["pod-b"]) != "ACTIVE/5/1" {
		t.Fatal("after the resume: ", views)
	}

	// A drain gives the instance's open session a cutoff, and the session
	// learns of it at its next word.
	if got := post("ops", rand.Text(), obj{"action": "drain", "pool": "echo", "instance": "pod-b"}, 200); state(got) != "DRAINING/6/1" {
		t.Fatal("drain: ", got)
	}
	var synced struct{ Desired store.Desired }
	if code := call(b, "sync", nil, nil, &synced); code != "" || synced.Desired.State != "DRAINING" || synced.Desired.Generation != 6 {
		t.Fatal("sync of a draining session: ", code, synced)
	}
	views = list()
	cutoff, err := time.Parse(time.RFC3339Nano, fmt.Sprint(views["pod-b"]["drainCutoff"]))
	if err != nil || state(views["pod-b"]) != "DRAINING/6/1" || time.Until(cutoff) > store.DrainTime || time.Until(cutoff) < store.DrainTime-30*time.Second || views["pod-a"]["drainCutoff"] != nil {
		t.Fatal("drain cutoff: ", views, err)
	}
	if !slices.Equal(hints, []string{"echo/1", "echo/1", "echo/2", "echo/3", "echo/4", "echo/5", "echo/6"}) {
		t.Fatal("hints: ", hints)
	}

	// A session that has gone silent is unknown, whatever it last reported.
	l.exec("UPDATE wf.runtime_session SET seen_at=seen_at-interval '46 seconds' WHERE ns=$1 AND instance='pod-a'")
	if views = list(); views["pod-a"]["observed"] != "unknown" || views["pod-a"]["report"].(obj)["state"] != "READY" {
		t.Fatal("silent session: ", views["pod-a"])
	}

	// Another namespace's operator sees none of it.
	other := operatorLab(t)
	other.api = OperatorHandler(other.db, other.scope, nil, nil)
	if got := other.call("ops", route, obj{"action": "list", "pool": "echo"}, 200)["runtimes"].([]any); len(got) != 0 {
		t.Fatal("another namespace's sessions listed: ", got)
	}
	other.count("runtime_change WHERE ns=$1", 0)

	// An expired member session changes nothing.
	l.now = l.now.Add(5 * time.Hour)
	post("ops", rand.Text(), obj{"action": "resume", "pool": "echo", "instance": "pod-a"}, 401)
	l.count("runtime_change WHERE ns=$1", 6)
}
