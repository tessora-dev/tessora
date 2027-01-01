package transport

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	shipmentadapter "example.com/tessora/examples/shipment"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

func (l *lab) startFlow(nodes string, input obj) store.Run {
	l.t.Helper()
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: flow\nversion: 1.0.0\nnamespace: '" + l.scope.Namespace + "'\nstart: first\nnodes:\n" + nodes)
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

func (l *lab) caseInput() obj {
	id := l.call("bob", "cases", obj{"businessKey": rand.Text(), "initialDocumentId": l.verified("review")}, 201)["id"]
	return obj{"caseId": id, "revision": float64(1), "poId": "order", "amount": "50000", "currency": "TWD"}
}

const reviewNode = `- {id: review, kind: human, assign: managerOfRequester, bind: {amount: $input.amount, currency: $input.currency}, edges: {approve: done, return: review}, maxVisits: 2}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
const waiting = `- {id: first, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: review, timeout: late}}
- {id: late, kind: end, outcome: REJECTED, edges: {}}
` + reviewNode

func TestT20(t *testing.T) {
	l := evidenceLab(t)
	in := l.caseInput()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	send := func(tenant, event string, rev int, status int) {
		p := l.scope
		p.Tenant = tenant
		b, _ := json.Marshal(obj{"eventId": event, "caseId": in["caseId"], "revision": rev, "correlation": "poId", "reference": "order", "payload": obj{"receipt": "sealed"}})
		r := httptest.NewRequest("POST", "/v1/namespaces/"+p.Namespace+"/signals", bytes.NewReader(b))
		r.Header.Set("Authorization", "Bearer fixture")
		r.Header.Set("Idempotency-Key", event)
		if status != 403 {
			r.Header.Set("Signal-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte(tenant+"\n"+p.Namespace+"\n"), b...))))
		}
		mux := http.NewServeMux()
		mux.Handle("POST /v1/namespaces/{namespace}/signals", SignalHandler(l.db, p, "fixture", pub, "shipment", shipmentadapter.Handler))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("signal %s %d %s", event, w.Code, w.Body)
		}
	}
	send("acme", "unsigned", 1, 403)
	send("other", "first", 1, 202)
	send("acme", "wrong", 2, 202)
	send("acme", "first", 1, 202)
	run := l.startFlow(waiting, in)
	if run.Status != "WAITING" {
		t.Fatal(run)
	}
	send("acme", "first", 1, 202)
	send("acme", "first", 1, 202)
	send("acme", "first", 2, 409)
	l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL AND tenant='acme' AND message_id='first'", 1)
	l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL", 1)
	l.count("human_task WHERE ns=$1", 1)
	in = l.caseInput()
	l.startFlow(waiting, in)
	l.count("human_task WHERE ns=$1", 1)
	send("acme", "late", 1, 202)
	l.count("human_task WHERE ns=$1", 2)
	l.now = l.now.Add(24 * time.Hour)
	for range 4 {
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	l.count("outbox WHERE ns=$1 AND envelope->>'kind'='unmatched'", 1)
}

func (l *lab) path(run string) string {
	var id string
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT id FROM wf.human_task WHERE ns=$1 AND run_id=$2 AND status='CLAIMED'", l.scope.Namespace, run).Scan(&id))
	return "human-tasks/" + id
}

func (l *lab) fresh(name string) {
	s, err := l.db.NewSession(l.t.Context(), l.scope, "https://test.invalid", name, l.now.Add(time.Hour))
	check(l.t, err)
	l.sessions[name] = s
}

func TestT21(t *testing.T) {
	l := evidenceLab(t)
	l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,'boss','https://test.invalid','boss','manager','sales')")
	l.exec("UPDATE wf.member SET manager='boss' WHERE ns=$1 AND actor='john'")
	l.exec("UPDATE wf.authority SET end_at=$2 WHERE ns=$1", l.now.Add(72*time.Hour))
	l.exec("INSERT INTO wf.authority VALUES('acme',$1,'higher','boss','approve','sales',3000000,'TWD',$2,$3,'director',1)", l.now, l.now.Add(72*time.Hour))
	src := strings.ReplaceAll(reviewNode, "review", "first")
	run := l.startFlow(src, l.caseInput())
	l.now = l.now.Add(time.Second)
	second := l.startFlow(src, l.caseInput())
	path := l.path(run.ID)
	other := l.path(second.ID)
	tick := func() { check(t, l.db.Tick(t.Context(), l.scope)) }
	l.now = l.now.Add(24 * time.Hour)
	tick()
	tick()
	tick()
	l.count("outbox WHERE ns=$1 AND envelope->>'kind'='reminder'", 2)
	broker := testBroker(t, l.scope.Tenant, localNATS(t))
	broker.Service = l.scope
	_, setupErr := broker.Setup(t.Context())
	check(t, setupErr)
	for range 3 {
		check(t, broker.Relay(t.Context(), nil))
	}
	stream, e := broker.JS.Stream(t.Context(), "NOTIFICATIONS")
	check(t, e)
	info, e := stream.Info(t.Context())
	check(t, e)
	if info.State.Msgs != 2 {
		t.Fatal(info.State.Msgs)
	}
	l.now = l.now.Add(24 * time.Hour)
	l.fresh("john")
	l.fresh("boss")
	body := decision(l.call("john", path, nil, 200))
	old := decision(l.call("john", other, nil, 200))
	ch := make(chan error, 1)
	go func() { ch <- l.db.Tick(t.Context(), l.scope) }()
	_, err := bpm.Human(t.Context(), l.db, l.scope, store.Credentials{Token: l.sessions["john"].Token}, "decide", strings.TrimPrefix(path, "human-tasks/"), rand.Text(), "", bpm.HumanCommand{Revision: 1, Action: "approve", EvidenceDigest: body["evidenceDigest"].(string)})
	check(t, <-ch)
	tick()
	tick()
	if err != nil && err != store.ErrDenied {
		t.Fatal(err)
	}
	l.count("human_task WHERE ns=$1 AND (status='DECIDED' OR (revision=2 AND assignee='boss'))", 2)
	l.count("timers WHERE ns=$1 AND kind='reminder' AND fired_at IS NOT NULL", 2)
	l.call("john", other+"/decisions", old, 403)
	l.call("boss", other+"/decisions", decision(l.call("boss", other, nil, 200)), 200)
	r, err := l.db.Get(t.Context(), l.scope, second.ID)
	check(t, err)
	if r.Status != "COMPLETED" {
		t.Fatal(r)
	}
}

func TestT22(t *testing.T) {
	l := accessLab(t)
	const graph = `- {id: first, kind: map, uses: lab.echo@1.0.0, bind: {items: $input.bids}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {list: $nodes.first.output.results}}
