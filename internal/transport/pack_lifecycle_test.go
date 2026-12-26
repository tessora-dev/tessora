package transport

import (
	"bytes"
	"crypto/rand"
	"errors"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
)

func managedLab(t *testing.T) *lab {
	l := versionLab(t)
	r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/registry/packs", nil)
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, r)
	if w.Code != 404 {
		t.Fatal("registration enabled by default", w.Code)
	}
	var e error
	l.db.PackCatalog, e = packs.Catalog()
	check(t, e)
	l.db.Pack, e = packs.Load("maintenance")
	check(t, e)
	check(t, l.db.AdoptPack(t.Context(), l.scope))
	l.api = AccessHandler(l.db, l.scope, nil)
	return l
}

func TestPackLifecycle(t *testing.T) {
	l := managedLab(t)
	ctx, p := t.Context(), l.scope
	const path = "registry/packs"
	status := obj{"action": "status"}
	l.call("bob", path, status, 403)
	for _, user := range []string{"bob", "john"} {
		if (l.call(user, "capabilities", nil, 200)["packManagement"] == true) != (user == "john") {
			t.Fatal("capability", user)
		}
	}
	initial := l.call("john", path, status, 200)
	if len(initial["editions"].([]any)) != 3 || initial["editions"].([]any)[2].(map[string]any)["selector"] != "maintenance@1.2.0" {
		t.Fatal(initial)
	}
	l.call("john", path, obj{"action": "stage", "actor": "john"}, 422)
	plain := l.db
	plain.PackCatalog = nil
	if plain.CheckPack(ctx, p) == nil {
		t.Fatal("unmanaged reader accepted")
	}
	other := p
	other.Tenant = "other"
	if l.db.CheckPack(ctx, other) == nil {
		t.Fatal("tenant state leaked")
	}
	publish := func(file string) string {
		raw, e := os.ReadFile("../../examples/maintenance/pack/" + file)
		check(t, e)
		raw = bytes.Replace(raw, []byte("namespace: lab"), []byte("namespace: "+p.Namespace), 1)
		plan, e := l.db.Pack.Compile(raw)
		check(t, e)
		rel, e := l.db.Publish(ctx, p, rand.Text(), raw, plan.LockDigest())
		check(t, e)
		return rel.ID
	}
	_, g := l.forkGraph()
	id := l.call("bob", "drafts", obj{"graph": g}, 200)["id"].(string)
	l.call("bob", "drafts/"+id+"/versions", obj{"action": "save", "parent": 0, "baseRevision": 1}, 200)
	old := publish("inspection.yaml")
	before := l.db
	upgraded := l.db
	var e error
	upgraded.Pack, e = packs.Load("maintenance@1.1.0")
	check(t, e)
	if !errors.Is(upgraded.AdoptPack(ctx, p), kernel.ErrConflict) {
		t.Fatal("unstaged boot")
	}
	m := upgraded.Pack.Manifest()
	stage := obj{"action": "stage", "revision": 1, "target": "procurement@1.0.0", "pin": m.Digest}
	l.call("john", path, stage, 404)
	stage["target"] = m.Selector
	stage["pin"] = strings.Repeat("0", 64)
	l.call("john", path, stage, 409)
	stage["pin"] = m.Digest
	l.call("john", path, stage, 200)
	l.call("john", path, stage, 409)
	l.call("john", path, obj{"action": "cancel", "revision": 2}, 200)
	if upgraded.AdoptPack(ctx, p) == nil {
		t.Fatal("cancel ignored")
	}
	key := rand.Text()
	retry := func(pin string) error {
		_, e := l.db.ManagePacks(ctx, p, store.Credentials{Token: l.sessions["john"].Token}, key, store.PackCommand{Action: "stage", Revision: 3, Target: m.Selector, Pin: pin})
		return e
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- retry(m.Digest) }()
	}
	check(t, <-results)
	check(t, <-results)
	if !errors.Is(retry("wrong"), store.ErrReused) {
		t.Fatal("reused key")
	}
	check(t, l.db.AdoptPack(ctx, p))
	check(t, upgraded.AdoptPack(ctx, p))
	l.count("pack_event WHERE ns=$1", 5)
	if before.CheckPack(ctx, p) == nil {
		t.Fatal("stale host allowed")
	}
	l.db = upgraded
	l.api = AccessHandler(l.db, l.scope, nil)
	copyDraft := func() (any, error) {
		return l.db.Versions(ctx, p, store.Credentials{Token: l.sessions["bob"].Token}, id, "copy", store.VersionCommand{Action: "copy", Parent: 1, BaseRevision: 1})
	}
	_, e = copyDraft()
	check(t, e)
	_, e = copyDraft()
	check(t, e)
	l.count("draft WHERE ns=$1", 2)
	digest, e := registry.TextDigest()
	check(t, e)
	l.call("john", "registry", obj{"action": "revoke", "digest": digest}, 200)
	if r, err := copyDraft(); r != nil || err != store.ErrDenied {
		t.Fatal("copied after revocation", err)
	}
	run, e := l.db.Start(ctx, p, rand.Text(), old, rand.Text(), obj{"defect": false})
	check(t, e)
	if run.Status != "COMPLETED" {
		t.Fatal(run)
	}
	prior := before.Pack.Manifest()
	down := obj{"action": "stage", "revision": 5, "target": prior.Selector, "pin": prior.Digest}
	l.call("john", path, down, 200)
	latest := publish("inspection-v11.yaml")
	run, e = l.db.Start(ctx, p, rand.Text(), latest, rand.Text(), obj{"defect": false, "overdue": true})
	check(t, e)
	if run.Status != "REJECTED" {
		t.Fatal(run)
	}
	if !errors.Is(before.AdoptPack(ctx, p), kernel.ErrConflict) {
		t.Fatal("stale preflight accepted")
	}
	down["action"] = "preview"
	down["revision"] = 6
	if r := l.call("john", path, down, 200); r["unsupported"] != float64(1) {
		t.Fatal(r)
	}
	admin := p
	admin.Role = "release-admin"
	check(t, l.db.Retire(ctx, admin, latest, rand.Text()))
	// Retirement alone cannot strand a run that still needs the new reader.
	l.exec("UPDATE wf.runs SET state='INCIDENT' WHERE ns=$1 AND id=$2", run.ID)
	if !errors.Is(before.AdoptPack(ctx, p), kernel.ErrConflict) {
		t.Fatal("stranded incident")
	}
	l.exec("UPDATE wf.runs SET state='REJECTED' WHERE ns=$1 AND id=$2", run.ID)
	check(t, before.AdoptPack(ctx, p))
	l.count("pack_event WHERE ns=$1", 7)
	if upgraded.CheckPack(ctx, p) == nil {
		t.Fatal("stale host after rollback")
	}
	check(t, before.CheckPack(ctx, p))
}

func TestPackNativeEffect(t *testing.T) {
	l := newPurchase(t)
	l.act("may", "order", "", 200)
	db := l.db
	var err error
	db.PackCatalog, err = packs.Catalog()
	check(t, err)
	l.count("releases WHERE ns=$1 AND graph->>'kind'='NativeService'", 1)
	ctx := t.Context()
	wrong := db
	wrong.Application = nil
	if !errors.Is(wrong.AdoptPack(ctx, l.scope), kernel.ErrConflict) {
		t.Fatal("missing native adapter")
	}
	wrong.Application = db.Application
	wrong.Pack, err = packs.Load("maintenance")
	check(t, err)
	if !errors.Is(wrong.AdoptPack(ctx, l.scope), kernel.ErrConflict) {
		t.Fatal("wrong pack")
	}
	check(t, db.AdoptPack(ctx, l.scope))
	check(t, db.AdoptPack(ctx, l.scope))
	l.exec("UPDATE wf.releases SET lockfile='{}' WHERE ns=$1 AND graph->>'kind'='NativeService'")
	if !errors.Is(db.AdoptPack(ctx, l.scope), kernel.ErrConflict) {
		t.Fatal("changed native lock")
	}
	l.count("pack_event WHERE ns=$1", 1)
}
