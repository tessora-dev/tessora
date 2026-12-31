package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/runtime"
	"example.com/tessora/internal/store"
	sdk "example.com/tessora/sdk/go"
	"example.com/tessora/sdk/go/pack"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func dataLab(t *testing.T) (*lab, pack.Task) {
	l := operatorLab(t)
	record, e := pack.Port(pack.Shape{Type: "object", Properties: map[string]pack.Shape{"label": {Type: "string", MinLength: 1}, "bytes": {Type: "integer"}}})
	check(t, e)
	task := pack.Task{Uses: "sample.inspect@1.0.0", Effect: "pure", Inputs: pack.Ports{"file": "artifact", "label": "string", "enabled": "boolean"}, Outputs: pack.Ports{"record": record}}
	b, e := (pack.Bundle{API: pack.Version, Editions: []pack.Edition{{Identity: pack.Identity{ID: "sample", Version: "1.0.0", Title: "Sample"}, Tasks: []pack.Task{task}}}}).Encode()
	check(t, e)
	c, e := domainpack.FromBundle(b, pack.Pin(b))
	check(t, e)
	l.db.Pack, e = c.Load("sample")
	check(t, e)
	l.db.PackCatalog = c
	check(t, l.db.AdoptPack(t.Context(), l.scope))
	l.api = AccessHandler(l.db, l.scope, nil)
	return l, task
}

const dataNodes = `data:
  file: {type: artifact}
  user:
    type: object
    properties:
      label: {type: string, minLength: 1}
      enabled: {type: boolean, default: false}
nodes:
- {id: first, kind: task, uses: sample.inspect@1.0.0, bind: {file: $input.file, label: $input.user.label, enabled: $input.user.enabled}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {size: $nodes.first.output.record.bytes, label: $nodes.first.output.record.label}}
`

func (l *lab) dataRelease(version, nodes string) store.Release {
	l.t.Helper()
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: flow\nversion: " + version + "\nnamespace: '" + l.scope.Namespace + "'\nstart: first\n" + nodes)
	plan, e := l.db.Pack.Compile(src)
	check(l.t, e)
	rel, e := l.db.Publish(l.t.Context(), l.scope, rand.Text(), src, plan.LockDigest())
	check(l.t, e)
	return rel
}
func dataInput(meta obj) obj { return obj{"file": meta, "user": obj{"label": "sample"}} }

