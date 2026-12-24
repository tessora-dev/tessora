package transport

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"os"
	"testing"
	"time"

	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

func studioLab(t *testing.T) *lab {
	l := accessLab(t)
	l.exec("UPDATE wf.member SET role=CASE actor WHEN 'john' THEN 'admin' ELSE 'designer' END WHERE ns=$1 AND actor IN ('john','bob')")
	for _, name := range []string{"john", "bob"} {
		s, err := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", name, l.now.Add(time.Hour))
		check(t, err)
		l.sessions[name] = s
	}
	return l
}
func TestT30(t *testing.T) {
	l := studioLab(t)
	for _, x := range []struct{ format, source, code string }{
		{"n8n", `{"nodes":[{"id":"hook","name":"trigger","type":"n8n-nodes-base.webhook","position":[17,45]},{"id":"c1","name":"run","type":"n8n-nodes-base.code","credentials":{"token":"private-secret"},"parameters":{"jsCode":"throw private-script"}}],"connections":{"trigger":{"main":[[{"node":"run","type":"main","index":0}]]}}}`, "ARBITRARY_CODE"},
		{"bpmn", `<definitions xmlns="http://www.omg.org/spec/BPMN/20100524/MODEL"><process><complexGateway id="g1"/><extensionElements><script>private-script</script></extensionElements></process></definitions>`, "UNSUPPORTED_BPMN_ELEMENT"},
	} {
		body := obj{"format": x.format, "source": x.source}
		l.call("may", "drafts/import", body, 403)
		out := l.call("bob", "drafts/import", body, 200)
		path := "drafts/" + out["id"].(string)
		got := l.call("bob", path, nil, 200)
		raw, _ := json.Marshal(got)
		if got["disabled"] != true || got["digest"] != out["digest"] || !bytes.Contains(raw, []byte(x.code)) || !bytes.Contains(raw, []byte("blocking")) || bytes.Contains(raw, []byte("private-")) {
			t.Fatal("unsafe or missing evidence")
		}
		if x.format == "n8n" && (!bytes.Contains(raw, []byte(`"ok":"source_1"`)) || !bytes.Contains(raw, []byte("[17,45]"))) {
			t.Fatal("lost layout or edge")
		}
		l.call("bob", path+"/patch", obj{"baseRevision": 1, "operations": []obj{{"op": "removeNode", "id": "source_0"}}}, 403)
	}
	l.count("draft WHERE ns=$1", 2)
	l.count("inbox WHERE ns=$1 AND disposition::text LIKE '%private-%'", 0)
	for _, table := range []string{"outbox", "effects", "releases", "runs", "tasks"} {
		l.count(table+" WHERE ns=$1", 0)
	}
}

