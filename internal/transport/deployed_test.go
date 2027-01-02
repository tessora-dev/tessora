package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/tessora/internal/domainpack"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
)

// The deployed operator surface reviews an incident with the same store
// rules as the lab, offers only the basic recovery actions, and mounts no
// procurement route even when a procurement Pack is configured.
func TestDeployedOperator(t *testing.T) {
	l, key := incidentLab(t)
	l.api = OperatorHandler(l.db, l.scope, nil, nil)
	_, failed := l.failedRun("failure")
	list := obj{"action": "list"}
	l.call("peter", reviews, list, 403)
	if len(l.call("ops", reviews, list, 200)["items"].([]any)) != 1 {
		t.Fatal("missing incident")
	}
	recovery := "registry/runs/" + failed.Run + "/recovery"
	if got := l.call("ops", recovery, obj{"action": "status"}, 200); got["status"] != "INCIDENT" {
		t.Fatal(got)
	}
	l.call("john", recovery, obj{"action": "tree"}, 200)
	// The close by one operator is offered here and refused by the store:
	// this composition has the review by two people.
	l.recover("ops", failed.Run, rand.Text(), l.closing(failed.Run), 403)
	l.closed(0)
	approve := l.propose(key, failed.Run)
	l.call("ops", reviews, approve, 403)
	if got := l.call("john", reviews, approve, 200); got["status"] != "FAILED" {
		t.Fatal(got)
	}
	if len(l.call("ops", reviews, list, 200)["items"].([]any)) != 0 {
		t.Fatal("closed incident still listed")
	}
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED' AND actor='john'", 1)
	// Upgrade, traffic and history maintenance are not offered here.
	for _, hidden := range []obj{
		{"action": "setTraffic", "job": "job", "revision": 0, "percent": 5},
		{"action": "stopTraffic", "job": "job"},
		{"action": "autoUpgrade", "job": "job"},
		{"action": "planUpgrade", "release": "release", "reference": "OPS-1"},
		{"action": "trace"},
		{"action": "events", "limit": 8},
	} {
		l.call("ops", recovery, hidden, 404)
	}
	l.call("ops", recovery, obj{"action": "unknown"}, 422)
	if !l.db.Pack.Extensions().Has("procurement.purchase") {
		t.Fatal("fixture no longer carries the procurement extension")
	}
	lab := AccessHandler(l.db, l.scope, nil)
	for _, path := range []string{"cases/case/procurement", "rfqs/rfq/bids/bid", "human-tasks", "registry", "capabilities", "drafts/draft", "studio/", "artifacts/artifact"} {
		probe := func(h http.Handler) (int, string) {
			r := httptest.NewRequest("GET", "/v1/namespaces/"+l.scope.Namespace+"/"+path, nil)
			r.Header.Set("Authorization", "Bearer "+l.sessions["ops"].Token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w.Code, r.Pattern
		}
		if code, pattern := probe(l.api); code != 404 || pattern != "" {
			t.Fatalf("deployed surface mounts %s: %d %q", path, code, pattern)
		}
		if _, pattern := probe(lab); pattern == "" {
			t.Fatalf("the lab no longer mounts %s, so its absence proves nothing", path)
		}
	}
	// Without the deployment's features there is no recovery or review
	// route. The route for worker Runtimes needs no feature: a cell with
	// workers must be able to pause them.
	plain := l.db
	plain.WorkflowRecovery = false
	l.api = OperatorHandler(plain, l.scope, nil, nil)
	for _, path := range []string{reviews, recovery} {
		r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path, bytes.NewReader([]byte(`{"action":"list"}`)))
		w := httptest.NewRecorder()
		l.api.ServeHTTP(w, r)
		if w.Code != 404 || r.Pattern != "" {
			t.Fatal("operator route mounted without recovery", path)
		}
	}
	if got := l.call("ops", "registry/runtimes", obj{"action": "list", "pool": "echo"}, 200); len(got["runtimes"].([]any)) != 0 {
		t.Fatal(got)
	}
	l.call("peter", "registry/runtimes", obj{"action": "list", "pool": "echo"}, 403)
}

