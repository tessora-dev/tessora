package transport

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	maintenance "example.com/tessora/examples/maintenance/pack"
	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

func TestVersionWire(t *testing.T) {
	for _, body := range []string{`{"action":"save","baseRevision":1,"parent":0}`, `{"action":"list"}`, `{"action":"read","version":1}`, `{"action":"restore","version":1}`} {
		var x obj
		if !registry.Decode("workflowVersions", []byte(body), &x) {
			t.Fatal("missing version command", body)
		}
	}
	for _, body := range []string{`{"action":"save","baseRevision":1}`, `{"action":"restore","version":0}`, `{"action":"read","version":1,"actor":"bob"}`, `{"action":"publish"}`, `{"action":"list","before":-1}`, `{"action":"save","baseRevision":1,"parent":0,"parent":1}`} {
		var x obj
		if registry.Decode("workflowVersions", []byte(body), &x) {
			t.Fatal("unsafe", body)
		}
	}
}

func versionLab(t *testing.T) *lab {
	l := studioLab(t)
	l.db.WorkflowVersions = true
	l.api = AccessHandler(l.db, l.scope, nil)
	d, e := registry.TextDigest()
	check(t, e)
	l.call("john", "registry", obj{"action": "install", "digest": d}, 200)
	return l
}
func TestVersionHistory(t *testing.T) {
	l := versionLab(t)
	ctx := t.Context()
	plan, g := l.forkGraph()
	id := l.call("bob", "drafts", obj{"graph": g}, 200)["id"].(string)
	path := "drafts/" + id + "/versions"
	if l.call("bob", "capabilities", nil, 200)["workflowVersions"] != true {
		t.Fatal("no capability")
	}
	r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path, nil)
	off := l.db
	off.WorkflowVersions = false
	w := httptest.NewRecorder()
	AccessHandler(off, l.scope, nil).ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal("default enabled")
	}
	list := obj{"action": "list"}
	l.call("may", path, list, 403)
	l.call("bob", path, obj{"action": "save", "baseRevision": 1}, 422)
	if l.call("bob", path, list, 200)["head"] != 0.0 {
		t.Fatal("invented history")
	}
	c := store.Credentials{Token: l.sessions["bob"].Token}
	save := store.VersionCommand{Action: "save", BaseRevision: 1}
	type result struct {
		key string
		out any
		err error
	}
	gate := make(chan struct{})
	results := make(chan result, 2)
	for _, key := range []string{"left", "right"} {
		go func() {
			<-gate
			out, e := l.db.Versions(ctx, l.scope, c, id, key, save)
			results <- result{key, out, e}
		}()
	}
	close(gate)
	a, b := <-results, <-results
	if a.err != nil {
		a, b = b, a
	}
	check(t, a.err)
	if !errors.Is(b.err, kernel.ErrConflict) {
		t.Fatal("two writers", b.err)
	}
	same := obj{"action": "save", "baseRevision": 1, "parent": 1}
	if l.call("bob", path, same, 200)["created"] != false {
		t.Fatal("duplicate")
	}
	l.call("bob", "drafts/"+id+"/patch", obj{"baseRevision": 1, "operations": []obj{}, "layout": obj{"zoom": 1.2}}, 200)
	l.call("bob", path, same, 409)
	same["baseRevision"] = 2
	second := l.call("bob", path, same, 200)
	if second["version"] != 2.0 || second["digest"] != plan.Digest() || second["contentDigest"] == a.out.(obj)["contentDigest"] {
		t.Fatal("layout or digest drift")
	}
	replay, e := l.db.Versions(ctx, l.scope, c, id, a.key, save)
	check(t, e)
	equal := func(x, y any) bool { a, _ := registry.Digest(x); b, _ := registry.Digest(y); return a != "" && a == b }
	if !equal(replay, a.out) {
		t.Fatal("changed receipt")
	}
	history := l.call("bob", path, list, 200)["versions"].([]any)
	if len(history) != 2 || history[0].(obj)["parent"] != 1.0 || history[1].(obj)["parent"] != nil || history[0].(obj)["author"] != "bob" {
		t.Fatal(history)
	}
	if len(l.call("bob", path, obj{"action": "list", "before": 2}, 200)["versions"].([]any)) != 1 {
		t.Fatal("cursor")
	}
	l.call("bob", path, obj{"action": "read", "version": 3}, 404)
	other := versionLab(t)
	other.call("bob", path, list, 404)
	l.db.Pack = nil
	if _, e = l.db.Versions(ctx, l.scope, c, id, a.key, save); e != store.ErrHidden {
		t.Fatal("pack switch", e)
	}
	l.db = off
	l.db.WorkflowVersions = true
	restore := store.VersionCommand{Action: "restore", Version: 1}
	if _, e = l.db.Versions(ctx, l.scope, c, id, a.key, restore); e != store.ErrReused {
		t.Fatal("key reuse", e)
	}
	d, e := l.db.Versions(ctx, l.scope, c, id, "clone", restore)
	check(t, e)
	retry, e := l.db.Versions(ctx, l.scope, c, id, "clone", restore)
	check(t, e)
	clone := d.(obj)
	if !equal(d, retry) || clone["id"] == id || clone["disabled"] != true || !reflect.DeepEqual(clone["layout"], obj{}) {
		t.Fatal("restore")
	}
	if l.call("bob", "drafts/"+id, nil, 200)["revision"] != 2.0 {
		t.Fatal("overwrote source")
	}
	l.count("draft WHERE ns=$1", 2)
	l.count("workflow_version WHERE ns=$1", 2)
	enabled := l.api
	l.api = AccessHandler(off, l.scope, nil)
	if l.call("bob", "drafts/"+id, nil, 200)["revision"] != 2.0 {
		t.Fatal("disabled pilot broke legacy reads")
	}
	l.api = enabled
	for _, table := range []string{"releases", "runs", "tasks", "outbox"} {
		l.count(table+" WHERE ns=$1", 0)
	}
	var n int
	check(t, l.db.Pool.QueryRow(ctx, "SELECT count(*) FROM wf.workflow_version WHERE ns=$1", l.scope.Namespace).Scan(&n))
	if n != 0 {
		t.Fatal("ambient history")
	}
	if _, e = l.db.Pool.Exec(ctx, "UPDATE wf.workflow_version SET author='outsider'"); e == nil {
		t.Fatal("mutable history")
	}
	l.exec("UPDATE wf.workflow_version SET layout='{}' WHERE ns=$1 AND version_no=2")
	l.call("bob", path, obj{"action": "restore", "version": 2}, 409)
	l.exec("UPDATE wf.member SET role='manager' WHERE actor='bob' AND ns=$1")
	if _, e = l.db.Versions(ctx, l.scope, c, id, "clone", restore); e == nil {
		t.Fatal("stale authority")
	}
}