func TestDataflowLease(t *testing.T) {
	l, task := dataLab(t)
	ctx := t.Context()
	payload := bytes.Repeat([]byte{0x7f, 0, 1, 255}, 40000)
	key := rand.Text()
	meta, e := l.db.PutFlowObject(ctx, l.scope, key, "application/octet-stream", payload)
	check(t, e)
	replay, e := l.db.PutFlowObject(ctx, l.scope, key, "application/octet-stream", payload)
	check(t, e)
	if meta["id"] != replay["id"] {
		t.Fatal("upload duplicate")
	}
	if _, e = l.db.PutFlowObject(ctx, l.scope, key, "text/plain", []byte("another")); !errors.Is(e, store.ErrReused) {
		t.Fatal(e)
	}
	rel := l.dataRelease("1.0.0", dataNodes)
	other := l.scope
	other.Actor = "another"
	start := func(p store.Principal, m obj) (store.Run, error) {
		return l.db.Start(ctx, p, rand.Text(), rel.ID, "work", dataInput(m))
	}
	if _, e = start(other, meta); !errors.Is(e, store.ErrHidden) {
		t.Fatal("wrong owner")
	}
	for k, v := range (obj{"id": rand.Text(), "sha256": strings.Repeat("0", 64), "size": float64(13), "media": "application/json"}) {
		altered := maps.Clone(meta)
		altered[k] = v
		if _, e = start(l.scope, altered); e == nil {
			t.Fatal(k)
		}
	}
	l.count("runs WHERE ns=$1", 0)
	run, e := start(l.scope, meta)
	check(t, e)
	w := l.scope
	w.Pool = task.Pool()
	w.Actor = "reader"
	// The read belongs to the Runtime session that claimed the attempt.
	opened, e := l.db.RegisterRuntime(ctx, w, rand.Text(), store.RuntimeRegistration{Instance: "pod-a", Mode: "sidecar", Version: "1.0.0", Slots: 1}, false)
	check(t, e)
	session := store.RuntimeRef{Instance: "pod-a", Session: opened.Session}
	claim := func() (string, string, store.Lease) {
		var id, d string
		check(t, l.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND state='QUEUED'", w.Namespace).Scan(&id, &d))
		lease, e := l.db.RuntimeClaim(ctx, w, session, rand.Text(), id, d)
		check(t, e)
		return id, d, lease
	}
	id, d, lease := claim()
	read := func(p store.Principal, port string, epoch int) error {
		got, e := l.db.RuntimeInput(ctx, p, session, id, lease.Attempt, epoch, port, 0)
		if e == nil && !bytes.Equal(got, payload) {
			t.Fatal("wrong payload")
		}
		return e
	}
	check(t, read(w, "file", lease.Epoch))
	for _, mode := range []string{"worker", "pool", "tenant", "namespace", "port", "epoch"} {
		p := w
		port := "file"
		epoch := lease.Epoch
		switch mode {
		case "worker":
			p.Actor = "other"
		case "pool":
			p.Pool = "echo"
		case "tenant":
			p.Tenant = "other"
		case "namespace":
			p.Namespace = "other"
		case "port":
			port = "label"
		case "epoch":
			epoch++
		}
		if read(p, port, epoch) == nil {
			t.Fatal(mode)
		}
	}
	_, e = l.db.Renew(ctx, w, rand.Text(), id, lease.Attempt, lease.Epoch)
	check(t, e)
	check(t, read(w, "file", lease.Epoch))
	oldAttempt := lease.Attempt
	fail := store.Result{Run: run.ID, Task: id, Attempt: lease.Attempt, Epoch: lease.Epoch, Dispatch: d, Status: "failure", Payload: obj{}}
	check(t, l.db.Apply(ctx, w, rand.Text(), fail))
	if read(w, "file", lease.Epoch) == nil {
		t.Fatal("late read")
	}
	view := l.segmentStatus(run.ID)
	path := "registry/runs/" + run.ID + "/recovery"
	next := l.call("ops", path, obj{"action": "retry", "reason": "transient_failure", "revision": view["revision"], "target": id, "reference": "OPS-24"}, 200)
	if next["next"] == nil {
		t.Fatal(next)
	}
	id, _, lease = claim()
	if _, err := l.db.RuntimeInput(ctx, w, session, id, oldAttempt, lease.Epoch, "file", 0); !errors.Is(err, store.ErrStale) {
		t.Fatal("attempt", err)
	}
	check(t, read(w, "file", lease.Epoch))
	l.count("flow_pin WHERE ns=$1", 2)
	l.count("tasks t JOIN wf.visits v ON (t.tenant,t.ns,t.run_id,t.visit_id)=(v.tenant,v.ns,v.run_id,v.id) WHERE t.ns=$1 AND v.binding->'Input'->>'enabled'='false'", 2)
	l.exec("UPDATE wf.flow_object SET payload='x', digest=encode(sha256('x'::bytea),'hex') WHERE ns=$1")
	if !errors.Is(read(w, "file", lease.Epoch), store.ErrEvidence) {
		t.Fatal("tamper")
	}
	l.exec("UPDATE wf.grants SET revoked_at=now() WHERE ns=$1")
	if err := read(w, "file", lease.Epoch); err == nil || errors.Is(err, store.ErrEvidence) {
		t.Fatal("revoked grant", err)
	}
}

func TestDataflowWorker(t *testing.T) {
	l, task := dataLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	p := l.scope
	pool := task.Pool()
	token := rand.Text()
	worker := store.Principal{Tenant: p.Tenant, Namespace: p.Namespace, Actor: "reader", Pool: pool}
	sessions := map[string]store.Principal{token: worker, "owner": p}
	api := httptest.NewServer(FlowObjects(l.db, sessions, Handler(l.db, sessions)))
	defer api.Close()
	for _, v := range []struct {
		ns, actor    string
		size, status int
	}{{"other", "owner", 1, 404}, {p.Namespace, token, 1, 403}, {p.Namespace, "owner", 1<<20 + 1, 413}, {p.Namespace, "owner", 0, 422}} {
		req, e := http.NewRequestWithContext(ctx, "POST", api.URL+"/v1/namespaces/"+v.ns+"/flow-objects", strings.NewReader(strings.Repeat("x", v.size)))
		check(t, e)
		req.Header.Set("Authorization", "Bearer "+v.actor)
		req.Header.Set("Content-Type", "text/plain")
		req.Header.Set("Idempotency-Key", rand.Text())
		res, e := http.DefaultClient.Do(req)
		check(t, e)
		res.Body.Close()
		if res.StatusCode != v.status {
			t.Fatal(v.status, res.StatusCode)
		}
	}
	raw := []byte(`{"content":"` + strings.Repeat("x", 125000) + `"}`)
	req, e := http.NewRequestWithContext(ctx, "POST", api.URL+"/v1/namespaces/"+p.Namespace+"/flow-objects", bytes.NewReader(raw))
	check(t, e)
	req.Header.Set("Authorization", "Bearer owner")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", rand.Text())
	res, e := http.DefaultClient.Do(req)
	check(t, e)
	defer res.Body.Close()
	if res.StatusCode != 201 {
		t.Fatal(res.StatusCode)
	}
	var meta obj
	check(t, json.NewDecoder(res.Body).Decode(&meta))
	rel := l.dataRelease("1.0.0", dataNodes)
	_, e = l.db.Start(ctx, p, rand.Text(), rel.ID, "input", dataInput(meta))
	check(t, e)
	l.count("outbox WHERE ns=$1 AND octet_length(envelope::text)<65536 AND envelope->'input'->'file'->>'sha256' IS NOT NULL", 1)
	url := packBroker(t, t.TempDir(), pool, token)
	b := testBroker(t, p.Tenant, url)
	b.DB = l.db
	b.Service = p
	b.Workers = map[string]store.Principal{pool: worker}
	results, e := b.Setup(ctx)
	check(t, e)
	serveRuntime(t, b)
	nc, e := nats.Connect("nats://"+strings.Split(url, "@")[1], nats.UserInfo(pool, token), nats.CustomInboxPrefix("_INBOX."+pool))
	check(t, e)
	defer nc.Close()
	js, e := jetstream.New(nc)
	check(t, e)
	w, e := (sdk.Worker{API: api.URL, Session: token, Tenant: p.Tenant, Namespace: p.Namespace, JS: js, Capacity: &sdk.Capacity{Free: sdk.Resources{CPUMillis: 50, MemoryMiB: 32, Slots: 1}}}).WithTask(task, func(c context.Context, v obj) (obj, error) {
		data, err := sdk.ReadInput(c, "file")
		if err != nil || !bytes.Equal(raw, data) || v["enabled"] != false {
			return nil, errors.New("invalid workflow input")
		}
		return obj{"record": obj{"label": v["label"], "bytes": len(data)}}, nil
	})
	check(t, e)
	check(t, b.Relay(ctx, nil))
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	msg, e := results.Next(jetstream.FetchMaxWait(9 * time.Second))
	check(t, e)
	check(t, b.Receive(ctx, msg))
	cancel()
	<-done
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'label'='sample' AND snapshot->'Summary'->>'size'='125014'", 1)
}

func TestDataflowMigration(t *testing.T) {
	l := cutLab(t)
	ctx := t.Context()
	in := l.caseInput()
	delete(in, "amount")
	delete(in, "currency")
	owner := l.scope
	owner.Actor = "bob"
	meta, e := l.db.PutFlowObject(ctx, owner, rand.Text(), "text/plain", bytes.Repeat([]byte("a"), 80000))
	check(t, e)
	in["file"] = meta
	flow := `data:
  caseId: {type: string, minLength: 1}
  revision: {type: integer}
  poId: {type: string, minLength: 1}
  file: {type: artifact}
  label: {type: string, default: sample, minLength: 1}
nodes:
` + strings.Replace(signalCut, "- {id: done, kind: end, outcome: COMPLETED, edges: {}}", `- {id: done, kind: task, uses: text.echo@1.0.0, bind: {text: $input.label}, edges: {ok: finish}}
- {id: finish, kind: end, outcome: COMPLETED, edges: {}, bind: {file: $input.file, result: $nodes.done.output.text}}`, 1)
	rel := l.dataRelease("1.0.0", flow)
	r, e := l.db.Start(ctx, owner, rand.Text(), rel.ID, "work", in)
	check(t, e)
	l.exec("UPDATE wf.flow_object SET created_at=now()-interval '2 days' WHERE ns=$1")
	if _, e = l.db.Start(ctx, owner, rand.Text(), rel.ID, "another", in); !errors.Is(e, store.ErrHidden) {
		t.Fatal(e)
	}
	view := l.segmentStatus(r.ID)
	path := "registry/runs/" + r.ID + "/recovery"
	bad := l.dataRelease("1.1.0", strings.Replace(flow, "default: sample", "default: changed", 1))
	cmd := obj{"action": "migrate", "reason": "version_upgrade", "target": view["pendingVisit"], "revision": view["revision"], "reference": "OPS-24", "release": bad.ID}
	l.call("ops", path, cmd, 409)
	cmd["release"] = l.dataRelease("1.2.0", strings.Replace(flow, "result:", "saved:", 1)).ID
	l.call("ops", path, cmd, 200)
	l.db.ContinueAfter = 4
	l.sendReceipt(in)
	p, f := l.claimEcho("")
	f.Payload = obj{"text": "sample"}
	check(t, l.db.Apply(ctx, p, rand.Text(), f))
	l.count("flow_pin WHERE ns=$1", 3)
	trace := l.chainTrace(r.ID, 200)
	tail := trace["latest"].(string)
	segments := trace["segments"].([]any)
	if segments[1].(obj)["action"] != "migrate" || segments[2].(obj)["action"] != "automatic" {
		t.Fatal(trace)
	}
	l.call("ops", "registry/runs/"+tail+"/recovery", retentionBody(trace, 0), 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 2)
	l.count("flow_pin p JOIN wf.flow_object f ON (p.tenant,p.ns,p.object_id)=(f.tenant,f.ns,f.id) WHERE p.ns=$1 AND octet_length(f.payload)=80000 AND encode(sha256(f.payload),'hex')=f.digest", 3)
	l.chainTrace(r.ID, 200)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 2)
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'saved'='sample' AND snapshot->'Summary'->'file'=snapshot->'Input'->'file'", 1)
}

