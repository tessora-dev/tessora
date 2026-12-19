package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"example.com/tessora/internal/store"
)

// Mirror the conditional layers of cmd/server. The inventory also pins the
// composition sources so that a changed mount requires a fresh review.
func TestRouteParity(t *testing.T) {
	var inv struct {
		Prefixes   []string
		Operations []struct{ Method, Path, Operation, Group string }
	}
	raw, err := os.ReadFile("../../design/phase1/routes.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &inv))
	l := agents(t)
	core := Handler(l.db, map[string]store.Principal{"test": l.scope})
	workers, err := l.broker.AgentHandler(t.Context(), map[string]string{"worker": "agent"})
	check(t, err)
	base := "/v1/namespaces/{namespace}/"
	agentsMux := http.NewServeMux()
	agentsMux.Handle(base+"agent/", workers)
	agentsMux.Handle("/", core)
	identity := http.NewServeMux()
	for _, prefix := range inv.Prefixes {
		identity.Handle(base+prefix, l.api)
	}
	identity.Handle("/", agentsMux)
	full := http.NewServeMux()
	full.Handle("POST "+base+"signals", ShipmentHandler(l.db, l.scope, "shipment", nil))
	full.Handle("/", identity)
	stage := StagingHandler(l.db)
	probe := func(h http.Handler, method, path, token string, status int, pattern string) {
		t.Helper()
		url := strings.NewReplacer("{namespace}", l.scope.Namespace, "{id}", "missing").Replace(path)
		r := httptest.NewRequest(method, url, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || r.Pattern != pattern {
			t.Fatalf("%s %s got %d %q want %d %q", method, path, w.Code, r.Pattern, status, pattern)
		}
		if pattern != "" && status >= 400 {
			var e struct{ Code, Message, CorrelationID string }
			if json.Unmarshal(w.Body.Bytes(), &e) != nil || e.Code == "" || e.CorrelationID == "" || e.Message == "" {
				t.Fatal("missing rejection envelope", path)
			}
		}
	}
	for _, op := range inv.Operations {
		for _, h := range []http.Handler{stage, core, full} {
			if op.Group == "absent" || (h != full && op.Group != "execution") {
				probe(h, op.Method, op.Path, "", 404, "")
				continue
			}
			pattern := op.Method + " " + op.Path
			probe(h, op.Method, op.Path, "", 401, pattern)
			if h == full && op.Method == "POST" {
				token := map[string]string{"identity": l.sessions["john"].Token, "execution": "test", "agent": "worker", "shipment": "shipment"}[op.Group]
				status := 422
				if op.Group == "shipment" {
					status = 403
				}
				probe(h, op.Method, op.Path, token, status, pattern)
			}
		}
	}
	probe(full, "GET", base+"executions/{id}", "test", 404, "GET "+base+"executions/{id}")
	probe(full, "GET", base+"human-tasks", l.sessions["john"].Token, 200, "GET "+base+"human-tasks")
	t.Logf("tested %d declarations against staging, minimal and full mounts", len(inv.Operations))
}