`
	r := l.startFlow(graph, obj{"bids": []any{}})
	if r.Status != "COMPLETED" {
		t.Fatal(r)
	}
	l.count(`runs WHERE ns=$1 AND snapshot->'Summary'->'list'='[]'::jsonb`, 1)
	r = l.startFlow(graph, obj{"bids": []any{obj{"vendor": "A"}, obj{"vendor": "B"}, obj{"vendor": "C"}}})
	p := l.scope
	p.Actor = "worker"
	p.Pool = "echo"
	for _, i := range []int{2, 0, 1} {
		var f store.Result
		check(t, l.admin.QueryRow(t.Context(), `SELECT t.run_id,t.id,t.dispatch_id FROM wf.tasks t JOIN wf.children c ON (t.tenant,t.ns,t.run_id)=(c.tenant,c.ns,c.child_id) WHERE c.ns=$1 AND c.run_id=$2 AND c.ordinal=$3`, p.Namespace, r.ID, i).Scan(&f.Run, &f.Task, &f.Dispatch))
		lease, err := l.db.Claim(t.Context(), p, rand.Text(), f.Task, f.Dispatch)
		check(t, err)
		f.Epoch = lease.Epoch
		f.Attempt = lease.Attempt
		f.Status = "success"
		f.Payload = obj{"text": []string{"A", "B", "C"}[i]}
		key := rand.Text()
		for range 2 {
			check(t, l.db.Apply(t.Context(), p, key, f))
		}
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	l.count(`runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->'list'='[{"text":"A"},{"text":"B"},{"text":"C"}]'::jsonb`, 1)
	l.count("outputs WHERE ns=$1", 3)
}

func TestBoundedReturn(t *testing.T) {
	l := evidenceLab(t)
	src := strings.ReplaceAll(reviewNode, "review", "first")
	if _, err := l.db.Pack.Compile([]byte("apiVersion: wf/v1\nkind: Workflow\nname: flow\nversion: 1.0.0\nnamespace: lab\nstart: first\nnodes:\n" + strings.Replace(src, ", maxVisits: 2", "", 1))); err == nil {
		t.Fatal("unbounded cycle")
	}
	run := l.startFlow(src, l.caseInput())
	for range 2 {
		path := l.path(run.ID)
		body := decision(l.call("john", path, nil, 200))
		body["action"] = "return"
		l.call("john", path+"/decisions", body, 200)
	}
	l.count("decision WHERE ns=$1 AND action='return'", 2)
	l.count("history WHERE ns=$1 AND payload->>'code'='LOOP_LIMIT'", 1)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
}

func TestDeadlines(t *testing.T) {
	l := evidenceLab(t)
	l.startFlow(waiting, l.caseInput())
	l.startFlow(`- {id: first, kind: call, uses: lab.length@1.0.0, deadline: 1h, bind: {text: abc}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {size: $nodes.first.output.length}}
