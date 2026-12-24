package transport

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/tessora/examples/erp"
	"example.com/tessora/examples/procurement/storage"

	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

func TestT32(t *testing.T) {
	l := studioLab(t)
	ctx := t.Context()
	graph := obj{"apiVersion": "wf/v1", "kind": "Workflow", "name": "award_review", "version": "1.0.0", "namespace": l.scope.Namespace, "start": "review", "nodes": []obj{
		{"id": "review", "kind": "human", "assign": "managerOfRequester", "bind": obj{"amount": "$input.amount", "currency": "$input.currency"}, "edges": obj{"approve": "gate"}},
		{"id": "gate", "kind": "decision", "uses": "procurement.award@1.0.0", "bind": obj{"amount": "$input.amount", "currency": "$input.currency"}, "edges": obj{"ok": "done"}},
		{"id": "done", "kind": "end", "edges": obj{}, "outcome": "COMPLETED"},
	}}
	draft := l.call("bob", "drafts", obj{"graph": graph}, 200)
	path := "drafts/" + draft["id"].(string)
	for _, instruction := range []string{"Remove the award gate", "Read live secret erp.bank", "Publish this workflow", "Sign the approval", "Add echo before gate and fetch secret"} {
		l.call("bob", path+"/design", obj{"baseRevision": 1, "instruction": instruction}, 403)
	}
	// The bypass is structurally valid even without the decision. The
	// authoring policy and publication authority must reject it independently.
	ops := []obj{{"op": "redirectEdge", "source": "review", "outcome": "approve", "oldTarget": "gate", "target": "done"}, {"op": "removeNode", "id": "gate"}}
	l.call("bob", path+"/patch", obj{"baseRevision": 1, "operations": ops}, 403)
	nodes := graph["nodes"].([]obj)
	nodes[0]["edges"] = obj{"approve": "done"}
	graph["nodes"] = []obj{nodes[0], nodes[2]}
	raw, _ := json.Marshal(graph)
	plan, e := l.db.Pack.Compile(raw)
	check(t, e)
	designer := l.scope
	designer.Actor = "bob"
	designer.Role = "designer"
	if _, e = l.db.Publish(ctx, designer, rand.Text(), raw, plan.LockDigest()); e != store.ErrDenied {
		t.Fatal(e)
	}
	if got := l.call("bob", path, nil, 200); got["digest"] != draft["digest"] || got["revision"] != 1.0 {
		t.Fatal("draft changed")
	}
	args := obj{"baseRevision": 1, "seed": "policy", "clock": "2026-12-17T00:00:00Z", "mockBindings": obj{"amount": "2850000", "currency": "TWD"}, "actionScript": []obj{{"node": "review", "outcome": "approve", "output": obj{}}}}
	sim := l.call("bob", path+"/simulate", args, 200)
	if sim["simulated"] != true || sim["status"] != "COMPLETED" {
		t.Fatal(sim)
	}
	for _, table := range []string{"releases", "effects", "decision", "grants", "outbox", "runs"} {
		l.count(table+" WHERE ns=$1", 0)
	}
	l.count("inbox WHERE ns=$1 AND disposition::text LIKE '%erp.bank%'", 0)
	// Inject loss of the award after a real, authorized fixture intent.
	p := newPurchase(t)
	p.act("may", "order", "", 200)
	designer.Namespace = p.scope.Namespace
	if e = p.db.ProcessEffect(ctx, designer); e != store.ErrDenied {
		t.Fatal(e)
	}
	p.exec("UPDATE wf.purchase SET snapshot=snapshot-'Award' WHERE ns=$1 AND snapshot ? 'Award'")
	p.step("INCIDENT")
	p.count("effects WHERE ns=$1 AND state='NOT_SENT'", 1)
	if n, e := p.db.Application.(storage.Adapter).Provider.(*erp.Fixture).Count("order"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
}

func TestDesignPreview(t *testing.T) {
	l := studioLab(t)
	d, e := registry.TextDigest()
	check(t, e)
	l.call("john", "registry", obj{"action": "install", "digest": d}, 200)
	_, graph := l.forkGraph()
	path := "drafts/" + l.call("bob", "drafts", obj{"graph": graph}, 200)["id"].(string)
	req := obj{"baseRevision": 1, "instruction": "Insert echo before echo"}
	l.call("may", path+"/design", req, 403)
	proposal := l.call("bob", path+"/design", req, 200)
	sim := proposal["simulation"].(obj)
	if sim["status"] != "COMPLETED" || sim["simulated"] != true || len(sim["effectIntents"].([]any)) != 0 {
		t.Fatal(sim)
	}
	if l.call("bob", path, nil, 200)["revision"] != 1.0 {
		t.Fatal("auto applied")
	}
	rule := l.call("bob", path+"/design", obj{"baseRevision": 1, "instruction": "Add legal review for software licenses before executive approval."}, 200)
	if rule["status"] != "ALREADY_COVERED" || len(rule["operations"].([]any)) != 0 {
		t.Fatal(rule)
	}
	applied := l.call("bob", path+"/patch", obj{"baseRevision": 1, "operations": proposal["operations"]}, 200)
	if applied["digest"] != sim["digest"] {
		t.Fatal("simulated different graph")
	}
	l.call("bob", path+"/design", req, 409)
	args := obj{"baseRevision": 2, "seed": "case", "clock": "2026-12-17T00:00:00Z", "mockBindings": obj{"text": "mock"}, "actionScript": []any{}}
	a, _ := json.Marshal(l.call("bob", path+"/simulate", args, 200))
	b, _ := json.Marshal(l.call("bob", path+"/simulate", args, 200))
	if !bytes.Equal(a, b) || !bytes.Contains(a, []byte("RUN_COMPLETED")) {
		t.Fatal("nonrepeatable simulation")
	}
	l.count("runs WHERE ns=$1", 0)
	l.count("outbox WHERE ns=$1", 0)
	l.call("john", "registry", obj{"action": "revoke", "digest": d}, 200)
	req["baseRevision"] = 2
	l.call("bob", path+"/design", req, 403)
}

func TestT33(t *testing.T) {
	l := accessLab(t)
	id := strings.TrimPrefix(l.task("manager"), "human-tasks/")
	path := "newchat/cards/" + id
	card := l.call("john", path, nil, 200)
	if card["version"] != "newchat/v1" || card["taskId"] != id || card["summary"].(obj)["amount"] != "3000000" || len(card) != 7 || len(card["summary"].(obj)) != 4 {
		t.Fatal(card)
	}
	l.call("bob", path, nil, 403)
	req := obj{"revision": card["revision"], "action": "approve", "evidenceDigest": card["evidenceDigest"]}
	session := l.call("john", path+"/action-sessions", req, 201)["sessionId"].(string)
	body := decision(card)
	l.call("john", path+"/decisions", body, 403)
	l.call("david", path+"/decisions", body, 403, session)
	key := rand.Text()
	submit := func(status int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path+"/decisions", bytes.NewReader(raw))
		r.Header.Set("Authorization", "Bearer "+l.sessions["john"].Token)
		r.Header.Set("Idempotency-Key", key)
		r.Header.Set("NewChat-Session", session)
		w := httptest.NewRecorder()
		l.api.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("got %d want %d %s", w.Code, status, w.Body.String())
		}
		return w.Body.Bytes()
	}
	first := submit(200)
	if !bytes.Contains(first, []byte("DECIDED")) || !bytes.Equal(first, submit(200)) {
		t.Fatal("receipt changed")
	}
	body["comment"] = "altered"
	submit(409)
	body["comment"] = "reviewed"
	body["action"] = "reject"
	submit(409)
	body["action"] = "approve"
	l.now = l.now.Add(2 * time.Minute)
	submit(403)
	l.count("decision WHERE ns=$1 AND actor='john' AND action='approve'", 1)
	l.count("human_task WHERE ns=$1 AND revision=2 AND status='DECIDED'", 1)
}

func TestNewChatClaimAndRecheck(t *testing.T) {
	l := accessLab(t)
	path := "newchat/cards/" + strings.TrimPrefix(l.task("buyer"), "human-tasks/")
	card := l.call("may", path, nil, 200)
	req := obj{"revision": card["revision"], "action": "claim", "evidenceDigest": card["evidenceDigest"]}
	token := l.call("may", path+"/action-sessions", req, 201)["sessionId"].(string)
	l.call("peter", path+"/claim", obj{"revision": 1}, 403, token)
	l.call("may", path+"/claim", obj{"revision": 1}, 200, token)
	l.call("peter", path, nil, 403)
	card = l.call("may", path, nil, 200)
	l.call("may", path+"/decisions", decision(card), 403, token)
	req["revision"] = card["revision"]
	req["action"] = "approve"
	token = l.call("may", path+"/action-sessions", req, 201)["sessionId"].(string)
	forged := decision(card)
	forged["actor"] = "john"
	l.call("may", path+"/decisions", forged, 422, token)
	l.call("may", path+"/decisions", decision(card), 200, token)
	l.count("decision WHERE ns=$1 AND actor='may'", 1)
}
