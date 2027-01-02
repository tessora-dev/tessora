// Package core is the gate of phase 3a on a composition that links neither
// module of ADR 008. Nothing in this directory may import internal/bpm or
// internal/ai, test files included: tests/check_architecture.py fails
// otherwise. The store below has what a binary gets from internal/store
// alone.
package core

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/transport"
	"example.com/tessora/tests/layers"
)

type obj = map[string]any

type lab struct {
	t        *testing.T
	db       store.Store
	admin    *pgxpool.Pool
	scope    store.Principal
	now      time.Time
	sessions map[string]store.Session
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// open makes a scope with three members: bob starts runs, ops has the
// operator role, and peter has neither.
func open(t *testing.T) *lab {
	t.Helper()
	if os.Getenv("TESSORA_TEST_DATABASE") == "" {
		t.Skip("requires tests/integration.sh")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, err)
	t.Cleanup(pool.Close)
	admin, err := pgxpool.New(ctx, os.Getenv("TESSORA_TEST_ADMIN"))
	check(t, err)
	t.Cleanup(admin.Close)
	l := &lab{t: t, admin: admin, scope: store.Principal{Tenant: "acme", Namespace: "n" + strings.ToLower(rand.Text()), Actor: "kernel"}, now: time.Now().UTC().Truncate(time.Second), sessions: map[string]store.Session{}}
	pack, err := procurementpack.New()
	check(t, err)
	l.db = store.Store{Pack: pack, Pool: pool, ID: rand.Text, Now: func() time.Time { return l.now }, WorkflowRecovery: true}
	for name, role := range map[string]string{"bob": "manager", "ops": "workflow-operator", "peter": "buyer"} {
		l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,$2,'https://test.invalid',$2,$3,'sales')", name, role)
		s, err := l.db.NewSession(ctx, l.scope, "https://test.invalid", name, l.now.Add(time.Hour))
		check(t, err)
		l.sessions[name] = s
	}
	return l
}

func (l *lab) exec(sql string, args ...any) {
	l.t.Helper()
	_, err := l.admin.Exec(l.t.Context(), sql, append([]any{l.scope.Namespace}, args...)...)
	check(l.t, err)
}

func (l *lab) count(query string, want int, args ...any) {
	l.t.Helper()
	var n int
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT count(*) FROM wf."+query, append([]any{l.scope.Namespace}, args...)...).Scan(&n))
	if n != want {
		l.t.Fatalf("%s got %d want %d", query, n, want)
	}
}

// start publishes a flow and starts one run of it as bob.
func (l *lab) start(header, nodes string, input obj) store.Run {
	l.t.Helper()
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: gate\nversion: 1.0.0\nnamespace: '" + l.scope.Namespace + "'\nstart: first\n" + header + "nodes:\n" + nodes)
	plan, err := l.db.Pack.Compile(src)
	check(l.t, err)
	rel, err := l.db.Publish(l.t.Context(), l.scope, rand.Text(), src, plan.LockDigest())
	check(l.t, err)
	owner := l.scope
	owner.Actor = "bob"
	r, err := l.db.Start(l.t.Context(), owner, rand.Text(), rel.ID, rand.Text(), input)
	check(l.t, err)
	return r
}

// call sends one request with a bearer token and returns the status and body.
func (l *lab) call(api http.Handler, method, path, token string, body any, want int) obj {
	l.t.Helper()
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, "/v1/namespaces/"+l.scope.Namespace+"/"+path, bytes.NewReader(payload))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Idempotency-Key", rand.Text())
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != want {
		l.t.Fatalf("%s %s got %d want %d %s", method, path, w.Code, want, w.Body)
	}
	var out obj
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func (l *lab) status(run string) string {
	l.t.Helper()
	r, err := l.db.Get(l.t.Context(), l.scope, run)
	check(l.t, err)
	return r.Status
}

// failed starts a run of one task and reports that task as failed, which
// opens an incident with no compensation registered.
func (l *lab) failed() string {
	l.t.Helper()
	ctx := l.t.Context()
	run := l.start("", `- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`, obj{"text": "sample"})
	worker := l.scope
	worker.Actor, worker.Pool = "worker", "echo"
	var f store.Result
	check(l.t, l.admin.QueryRow(ctx, "SELECT run_id,id,dispatch_id FROM wf.tasks WHERE ns=$1 AND run_id=$2 AND state='QUEUED' AND pool='echo'", l.scope.Namespace, run.ID).Scan(&f.Run, &f.Task, &f.Dispatch))
	lease, err := l.db.Claim(ctx, worker, rand.Text(), f.Task, f.Dispatch)
	check(l.t, err)
	f.Epoch, f.Attempt, f.Status, f.Payload = lease.Epoch, lease.Attempt, "failure", obj{}
	check(l.t, l.db.Apply(ctx, worker, rand.Text(), f))
	if got := l.status(run.ID); got != "INCIDENT" {
		l.t.Fatal(got)
	}
	return run.ID
}

// closing is the command with which one operator closes the run's incident.
func (l *lab) closing(api http.Handler, run string) obj {
	l.t.Helper()
	status := l.call(api, "POST", "registry/runs/"+run+"/recovery", l.sessions["ops"].Token, obj{"action": "status"}, 200)
	if status["status"] != "INCIDENT" || status["closeTarget"] == nil {
		l.t.Fatal(status)
	}
	return obj{"action": "close", "target": status["closeTarget"], "revision": status["revision"], "reason": "unrecoverable", "reference": "OPS-7"}
}