func TestVersionMaintenance(t *testing.T) {
	l := versionLab(t)
	ctx := t.Context()
	var err error
	l.db.Pack, err = maintenance.New()
	check(t, err)
	l.api = AccessHandler(l.db, l.scope, nil)
	src, err := os.ReadFile("../../examples/maintenance/pack/inspection.yaml")
	check(t, err)
	flow := strings.Replace(string(src), "namespace: lab", "namespace: "+l.scope.Namespace, 1)
	flow = strings.Replace(flow, "pass: cleared", "pass: log", 1)
	flow += "\n  - {id: log, kind: task, uses: text.echo@1.0.0, bind: {text: inspected}, edges: {ok: cleared}}\n"
	plan, err := l.db.Pack.Compile([]byte(flow))
	check(t, err)
	var graph obj
	check(t, json.Unmarshal(plan.Graph(), &graph))
	id := l.call("bob", "drafts", obj{"graph": graph}, 200)["id"].(string)
	path := "drafts/" + id
	start := func(n int) (string, string) {
		l.call("bob", path+"/versions", obj{"action": "save", "baseRevision": n, "parent": n - 1}, 200)
		snap := l.call("bob", path+"/versions", obj{"action": "read", "version": n}, 200)
		data, e := json.Marshal(snap["graph"])
		check(t, e)
		release, e := l.db.Publish(ctx, l.scope, rand.Text(), data, snap["lockDigest"].(string))
		check(t, e)
		if release.Digest != snap["digest"] {
			t.Fatal("release drift")
		}
		run, e := l.db.Start(ctx, l.scope, rand.Text(), release.ID, rand.Text(), obj{"defect": false})
		check(t, e)
		return run.ID, release.ID
	}
	old, first := start(1)
	op := obj{"op": "insertBefore", "id": "cleared", "incoming": []obj{{"source": "log", "outcome": "ok"}}, "node": obj{"id": "review", "kind": "task", "uses": "text.echo@1.0.0", "edges": obj{"ok": "cleared"}, "bind": obj{"text": "reviewed"}}}
	l.call("bob", path+"/patch", obj{"baseRevision": 1, "operations": []obj{op}}, 200)
	next, second := start(2)
	if first == second {
		t.Fatal("release collapsed")
	}
	worker := l.scope
	worker.Actor = "worker"
	worker.Pool = "echo"
	apply := func(run, text string) {
		var f store.Result
		check(t, l.admin.QueryRow(ctx, "SELECT run_id,id,dispatch_id FROM wf.tasks WHERE ns=$1 AND run_id=$2 AND state='QUEUED'", l.scope.Namespace, run).Scan(&f.Run, &f.Task, &f.Dispatch))
		lease, e := l.db.Claim(ctx, worker, rand.Text(), f.Task, f.Dispatch)
		check(t, e)
		f.Epoch = lease.Epoch
		f.Attempt = lease.Attempt
		f.Status = "success"
		f.Payload = obj{"text": text}
		check(t, l.db.Apply(ctx, worker, rand.Text(), f))
	}
	apply(old, "inspected")
	apply(next, "inspected")
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
	l.count("visits WHERE ns=$1 AND node='review'", 1)
	apply(next, "reviewed")
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 2)
	for run, rel := range map[string]string{old: first, next: second} {
		if l.call("john", "studio/runs/"+run, nil, 200)["release"] != rel {
			t.Fatal("release changed")
		}
	}
}