`, obj{})
	var f store.Result
	check(t, l.admin.QueryRow(t.Context(), "SELECT run_id,id,dispatch_id FROM wf.tasks WHERE ns=$1", l.scope.Namespace).Scan(&f.Run, &f.Task, &f.Dispatch))
	p := l.scope
	p.Actor = "worker"
	p.Pool = "length"
	lease, err := l.db.Claim(t.Context(), p, rand.Text(), f.Task, f.Dispatch)
	check(t, err)
	f.Epoch = lease.Epoch
	f.Attempt = lease.Attempt
	f.Status = "success"
	f.Payload = obj{"length": 3}
	l.now = l.now.Add(45 * 24 * time.Hour)
	if err = l.db.Apply(t.Context(), p, rand.Text(), f); err != store.ErrStale {
		t.Fatal("late result", err)
	}
	for range 3 {
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	l.count("runs WHERE ns=$1 AND state='REJECTED'", 1)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
	l.count("tasks WHERE ns=$1 AND state='CANCELLED'", 1)
}

func TestDecisionAndCall(t *testing.T) {
	l := accessLab(t)
	const graph = `- {id: first, kind: decision, uses: procurement.award@1.0.0, bind: {amount: $input.amount, currency: $input.currency}, edges: {ok: route}}
- {id: route, kind: decision, uses: procurement.route@1.0.0, bind: {role: $nodes.first.output.role}, edges: {none: stop, head: check, executive: stop}}
- {id: stop, kind: end, outcome: REJECTED, edges: {}}
- {id: check, kind: call, uses: lab.echo@1.0.0, bind: {text: $nodes.first.output.role}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {role: $nodes.check.output.text}, edges: {}}
`
	if l.startFlow(graph, obj{"amount": "50000", "currency": "USD"}).Status != "INCIDENT" {
		t.Fatal("unknown currency allowed")
	}
	r := l.startFlow(graph, obj{"amount": "50000", "currency": "TWD"})
	if r.Status != "WAITING" {
		t.Fatal(r)
	}
	var f store.Result
	check(t, l.admin.QueryRow(t.Context(), "SELECT run_id,id,dispatch_id FROM wf.tasks WHERE ns=$1", l.scope.Namespace).Scan(&f.Run, &f.Task, &f.Dispatch))
	p := l.scope
	p.Actor = "worker"
	p.Pool = "echo"
	lease, err := l.db.Claim(t.Context(), p, rand.Text(), f.Task, f.Dispatch)
	check(t, err)
	f.Epoch = lease.Epoch
	f.Attempt = lease.Attempt
	f.Status = "success"
	f.Payload = obj{"text": "head"}
	check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'role'='head'", 1)
}

func TestCancelWait(t *testing.T) {
	l := evidenceLab(t)
	r := l.startFlow(strings.ReplaceAll(reviewNode, "review", "first"), l.caseInput())
	path := l.path(r.ID)
	old := decision(l.call("john", path, nil, 200))
	_, err := l.db.Action(t.Context(), l.scope, rand.Text(), r.ID, "cancel", "withdraw", r.Revision)
	check(t, err)
	l.call("john", path+"/decisions", old, 403)
	l.now = l.now.Add(50 * time.Hour)
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("decision WHERE ns=$1", 0)
	l.count("timers WHERE ns=$1 AND cancelled", 2)
}