// A run whose wait is answered by an outside system completes. No case
// exists in the scope, and the answer comes through the one reply entry.
func TestOutsideAnswer(t *testing.T) {
	l := open(t)
	system := l.scope
	system.Actor, system.Role = "svc-ticket-system", "ticket-system"
	api := transport.Replies(l.db, map[string]store.Principal{"ticket": system}, http.NotFoundHandler())
	run := l.start("control:\n  version: 1\n  vars: {}\ndata:\n  text: {type: string, minLength: 1}\n", `- id: first
  kind: wait
  deadline: PT1H
  reply:
    roles: {ticket-system: [approved, rejected]}
    output: {ticket: string}
  edges: {approved: done, rejected: stop, timeout: stop}
- {id: done, kind: end, outcome: COMPLETED, bind: {ticket: $nodes.first.output.ticket}, edges: {}}
- {id: stop, kind: end, outcome: REJECTED, bind: {ticket: $input.text}, edges: {}}
`, obj{"text": "hello"})
	if run.Status != "WAITING" {
		t.Fatal(run)
	}
	events, err := l.db.History(t.Context(), l.scope, run.ID)
	check(t, err)
	visit := ""
	for _, e := range events {
		if e.Type == "WAIT_OPENED" {
			visit, _ = e.Data["visit"].(string)
		}
	}
	answer := obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-1"}}
	l.call(api, "POST", "executions/"+run.ID+"/replies", "unknown", answer, 401)
	l.call(api, "POST", "executions/"+run.ID+"/replies", "ticket", answer, 202)
	if got := l.status(run.ID); got != "COMPLETED" {
		t.Fatal(got)
	}
	l.count("case_record WHERE ns=$1", 0)
	l.count("history WHERE ns=$1 AND run_id=$2 AND event_type='WAIT_REPLIED' AND actor='svc-ticket-system'", 1, run.ID)
}

// A flow with a human node is refused, because no handler is registered
// for it: the run stops with an incident at that node and no task is
// opened. None of the approval operations is mounted either. The pair of
// this check, the same flow accepted with the module, is
// TestLayersHumanPair in internal/transport.
func TestHumanRefused(t *testing.T) {
	l := open(t)
	if l.db.Waits != nil || l.db.Operations != nil || l.db.Cases != nil || l.db.Incidents != nil {
		t.Fatal("a module is registered")
	}
	run := l.start("", layers.HumanFlow, obj{"amount": "50000", "currency": "TWD"})
	if run.Status != "INCIDENT" {
		t.Fatal(run)
	}
	l.count("history WHERE ns=$1 AND run_id=$2 AND event_type='INCIDENT_OPENED' AND payload->>'code'='INVALID_SCHEMA'", 1, run.ID)
	l.count("human_task WHERE ns=$1", 0)
	api := transport.AccessHandler(l.db, l.scope, nil)
	for _, route := range []string{"GET human-tasks", "POST human-tasks/one/decisions", "POST registry/incidents", "POST registry/effects"} {
		method, path, _ := strings.Cut(route, " ")
		l.call(api, method, path, l.sessions["ops"].Token, nil, 404)
	}
}

// One operator closes an incident as failed: the scope has no policy row,
// the run has no proposal and no compensation is outstanding. The event
// records the actor and the reason.
func TestOperatorCloses(t *testing.T) {
	l := open(t)
	// The operators' surface of a deployed cell, as cmd/control mounts it.
	api := transport.OperatorHandler(l.db, l.scope, nil, nil)
	run := l.failed()
	body := l.closing(api, run)
	path := "registry/runs/" + run + "/recovery"
	l.call(api, "POST", path, l.sessions["peter"].Token, body, 403)
	l.count("incident_policy WHERE ns=$1", 0)
	l.count("history WHERE ns=$1 AND run_id=$2 AND event_type='INCIDENT_REVIEW_PROPOSED'", 0, run)
	l.count("history WHERE ns=$1 AND run_id=$2 AND event_type IN ('COMPENSATION_REGISTERED','COMPENSATION_CARRIED')", 0, run)
	if got := l.call(api, "POST", path, l.sessions["ops"].Token, body, 200); got["status"] != "FAILED" {
		t.Fatal(got)
	}
	if got := l.status(run); got != "FAILED" {
		t.Fatal(got)
	}
	l.count("history WHERE ns=$1 AND run_id=$2 AND event_type='INCIDENT_CLOSED_FAILED' AND actor='ops' AND payload->>'actor'='ops' AND payload->>'reason'='unrecoverable' AND payload->>'reference'='OPS-7'", 1, run)
}

// In a scope that requires two people, one person cannot close, although
// this process has no key and links no review.
func TestProtectedScope(t *testing.T) {
	l := open(t)
	api := transport.OperatorHandler(l.db, l.scope, nil, nil)
	run := l.failed()
	body := l.closing(api, run)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	l.exec("INSERT INTO wf.incident_policy(tenant,ns,public_key) VALUES('acme',$1,$2)", hex.EncodeToString(pub))
	l.call(api, "POST", "registry/runs/"+run+"/recovery", l.sessions["ops"].Token, body, 403)
	if got := l.status(run); got != "INCIDENT" {
		t.Fatal(got)
	}
	l.count("history WHERE ns=$1 AND run_id=$2 AND event_type='INCIDENT_CLOSED_FAILED'", 0, run)
}
