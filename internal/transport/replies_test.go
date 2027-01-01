package transport

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"example.com/tessora/internal/store"
	"example.com/tessora/internal/workload"
)

const replyWait = `- id: first
  kind: wait
  deadline: PT1H
  reply:
    roles: {ticket-system: [approved, rejected], auditor: [rejected]}
    output: {ticket: string, amount: integer}
  edges: {approved: second, rejected: stop, timeout: late}
- id: second
  kind: wait
  deadline: PT1H
  reply:
    roles: {ticket-system: [confirmed]}
    output: {}
  edges: {confirmed: done, timeout: late}
- {id: done, kind: end, outcome: COMPLETED, bind: {ticket: $nodes.first.output.ticket}, edges: {}}
- {id: stop, kind: end, outcome: REJECTED, bind: {ticket: $input.text}, edges: {}}
- {id: late, kind: end, outcome: FAILED, bind: {ticket: $input.text}, edges: {}}
`

// replyLab is a store with no module: no handler for a human task, no case
// and none of the module's operations. Three outside systems hold a session.
type replyLab struct {
	*lab
	core store.Store
	api  http.Handler
}

func newReplyLab(t *testing.T) replyLab {
	l := cutLab(t)
	core := l.db
	core.Operations, core.Waits, core.Cases = nil, nil, nil
	who := func(role string) store.Principal {
		p := l.scope
		p.Actor, p.Role = "svc-"+role, role
		return p
	}
	sessions := map[string]store.Principal{"ticket": who("ticket-system"), "audit": who("auditor"), "clerk": who("clerk")}
	return replyLab{l, core, Replies(core, sessions, Handler(core, map[string]store.Principal{"user": l.scope}))}
}

func (l replyLab) start() (store.Run, string) {
	l.t.Helper()
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: confirm\nversion: 1.0.0\nnamespace: '" + l.scope.Namespace +
		"'\nstart: first\ncontrol:\n  version: 1\n  vars: {}\ndata:\n  text: {type: string, minLength: 1}\nnodes:\n" + replyWait)
	plan, err := l.core.Pack.Compile(src)
	check(l.t, err)
	rel, err := l.core.Publish(l.t.Context(), l.scope, rand.Text(), src, plan.LockDigest())
	check(l.t, err)
	owner := l.scope
	owner.Actor = "bob"
	r, err := l.core.Start(l.t.Context(), owner, rand.Text(), rel.ID, rand.Text(), obj{"text": "hello"})
	check(l.t, err)
	return r, l.waiting(r.ID)
}

// waiting reads the visit that waits from the run's history, as an outside
// system would.
func (l replyLab) waiting(run string) string {
	l.t.Helper()
	events, err := l.core.History(l.t.Context(), l.scope, run)
	check(l.t, err)
	visit := ""
	for _, e := range events {
		if e.Type == "WAIT_OPENED" {
			visit, _ = e.Data["visit"].(string)
		}
	}
	if visit == "" {
		l.t.Fatal("no wait opened")
	}
	return visit
}