func (l *lab) forkGraph() (*compiler.Plan, obj) {
	raw, e := os.ReadFile("../../examples/fork.yaml")
	check(l.t, e)
	plan, e := compiler.Compile(bytes.Replace(raw, []byte("namespace: lab"), []byte("namespace: "+l.scope.Namespace), 1))
	check(l.t, e)
	var g obj
	check(l.t, json.Unmarshal(plan.Graph(), &g))
	return plan, g
}
func TestT31(t *testing.T) {
	l := studioLab(t)
	ctx := t.Context()
	d, e := registry.TextDigest()
	check(t, e)
	install := obj{"action": "install", "digest": d}
	plan, g := l.forkGraph()
	l.call("bob", "registry", install, 403)
	l.call("john", "registry", obj{"action": "install", "digest": string(bytes.Repeat([]byte("a"), 64))}, 403)
	l.call("bob", "drafts", obj{"graph": g}, 403)
	l.call("john", "registry", install, 200)
	if len(l.call("bob", "capabilities?text=echo", nil, 200)["items"].([]any)) != 1 {
		t.Fatal("missing install")
	}
	draft := l.call("bob", "drafts", obj{"graph": g}, 200)
	path := "drafts/" + draft["id"].(string)
	layout := obj{"positions": obj{"echo": []int{4, 5}}, "zoom": 1.3}
	patch := obj{"baseRevision": 1, "operations": []obj{}, "layout": layout}
	if got := l.call("bob", path+"/patch", patch, 200); got["revision"] != 2.0 || got["digest"] != plan.Digest() {
		t.Fatal(got)
	}
	l.call("bob", path+"/patch", patch, 409)
	patch = obj{"baseRevision": 2, "preview": true, "operations": []obj{{"op": "insertBefore", "id": "echo", "incoming": []obj{{"source": "split", "outcome": "right"}}, "node": obj{"id": "first", "kind": "task", "uses": "text.echo@1.0.0", "edges": obj{"ok": "echo"}, "bind": obj{"text": "$input.text"}}}}}
	preview := l.call("bob", path+"/patch", patch, 200)
	if l.call("bob", path, nil, 200)["revision"] != 2.0 || preview["digest"] == plan.Digest() {
		t.Fatal("preview mutated draft or lost change")
	}
	patch["preview"] = false
	if got := l.call("bob", path+"/patch", patch, 200); got["digest"] != preview["digest"] {
		t.Fatal(got)
	}
	l.call("bob", path+"/patch", obj{"baseRevision": 3, "operations": []obj{{"op": "removeNode", "id": "echo"}}}, 422)
	if l.call("john", path, nil, 200)["revision"] != 3.0 {
		t.Fatal("partial patch")
	}
	rel, e := l.db.Publish(ctx, l.scope, rand.Text(), plan.Graph(), plan.LockDigest())
	check(t, e)
	run, e := l.db.Start(ctx, l.scope, rand.Text(), rel.ID, rand.Text(), obj{"text": "private-text"})
	check(t, e)
	l.call("bob", "studio/runs/"+run.ID, nil, 403)
	raw, _ := json.Marshal(l.call("john", "studio/runs/"+run.ID, nil, 200))
	if bytes.Contains(raw, []byte("private-text")) {
		t.Fatal("leaked input")
	}
	var task, dispatch string
	p := l.scope
	p.Pool = "echo"
	check(t, l.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND pool='echo'", p.Namespace).Scan(&task, &dispatch))
	l.call("john", "registry", obj{"action": "revoke", "digest": d}, 200)
	l.call("john", "registry", install, 403)
	if _, e = l.db.Claim(ctx, p, rand.Text(), task, dispatch); e != store.ErrDenied {
		t.Fatal(e)
	}
	if _, e = l.db.Start(ctx, l.scope, rand.Text(), rel.ID, rand.Text(), obj{"text": "hi"}); e != store.ErrDenied {
		t.Fatal(e)
	}
	l.count("attempts WHERE ns=$1", 0)
	raw, _ = json.Marshal(l.call("john", "registry", nil, 200))
	if !bytes.Contains(raw, []byte(rel.ID)) || len(l.call("bob", "capabilities", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("missing incident or exposed package")
	}
}
func TestStudioExports(t *testing.T) {
	a, b := studioLab(t), studioLab(t)
	d, err := registry.TextDigest()
	check(t, err)
	install := obj{"action": "install", "digest": d, "provider": a.scope.Namespace, "classification": "public"}
	b.call("john", "registry", install, 403)
	a.call("john", "registry", obj{"action": "install", "digest": d}, 200)
	a.call("john", "registry", obj{"action": "export", "digest": d, "recipient": b.scope.Namespace, "classification": "public"}, 200)
	b.call("john", "registry", install, 200)
	plan, g := b.forkGraph()
	b.call("bob", "drafts", obj{"graph": g}, 200)
	ctx := t.Context()
	rel, e := b.db.Publish(ctx, b.scope, rand.Text(), plan.Graph(), plan.LockDigest())
	check(t, e)
	_, e = b.db.Start(ctx, b.scope, rand.Text(), rel.ID, rand.Text(), obj{"text": "public fixture"})
	check(t, e)
	a.call("john", "registry", obj{"action": "deprecate", "digest": d}, 200)
	a.call("john", "registry", obj{"action": "retire", "digest": d}, 200)
	if _, e = b.db.Start(ctx, b.scope, rand.Text(), rel.ID, rand.Text(), obj{"text": "public fixture"}); e != store.ErrDenied {
		t.Fatal(e)
	}
	var task, dispatch string
	p := b.scope
	p.Pool = "echo"
	check(t, b.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND pool='echo'", p.Namespace).Scan(&task, &dispatch))
	_, e = b.db.Claim(ctx, p, rand.Text(), task, dispatch)
	check(t, e)
	a.call("john", "registry", obj{"action": "revoke", "digest": d}, 200)
	p.Pool = "length"
	check(t, b.admin.QueryRow(ctx, "SELECT id,dispatch_id FROM wf.tasks WHERE ns=$1 AND pool='length'", p.Namespace).Scan(&task, &dispatch))
	if _, e = b.db.Claim(ctx, p, rand.Text(), task, dispatch); e != store.ErrDenied {
		t.Fatal(e)
	}
	b.call("bob", "drafts", obj{"graph": g}, 403)
	b.call("john", "registry", install, 403)
}

func TestStudioCompatibility(t *testing.T) {
	l := studioLab(t)
	d, e := registry.TextDigest()
	check(t, e)
	raw, e := os.ReadFile("../../examples/echo.json")
	check(t, e)
	var m obj
	check(t, json.Unmarshal(raw, &m))
	cmd := obj{"digest": d, "capability": "text.echo@1.0.0", "candidate": m}
	if l.call("john", "registry/compare", cmd, 200)["compatible"] != true {
		t.Fatal("unchanged contract")
	}
	m["effect"] = "external"
	m["permissions"] = []string{"network"}
	m["outputs"] = obj{"type": "integer"}
	got := l.call("john", "registry/compare", cmd, 200)
	if got["compatible"] != false || got["installable"] != false || len(got["incompatible"].([]any)) != 3 {
		t.Fatal(got)
	}
	l.count("package_binding WHERE ns=$1", 0)
}

func TestStudioAgentRevocation(t *testing.T) {
	l := agents(t)
	l.create("warranty: 3 years")
	l.exec("UPDATE wf.member SET role='admin' WHERE ns=$1 AND actor='john'")
	session, err := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "john", l.now.Add(time.Hour))
	check(t, err)
	l.sessions["john"] = session
	agentDigest, err := l.db.Pack.AgentDigest()
	check(t, err)
	l.call("john", "registry", obj{"action": "revoke", "digest": agentDigest}, 200)
	var turn string
	check(t, l.admin.QueryRow(t.Context(), "SELECT id FROM wf.agent_turn WHERE ns=$1", l.scope.Namespace).Scan(&turn))
	p := l.scope
	p.Role = "agent"
	p.Actor = "one"
	if _, err = l.db.ClaimAgent(t.Context(), p, rand.Text(), turn, "model"); err != store.ErrDenied {
		t.Fatal(err)
	}
	l.count("agent_turn WHERE ns=$1 AND lease IS NOT NULL", 0)
}

func TestAgentClaimReceiptAfterRevocation(t *testing.T) {
	l := agents(t)
	l.create("warranty: 3 years")
	var turn string
	check(t, l.admin.QueryRow(t.Context(), "SELECT id FROM wf.agent_turn WHERE ns=$1", l.scope.Namespace).Scan(&turn))
	p := l.scope
	p.Role, p.Actor = "agent", "one"
	key := rand.Text()
	claim := func() (store.Object, error) { return l.db.ClaimAgent(t.Context(), p, key, turn, "model") }
	job, err := claim()
	check(t, err)
	retry, err := claim()
	check(t, err)
	if retry["lease"] != job["lease"] {
		t.Fatal("changed lease on retry")
	}
	l.exec("UPDATE wf.member SET role='admin' WHERE ns=$1 AND actor='john'")
	session, err := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "john", l.now.Add(time.Hour))
	check(t, err)
	l.sessions["john"] = session
	l.call("john", "registry", obj{"action": "revoke", "digest": job["manifest"]}, 200)
	if got, err := claim(); err != store.ErrDenied || got != nil {
		t.Fatalf("revoked claim replay: %v", err)
	}
}