func TestVersionAuthority(t *testing.T) {
	l := versionLab(t)
	l.db.Pack = nil
	l.api = AccessHandler(l.db, l.scope, nil)
	_, g := l.forkGraph()
	id := l.call("bob", "drafts", obj{"graph": g}, 200)["id"].(string)
	path := "drafts/" + id + "/versions"
	s := l.sessions["bob"]
	r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path, strings.NewReader(`{"action":"save","baseRevision":1,"parent":0}`))
	r.Header.Set("Cookie", "__Host-tessora="+s.Token)
	r.Header.Set("Idempotency-Key", "csrf")
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cookie write without CSRF", w.Code)
	}
	l.count("workflow_version WHERE ns=$1", 0)
	l.call("bob", path, obj{"action": "save", "baseRevision": 1, "parent": 0}, 200)
	cmd := store.VersionCommand{Action: "restore", Version: 1}
	restore := func() (any, error) {
		return l.db.Versions(t.Context(), l.scope, store.Credentials{Token: s.Token}, id, "retry", cmd)
	}
	_, e := restore()
	check(t, e)
	digest, e := registry.TextDigest()
	check(t, e)
	l.call("john", "registry", obj{"action": "revoke", "digest": digest}, 200)
	if out, e := restore(); e != store.ErrDenied || out != nil {
		t.Fatal("receipt bypassed revocation", e)
	}
	l.call("bob", path, obj{"action": "read", "version": 1}, 403)
	l.call("bob", path, obj{"action": "restore", "version": 1}, 403)
	l.count("draft WHERE ns=$1", 2)
	imported := l.call("bob", "drafts/import", obj{"format": "n8n", "source": `{"nodes":[],"connections":{}}`}, 200)
	l.call("bob", "drafts/"+imported["id"].(string)+"/versions", obj{"action": "save", "baseRevision": 1, "parent": 0}, 403)
}

// A compatible reader may revalidate an older version but cannot silently
// append to that history. Restoring creates an independent lineage.
func TestVersionPackUpgrade(t *testing.T) {
	l := versionLab(t)
	_, g := l.forkGraph()
	id := l.call("bob", "drafts", obj{"graph": g}, 200)["id"].(string)
	path := "drafts/" + id + "/versions"
	cmd := obj{"action": "save", "parent": 0, "baseRevision": 1}
	old := l.call("bob", path, cmd, 200)
	decl := l.db.Pack.Studio()
	decl.Version = "2.0.0"
	pack, e := domainpack.New(decl, nil, l.db.Pack.Proposal, l.db.Pack.Compile, "")
	check(t, e)
	l.db.Pack = pack
	l.api = AccessHandler(l.db, l.scope, nil)
	if l.call("bob", path, obj{"action": "list"}, 200)["restoreOnly"] != true {
		t.Fatal("upgrade not identified")
	}
	conflict := l.call("bob", path, obj{"action": "save", "parent": 1, "baseRevision": 1}, 409)
	if conflict["code"] != "VERSION_REQUIRES_NEW_DRAFT" {
		t.Fatal(conflict)
	}
	l.call("bob", "drafts/"+id+"/patch", obj{"baseRevision": 1, "operations": []obj{}, "layout": obj{"zoom": 1.7}}, 200)
	l.call("bob", path, obj{"action": "copy", "baseRevision": 1, "parent": 1}, 409)
	c := store.Credentials{Token: l.sessions["bob"].Token}
	copyCurrent := func() string {
		result, e := l.db.Versions(t.Context(), l.scope, c, id, "copy", store.VersionCommand{Action: "copy", BaseRevision: 2, Parent: 1})
		check(t, e)
		b, e := json.Marshal(result)
		check(t, e)
		var receipt obj
		check(t, json.Unmarshal(b, &receipt))
		return receipt["id"].(string)
	}
	clone := copyCurrent()
	if clone == id || clone != copyCurrent() {
		t.Fatal("copy retry")
	}
	copied := l.call("bob", "drafts/"+clone, nil, 200)
	if copied["layout"].(obj)["zoom"] != 1.7 || copied["disabled"] != true {
		t.Fatal("lost edits")
	}
	l.call("bob", "drafts/"+clone+"/versions", cmd, 200)
	restored := l.call("bob", path, obj{"action": "restore", "version": 1}, 200)
	if restored["disabled"] != true || restored["id"] == id {
		t.Fatal("implicit migration")
	}
	next := l.call("bob", "drafts/"+restored["id"].(string)+"/versions", cmd, 200)
	if next["digest"] != old["digest"] || next["contentDigest"] == old["contentDigest"] {
		t.Fatal("lost edition binding")
	}
	l.exec("UPDATE wf.workflow_version SET lockfile='{}' WHERE ns=$1 AND draft_id=$2", id)
	l.call("bob", path, obj{"action": "restore", "version": 1}, 409)
	l.count("draft WHERE ns=$1", 3)
}