func (l replyLab) reply(token, run, key string, body any, status int) obj {
	l.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/executions/"+run+"/replies", bytes.NewReader(b))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, r)
	if w.Code != status {
		l.t.Fatalf("%s got %d want %d %s", token, w.Code, status, w.Body)
	}
	var out obj
	check(l.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

func (l replyLab) status(run string) string {
	l.t.Helper()
	r, err := l.core.Get(l.t.Context(), l.scope, run)
	check(l.t, err)
	return r.Status
}

// ADR 008, section 8, and item 36 of the work list. A flow with a wait runs
// with no case on a store that has no module. An outside system answers it
// through one entry, which checks the identity, the visit, the outcome and
// the data on its own terms.
func TestReplyWait(t *testing.T) {
	l := newReplyLab(t)
	run, visit := l.start()
	good := obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-1", "amount": 3}}
	if l.status(run.ID) != "WAITING" {
		t.Fatal("not waiting")
	}
	l.count("case_record WHERE ns=$1", 0)
	l.count("timers WHERE ns=$1 AND kind='timeout' AND correlation IS NULL AND NOT cancelled AND fired_at IS NULL", 1)

	// Who answers. A request names no actor and no role.
	l.reply("", run.ID, rand.Text(), good, 401)
	l.reply("user", run.ID, rand.Text(), good, 401)
	l.reply("clerk", run.ID, rand.Text(), good, 403)
	l.reply("audit", run.ID, rand.Text(), good, 403)
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": visit, "outcome": "timeout", "output": obj{"ticket": "T-1", "amount": 3}}, 403)
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-1", "amount": 3}, "actor": "bob"}, 422)
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-1", "amount": 3}, "role": "auditor"}, 422)
	// Which visit.
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": "missing", "outcome": "approved", "output": obj{"ticket": "T-1", "amount": 3}}, 404)
	l.reply("ticket", "missing", rand.Text(), good, 404)
	// What data: exactly the declared fields, with the declared types.
	for _, out := range []obj{{"ticket": "T-1"}, {"ticket": "T-1", "amount": "3"}, {"ticket": "", "amount": 3}, {"ticket": "T-1", "amount": 3, "note": "x"}, {"ticket": "T-1", "amount": 1.5}} {
		l.reply("ticket", run.ID, rand.Text(), obj{"visit": visit, "outcome": "approved", "output": out}, 422)
	}
	l.reply("ticket", run.ID, "", good, 422)
	if l.status(run.ID) != "WAITING" {
		t.Fatal("a refused answer moved the run")
	}
	l.count("wait_reply WHERE ns=$1", 0)
	l.count("history WHERE ns=$1 AND event_type='WAIT_REPLIED'", 0)

	// One answer wins. Its repeat gets the same receipt, and nothing else does.
	key := rand.Text()
	first := l.reply("ticket", run.ID, key, good, 202)
	if first["status"] != "WAITING" || first["id"] != run.ID {
		t.Fatal(first)
	}
	if again := l.reply("ticket", run.ID, key, good, 202); again["revision"] != first["revision"] || again["status"] != first["status"] {
		t.Fatal("repeat got another receipt", again)
	}
	l.reply("ticket", run.ID, key, obj{"visit": visit, "outcome": "rejected", "output": obj{"ticket": "T-1", "amount": 3}}, 409)
	l.reply("ticket", run.ID, rand.Text(), good, 409)
	l.reply("audit", run.ID, rand.Text(), obj{"visit": visit, "outcome": "rejected", "output": obj{"ticket": "T-2", "amount": 1}}, 409)
	l.count("wait_reply WHERE ns=$1 AND actor='svc-ticket-system' AND role='ticket-system' AND outcome='approved' AND payload->>'ticket'='T-1'", 1)
	l.count("history WHERE ns=$1 AND event_type='WAIT_REPLIED' AND actor='svc-ticket-system' AND payload->>'role'='ticket-system'", 1)
	l.count("history WHERE ns=$1 AND event_type='WAIT_CLOSED' AND payload->>'outcome'='approved'", 1)

	// The second wait, and the end of the run with the first answer's data.
	second := l.waiting(run.ID)
	if second == visit {
		t.Fatal("no second wait")
	}
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-1", "amount": 3}}, 409)
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": second, "outcome": "confirmed", "output": obj{}}, 202)
	if l.status(run.ID) != "COMPLETED" {
		t.Fatal(l.status(run.ID))
	}
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
}

// Of an answer, the deadline and a cancellation, the first settles the wait.
func TestReplyLoses(t *testing.T) {
	l := newReplyLab(t)
	ctx := t.Context()
	answer := func(visit string) obj {
		return obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-1", "amount": 3}}
	}
	// At the deadline the answer loses, even before the timer has fired.
	late, visit := l.start()
	l.now = l.now.Add(time.Hour)
	l.reply("ticket", late.ID, rand.Text(), answer(visit), 409)
	if l.status(late.ID) != "WAITING" {
		t.Fatal("a late answer moved the run")
	}
	check(t, l.core.Tick(ctx, l.scope))
	if l.status(late.ID) != "FAILED" {
		t.Fatal("deadline did not take its edge: " + l.status(late.ID))
	}
	l.reply("ticket", late.ID, rand.Text(), answer(visit), 409)
	// A cancelled run takes no answer.
	gone, visit := l.start()
	owner := l.scope
	owner.Actor = "bob"
	if _, err := l.core.Action(ctx, owner, rand.Text(), gone.ID, "cancel", "test", gone.Revision); err != nil {
		t.Fatal(err)
	}
	l.reply("ticket", gone.ID, rand.Text(), answer(visit), 409)
	// A paused run takes none until it is resumed.
	held, visit := l.start()
	if _, err := l.core.Action(ctx, owner, rand.Text(), held.ID, "pause", "test", held.Revision); err != nil {
		t.Fatal(err)
	}
	l.reply("ticket", held.ID, rand.Text(), answer(visit), 409)
	l.count("wait_reply WHERE ns=$1", 0)
	l.count("history WHERE ns=$1 AND event_type='WAIT_REPLIED'", 0)
}

// A wait with no case moves to the successor of a continuation with its
// deadline, and the answer that an earlier wait took is rebuilt from its row.
func TestReplyContinuation(t *testing.T) {
	l := newReplyLab(t)
	l.api = Replies(l.core, map[string]store.Principal{"ticket": {Tenant: l.scope.Tenant, Namespace: l.scope.Namespace, Actor: "svc-ticket-system", Role: "ticket-system"}}, l.lab.api)
	run, visit := l.start()
	l.reply("ticket", run.ID, rand.Text(), obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-9", "amount": 2}}, 202)
	second := l.waiting(run.ID)
	l.now = l.now.Add(10 * time.Minute)
	path := "registry/runs/" + run.ID + "/recovery"
	info := l.segmentStatus(run.ID)
	if info["pendingVisit"] != second {
		t.Fatal(info)
	}
	cut := l.call("ops", path, obj{"action": "continue", "reason": "history_limit", "target": second, "revision": info["revision"], "reference": "OPS-36"}, 200)
	next, _ := cut["next"].(string)
	if cut["status"] != "CONTINUED" || next == "" {
		t.Fatal(cut)
	}
	l.count("timers t JOIN wf.timers old USING(tenant,ns) WHERE t.ns=$1 AND old.run_id='"+run.ID+"' AND old.visit_id='"+second+"' AND old.cancelled AND t.run_id='"+next+"' AND NOT t.cancelled AND t.correlation IS NULL AND t.due_at=old.due_at", 1)
	// The old address is closed. The successor's visit takes the answer.
	confirmed := func(v string) obj { return obj{"visit": v, "outcome": "confirmed", "output": obj{}} }
	l.reply("ticket", run.ID, rand.Text(), confirmed(second), 409)
	moved := l.waiting(next)
	if moved == second {
		t.Fatal("the successor kept the visit")
	}
	l.reply("ticket", next, rand.Text(), confirmed(second), 404)
	l.reply("ticket", next, rand.Text(), confirmed(moved), 202)
	if l.status(next) != "COMPLETED" || l.status(run.ID) != "CONTINUED" {
		t.Fatal(l.status(next), l.status(run.ID))
	}
	// A changed answer row is evidence against the carried output.
	other, visit := l.start()
	l.reply("ticket", other.ID, rand.Text(), obj{"visit": visit, "outcome": "approved", "output": obj{"ticket": "T-9", "amount": 2}}, 202)
	l.exec("UPDATE wf.wait_reply SET payload='{\"ticket\":\"T-0\",\"amount\":2}' WHERE ns=$1 AND run_id='" + other.ID + "'")
	info = l.segmentStatus(other.ID)
	l.call("ops", "registry/runs/"+other.ID+"/recovery", obj{"action": "continue", "reason": "history_limit", "target": info["pendingVisit"], "revision": info["revision"], "reference": "OPS-37"}, 409)
}

// certified is a request that the listener of a deployed cell verified: one
// certificate whose only URI names the cell and a role.
func certified(r *http.Request, uri string, life time.Duration) *http.Request {
	u, _ := url.Parse(uri)
	now := time.Now()
	cert := &x509.Certificate{URIs: []*url.URL{u}, NotBefore: now.Add(-time.Minute), NotAfter: now.Add(life)}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{cert}, VerifiedChains: [][]*x509.Certificate{{cert}}}
	return r
}

// The deployed composition mounts the same entry. An outside system proves
// itself with a certificate of the cell whose role the deployment listed.
func TestReplyDeployed(t *testing.T) {
	l := newReplyLab(t)
	cell := workload.Cell{Tenant: l.scope.Tenant, Namespace: l.scope.Namespace}
	if !cell.Valid() {
		t.Fatal("the lab's scope is not a cell")
	}
	stage := StagingHandler(l.core, cell)
	api := CellReplies(l.core, cell, []string{"ticket-system", "auditor"}, stage)
	run, visit := l.start()
	path := "/v1/namespaces/" + l.scope.Namespace + "/executions/" + run.ID + "/replies"
	post := func(h http.Handler, uri string, life time.Duration, outcome string, status int) {
		t.Helper()
		b, _ := json.Marshal(obj{"visit": visit, "outcome": outcome, "output": obj{"ticket": "T-1", "amount": 3}})
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		r.Header.Set("Idempotency-Key", rand.Text())
		if uri != "" {
			r = certified(r, uri, life)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d want %d %s", uri, w.Code, status, w.Body)
		}
	}
	prefix := cell.Prefix()
	post(api, "", 0, "approved", 401)
	for _, uri := range []string{
		prefix + "canary", prefix + "worker-echo", prefix + "ticket-system", prefix + "reply-clerk", prefix + "reply-",
		"spiffe://tessora.internal/" + cell.Tenant + "/other/reply-ticket-system",
		"spiffe://tessora.internal/other/" + cell.Namespace + "/reply-ticket-system",
	} {
		post(api, uri, time.Hour, "approved", 401)
	}
	// A certificate that lives longer than a day is not one of the cell's.
	post(api, prefix+"reply-ticket-system", 48*time.Hour, "approved", 401)
	// A listed system is identified, and the flow still decides what it may answer.
	post(api, prefix+"reply-auditor", time.Hour, "approved", 403)
	// Without a listed role the entry is not mounted at all.
	post(CellReplies(l.core, cell, nil, stage), prefix+"reply-ticket-system", time.Hour, "approved", 404)
	post(stage, prefix+"reply-ticket-system", time.Hour, "approved", 404)
	if l.status(run.ID) != "WAITING" {
		t.Fatal("a refused answer moved the run")
	}
	post(api, prefix+"reply-ticket-system", time.Hour, "approved", 202)
	l.count("history WHERE ns=$1 AND event_type='WAIT_REPLIED' AND actor='reply-ticket-system' AND payload->>'role'='ticket-system'", 1)
	// The canary keeps its own routes, and gets none of an outside system's.
	r := certified(httptest.NewRequest("GET", "/v1/namespaces/"+l.scope.Namespace+"/executions/"+run.ID, nil), prefix+"canary", time.Hour)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal("the canary lost its route", w.Code)
	}
	r = certified(httptest.NewRequest("GET", "/v1/namespaces/"+l.scope.Namespace+"/executions/"+run.ID, nil), prefix+"reply-ticket-system", time.Hour)
	w = httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal("an outside system read a run", w.Code)
	}
}