// A worker reads the object of an input port through its Runtime. The
// Controller answers over NATS, in pieces, and only to the session that holds
// the attempt. Nothing here calls the control API.
func TestRuntimeInput(t *testing.T) {
	l, task := dataLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	p := l.scope
	pool := task.Pool()
	token := rand.Text()
	worker := store.Principal{Tenant: p.Tenant, Namespace: p.Namespace, Actor: "reader", Pool: pool}
	// Three pieces, and no piece is like another.
	payload := make([]byte, 600<<10)
	for i := range payload {
		payload[i] = byte(i ^ i>>8 ^ i>>16)
	}
	meta, e := l.db.PutFlowObject(ctx, p, rand.Text(), "application/octet-stream", payload)
	check(t, e)
	rel := l.dataRelease("1.0.0", dataNodes)
	url := packBroker(t, t.TempDir(), pool, token)
	b := testBroker(t, p.Tenant, url)
	b.DB = l.db
	b.Service = p
	b.Workers = map[string]store.Principal{pool: worker}
	_, e = b.Setup(ctx)
	check(t, e)
	serveRuntime(t, b)
	connect := func() *nats.Conn {
		nc, e := nats.Connect("nats://"+strings.Split(url, "@")[1], nats.UserInfo(pool, token), nats.CustomInboxPrefix("_INBOX."+pool))
		check(t, e)
		t.Cleanup(nc.Close)
		return nc
	}
	reads := func() int {
		var n int
		check(t, l.admin.QueryRow(ctx, "SELECT count(*) FROM wf.audit a WHERE a.ns=$1 AND a::text LIKE '%readFlowObject%'", p.Namespace).Scan(&n))
		return n
	}

	// A sidecar's worker reads the object from the local interface.
	_, e = l.db.Start(ctx, p, rand.Text(), rel.ID, "input", dataInput(meta))
	check(t, e)
	check(t, b.Relay(ctx, nil))
	nc := connect()
	js, e := jetstream.New(nc)
	check(t, e)
	rt, e := runtime.New(runtime.Options{NC: nc, JS: js, Tenant: p.Tenant, Namespace: p.Namespace, Pool: pool, Instance: "pod-a", Mode: "sidecar", Version: "1.0.0",
		Slots: 1, Tick: 50 * time.Millisecond, Deliver: 5 * time.Second})
	check(t, e)
	running, stop := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- rt.Run(running) }()
	local := httptest.NewServer(runtime.Local{Runtime: rt, Token: func() string { return "local" }}.Handler())
	defer local.Close()
	get := func(path, bearer string) (int, []byte) {
		t.Helper()
		req, e := http.NewRequestWithContext(ctx, "GET", local.URL+path, nil)
		check(t, e)
		req.Header.Set("Authorization", "Bearer "+bearer)
		res, e := http.DefaultClient.Do(req)
		check(t, e)
		defer res.Body.Close()
		raw, e := io.ReadAll(res.Body)
		check(t, e)
		return res.StatusCode, raw
	}
	for rt.State() != "active" && ctx.Err() == nil {
		time.Sleep(20 * time.Millisecond)
	}
	held, state := rt.Next(ctx, 20*time.Second)
	if held == nil {
		t.Fatal("no task, state ", state)
	}
	if d, _ := held.Input["file"].(map[string]any); d["sha256"] != meta["sha256"] || d["size"] != float64(len(payload)) || len(d) != 4 {
		t.Fatal("the task carries the descriptor and no bytes: ", held.Input["file"])
	}
	if status, _ := get("/v1/tasks/"+held.ID+"/inputs/file", "wrong"); status != 401 {
		t.Fatal("a read without the pod's token: ", status)
	}
	if status, got := get("/v1/tasks/"+held.ID+"/inputs/file", "local"); status != 200 || !bytes.Equal(got, payload) {
		t.Fatal("the object through the sidecar: ", status, len(got))
	}
	if reads() != 3 {
		t.Fatal("every piece is an audited read: ", reads())
	}
	for path, want := range map[string]string{"/v1/tasks/" + held.ID + "/inputs/user": "404 NO_OBJECT", "/v1/tasks/" + held.ID + "/inputs/absent": "404 NO_OBJECT", "/v1/tasks/unknown/inputs/file": "409 TASK_LOST"} {
		status, raw := get(path, "local")
		var out struct{ Code string }
		if json.Unmarshal(raw, &out) != nil || fmt.Sprint(status, " ", out.Code) != want {
			t.Fatal(path, ": ", status, string(raw))
		}
	}
	if _, e = rt.Complete(ctx, held.ID, map[string]any{"record": map[string]any{"label": "sample", "bytes": len(payload)}}); e != nil {
		t.Fatal(e)
	}
	if _, e = rt.Input(ctx, held.ID, "file"); !errors.Is(e, runtime.ErrTaskLost) {
		t.Fatal("a read after the result: ", e)
	}
	stop()
	<-stopped

	// The protocol itself, with two sessions of the pool. Both have the
	// pool's one broker identity.
	_, e = l.db.Start(ctx, p, rand.Text(), rel.ID, "input", dataInput(meta))
	check(t, e)
	var id, dispatch string
	check(t, l.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND state='QUEUED'", p.Namespace).Scan(&id, &dispatch))
	call := func(c runtime.Client, op string, path map[string]string, body, out any) string {
		t.Helper()
		request := key()
		for range 10 {
			err := c.Call(ctx, op, request, path, body, out)
			if errors.Is(err, runtime.ErrNoReply) {
				continue
			}
			if code := runtime.Code(err); err == nil || code != "" {
				return code
			}
			t.Fatal(op, ": ", err)
		}
		t.Fatal(op, ": no reply")
		return ""
	}
	session := func(instance string) runtime.Client {
		c := runtime.Client{NC: connect(), Address: runtime.Address{Tenant: p.Tenant, Namespace: p.Namespace, Worker: pool, Instance: instance}}
		var out registered
		if code := call(c, "register", nil, store.Object{"mode": "sidecar", "version": "1.0.0", "slots": 1}, &out); code != "" {
			t.Fatal("register: ", code)
		}
		c.Address.Session = out.Session
		return c
	}
	holder, other := session("pod-b"), session("pod-c")
	var lease claimed
	if code := call(holder, "claim", map[string]string{"task": id}, store.Object{"dispatch": dispatch}, &lease); code != "" {
		t.Fatal("claim: ", code)
	}
	type piece struct {
		Size, Offset int
		Data         []byte
	}
	read := func(c runtime.Client, path map[string]string, body store.Object) (piece, string) {
		t.Helper()
		var out piece
		code := call(c, "input", path, body, &out)
		return out, code
	}
	port := map[string]string{"task": id, "port": "file"}
	at := func(offset int) store.Object {
		return store.Object{"attemptId": lease.Attempt, "epoch": lease.Epoch, "offset": offset}
	}
	var got []byte
	for len(got) < len(payload) {
		out, code := read(holder, port, at(len(got)))
		if code != "" || out.Size != len(payload) || out.Offset != len(got) || len(out.Data) == 0 || len(out.Data) > runtime.InputPiece {
			t.Fatal("piece at ", len(got), ": ", code, out.Size, out.Offset, len(out.Data))
		}
		got = append(got, out.Data...)
	}
	if !bytes.Equal(got, payload) || reads() != 6 {
		t.Fatal("the object in pieces: ", len(got), reads())
	}
	for name, v := range map[string]struct {
		c    runtime.Client
		path map[string]string
		body store.Object
		code string
	}{
		"another session of the pool": {other, port, at(0), "STALE_LEASE"},
		"another attempt":             {holder, port, store.Object{"attemptId": "other", "epoch": lease.Epoch, "offset": 0}, "STALE_LEASE"},
		"another epoch":               {holder, port, store.Object{"attemptId": lease.Attempt, "epoch": lease.Epoch + 1, "offset": 0}, "STALE_LEASE"},
		"a port that is no object":    {holder, map[string]string{"task": id, "port": "user"}, at(0), "ACCESS_DENIED"},
		"an unknown port":             {holder, map[string]string{"task": id, "port": "absent"}, at(0), "ACCESS_DENIED"},
		"an unknown task":             {holder, map[string]string{"task": "absent", "port": "file"}, at(0), "HIDDEN_RESOURCE"},
		"past the end":                {holder, port, at(len(payload)), "INVALID_SCHEMA"},
		"before the start":            {holder, port, at(-1), "INVALID_SCHEMA"},
		"no offset":                   {holder, port, store.Object{"attemptId": lease.Attempt, "epoch": lease.Epoch}, "INVALID_SCHEMA"},
		"an object ID":                {holder, port, store.Object{"attemptId": lease.Attempt, "epoch": lease.Epoch, "offset": 0, "id": meta["id"]}, "INVALID_SCHEMA"},
		"no port":                     {holder, map[string]string{"task": id}, at(0), "INVALID_SCHEMA"},
		"one parameter too many":      {holder, map[string]string{"task": id, "port": "file", "object": "x"}, at(0), "INVALID_SCHEMA"},
	} {
		if out, code := read(v.c, v.path, v.body); code != v.code || out.Data != nil {
			t.Fatal(name, ": ", code)
		}
	}
	if reads() != 6 {
		t.Fatal("a refused read is not an allowed one: ", reads())
	}
	// Work in hand goes on while the pool is paused, and stops when the
	// pool is disabled.
	operator := store.Principal{Tenant: p.Tenant, Namespace: p.Namespace, Actor: "operator", Role: "workflow-operator"}
	for state, want := range map[string]string{"PAUSED": "", "DISABLED": "RUNTIME_DISABLED"} {
		_, e = l.db.SetRuntime(ctx, operator, rand.Text(), store.RuntimeChange{Pool: pool, State: state, Reason: "test"})
		check(t, e)
		if _, code := read(holder, port, at(0)); code != want {
			t.Fatal(state, ": ", code)
		}
	}
	// A session that was replaced reads nothing, though the attempt it
	// claimed is still the current one.
	_, e = l.db.SetRuntime(ctx, operator, rand.Text(), store.RuntimeChange{Pool: pool, State: "ACTIVE", Reason: "test"})
	check(t, e)
	if _, code := read(holder, port, at(0)); code != "" {
		t.Fatal("an active pool again: ", code)
	}
	session("pod-b")
	if _, code := read(holder, port, at(0)); code != "SESSION_CLOSED" {
		t.Fatal("a replaced session: ", code)
	}
}