type notes struct {
	calls []string
}

func (n *notes) ServeRoute(ctx context.Context, tx pgx.Tx, s store.Subject, r domainpack.Route, id, key string, body json.RawMessage) (any, error) {
	if s.Role != "workflow-operator" {
		return nil, store.ErrDenied
	}
	var scoped string
	if err := tx.QueryRow(ctx, "SELECT current_setting('wf.ns')").Scan(&scoped); err != nil || scoped != s.Namespace {
		return nil, store.ErrDenied
	}
	n.calls = append(n.calls, s.Actor+" "+r.Operation+" "+id+" "+string(body))
	return store.Object{"operation": r.Operation, "id": id}, nil
}

// A Pack declares its routes. The host mounts exactly those, below the
// Pack's own path, and authenticates and audits each call. The transport
// has no code for any particular Pack.
func TestPackRoutes(t *testing.T) {
	l := operatorLab(t)
	add := domainpack.Route{Method: "POST", Path: "cases/{id}/note", Operation: "addNote"}
	read := domainpack.Route{Method: "GET", Path: "cases/{id}/note", Operation: "getNote"}
	declared, err := l.db.Pack.WithRoutes(add, read)
	check(t, err)
	app := &notes{}
	l.db.Pack, l.db.Routes = declared, app
	l.api = OperatorHandler(l.db, l.scope, nil, nil)
	base := "packs/" + declared.ID() + "/"
	if got := l.call("ops", base+"cases/c1/note", obj{"text": "checked"}, 200); got["operation"] != "addNote" || got["id"] != "c1" {
		t.Fatal(got)
	}
	if got := l.call("ops", base+"cases/c1/note", nil, 200); got["operation"] != "getNote" {
		t.Fatal(got)
	}
	l.call("john", base+"cases/c1/note", obj{"text": "refused"}, 403)
	if len(app.calls) != 2 || app.calls[0] != `ops addNote c1 {"text":"checked"}` {
		t.Fatal(app.calls)
	}
	l.count("audit WHERE ns=$1 AND actor='ops' AND action='pack."+declared.ID()+".addNote' AND outcome='allow'", 1)
	l.count("audit WHERE ns=$1 AND actor='john' AND action='pack."+declared.ID()+".addNote' AND outcome='deny'", 1)
	for _, c := range []struct {
		method, path, token string
		want                int
	}{
		{"POST", base + "cases/c1/note", "", 401},
		{"POST", base + "cases/c1/note", "forged", 401},
		{"POST", base + "cases/c1/other", l.sessions["ops"].Token, 404},
		{"POST", "packs/other/cases/c1/note", l.sessions["ops"].Token, 404},
		{"GET", "cases/c1/procurement", l.sessions["ops"].Token, 404},
	} {
		r := httptest.NewRequest(c.method, "/v1/namespaces/"+l.scope.Namespace+"/"+c.path, bytes.NewReader([]byte(`{}`)))
		if c.token != "" {
			r.Header.Set("Authorization", "Bearer "+c.token)
		}
		r.Header.Set("Idempotency-Key", "key")
		w := httptest.NewRecorder()
		l.api.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Fatalf("%s %s got %d want %d", c.method, c.path, w.Code, c.want)
		}
	}
	// A declaration without its application, and an application without
	// the declaration, both stay hidden.
	undeclared := l.db
	undeclared.Pack, err = l.db.Pack.WithRoutes()
	check(t, err)
	if _, err = undeclared.PackRoute(t.Context(), l.scope, store.Credentials{Token: l.sessions["ops"].Token}, add, "c1", "key", nil); err != store.ErrHidden {
		t.Fatal(err)
	}
	unbound := l.db
	unbound.Routes = nil
	l.api = OperatorHandler(unbound, l.scope, nil, nil)
	l.call("ops", base+"cases/c1/note", obj{"text": "nobody"}, 404)
	if len(app.calls) != 2 {
		t.Fatal(app.calls)
	}
}
