package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"example.com/tessora/examples/newchat"
	shipmentadapter "example.com/tessora/examples/shipment"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"example.com/tessora/internal/workload"
)

// Exercise the same conditional assembly as cmd/server and compare both directions.
func TestRouteParity(t *testing.T) {
	var inv struct {
		Operations []struct{ Method, Path, Operation, Group string }
	}
	raw, err := os.ReadFile("../../design/phase1/routes.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &inv))
	var profile struct {
		Profile    string
		Groups     map[string][]string
		Deprecated []struct{ Method, Path, Operation string }
		Retired    []struct{ Method, Path, Operation string }
	}
	raw, err = os.ReadFile("../../profiles/legacy-supported-v4.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &profile))
	if profile.Profile != "legacy-supported-v4" || len(profile.Deprecated) != 1 || len(profile.Retired) != 4 || len(inv.Operations) != 44 {
		t.Fatal("unexpected profile")
	}
	// ADR 007: the worker HTTP binding. The snapshot still lists these four.
	retired := map[string]bool{}
	for _, r := range profile.Retired {
		retired[r.Method+" "+r.Path+" "+r.Operation] = true
	}
	for _, name := range []string{"claimWorkerTask", "renewWorkerTask", "claimAgent", "completeAgent"} {
		found := false
		for key := range retired {
			found = found || strings.HasSuffix(key, " "+name)
		}
		if !found || len(retired) != 4 {
			t.Fatal("unexpected retirement", name)
		}
	}
	supported := map[string]string{}
	for group, ops := range profile.Groups {
		for _, op := range ops {
			if _, exists := supported[op]; exists {
				t.Fatal("duplicate operation", op)
			}
			supported[op] = group
		}
	}
	if len(supported) != 39 {
		t.Fatal("supported operation count", len(supported))
	}
	l := agents(t)
	l.api = AccessWithAdapter(l.db, l.scope, nil, newchat.Card)
	core := Handler(l.db, map[string]store.Principal{"test": l.scope})
	base := "/v1/namespaces/{namespace}/"
	full := MountAPI(core, l.api, SignalHandler(l.db, l.scope, "shipment", nil, "shipment", shipmentadapter.Handler))
	var actual, expected []string
	for _, h := range []http.Handler{core, l.api, full} {
		for _, pattern := range h.(*apiMux).patterns {
			if pattern != "/" {
				actual = append(actual, pattern)
			}
		}
	}
	for _, op := range inv.Operations {
		if op.Group != "absent" && !retired[op.Method+" "+op.Path+" "+op.Operation] {
			expected = append(expected, op.Method+" "+op.Path)
		}
	}
	var exclusions struct{ Excluded []string }
	raw, err = os.ReadFile("../../design/phase2/routes.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &exclusions))
	for _, pattern := range exclusions.Excluded {
		if strings.HasPrefix(pattern, "GET "+base+"studio/") {
			expected = append(expected, pattern)
		}
	}
	slices.Sort(actual)
	slices.Sort(expected)
	if !slices.Equal(actual, expected) {
		t.Fatalf("mounted route drift\ngot %q\nwant %q", actual, expected)
	}
	stage := StagingHandler(l.db, workload.Cell{Tenant: "acme", Namespace: "staging"})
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
	mounted := map[http.Handler]int{}
	gone := 0
	for _, op := range inv.Operations {
		if retired[op.Method+" "+op.Path+" "+op.Operation] {
			// No handler in any composition, with every credential that
			// the lab holds and with none. A well formed body changes nothing.
			if op.Group != "execution" && op.Group != "agent" {
				t.Fatal("unexpected retirement", op)
			}
			for _, h := range []http.Handler{stage, core, full} {
				for _, token := range []string{"", "test", "worker", l.sessions["john"].Token} {
					probe(h, op.Method, op.Path, token, 404, "")
				}
			}
			gone++
			continue
		}
		if op.Group == "absent" {
			d := profile.Deprecated[0]
			if d.Operation != "resolveIncident" || op.Method != d.Method || op.Path != d.Path || op.Operation != d.Operation {
				t.Fatal("unexpected deprecation", op)
			}
		} else {
			if group, ok := supported[op.Operation]; !ok || group != op.Group {
				t.Fatal("unexpected group", op)
			}
			delete(supported, op.Operation)
		}
		for _, h := range []http.Handler{stage, core, full} {
			if op.Group == "absent" || (h != full && op.Group != "execution") {
				probe(h, op.Method, op.Path, "", 404, "")
				continue
			}
			pattern := op.Method + " " + op.Path
			probe(h, op.Method, op.Path, "", 401, pattern)
			mounted[h]++
			if h == full && op.Method == "POST" {
				token := map[string]string{"identity": l.sessions["john"].Token, "execution": "test", "shipment": "shipment"}[op.Group]
				status := 422
				if op.Group == "shipment" {
					status = 403
				}
				probe(h, op.Method, op.Path, token, status, pattern)
			}
		}
	}
	if len(supported) != 0 || gone != 4 || mounted[stage] != 5 || mounted[core] != 5 || mounted[full] != 39 {
		t.Fatal("unexpected route coverage", supported, mounted)
	}
	// A valid old command must still find no handler, even with credentials.
	for _, action := range []string{"reconcile", "retry", "cancel", "migrate"} {
		body, err := json.Marshal(map[string]any{"action": action, "evidenceId": "review", "revision": 1})
		check(t, err)
		var legacy map[string]any
		if !registry.Decode("resolveIncident", body, &legacy) {
			t.Fatal("legacy input rejected", action)
		}
		url := "/v1/namespaces/" + l.scope.Namespace + "/incidents/missing/resolve"
		req := httptest.NewRequest("POST", url, strings.NewReader(string(body)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+l.sessions["john"].Token)
		req.Header.Set("Idempotency-Key", "legacy-"+action)
		w := httptest.NewRecorder()
		full.ServeHTTP(w, req)
		if w.Code != 404 || req.Pattern != "" {
			t.Fatalf("deprecated %s matched %q status %d", action, req.Pattern, w.Code)
		}
	}
	t.Logf("legacy-supported-v4 mounts staging=%d minimal=%d full=%d, four retired operations and four authenticated deprecated commands unmounted", mounted[stage], mounted[core], mounted[full])
	probe(full, "GET", base+"executions/{id}", "test", 404, "GET "+base+"executions/{id}")
	probe(full, "GET", base+"human-tasks", l.sessions["john"].Token, 200, "GET "+base+"human-tasks")
	probePatchDraft(t)
	t.Logf("tested %d declarations against staging, minimal and full mounts", len(inv.Operations))
}

// The legacy contract omits both patchDraft errors. Keep the same authorized
// request for both probes so only the keyed request can reach compilation.
func probePatchDraft(t *testing.T) {
	t.Helper()
	var evidence struct {
		ObservedErrors map[string]map[string]map[string]obj
	}
	raw, err := os.ReadFile("../../design/phase2/routes.json")
	check(t, err)
	check(t, json.Unmarshal(raw, &evidence))
	want := evidence.ObservedErrors["patchDraft"]["422"]
	l := studioLab(t)
	digest, err := registry.TextDigest()
	check(t, err)
	l.call("john", "registry", obj{"action": "install", "digest": digest}, 200)
	_, g := l.forkGraph()
	draft := l.call("bob", "drafts", obj{"graph": g}, 200)
	path := "drafts/" + draft["id"].(string)
	patch := obj{"baseRevision": 1, "operations": []obj{{"op": "removeNode", "id": "echo"}}}
	body, err := json.Marshal(patch)
	check(t, err)
	req := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/"+path+"/patch", strings.NewReader(string(body)))
	req.Header.Set("Authorization", "Bearer "+l.sessions["bob"].Token)
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, req)
	var rejected obj
	check(t, json.Unmarshal(w.Body.Bytes(), &rejected))
	id, _ := rejected["correlationId"].(string)
	if w.Code != 422 || id == "" {
		t.Fatal("expected 422 with a correlation ID")
	}
	rejected["correlationId"] = "<generated>"
	if !reflect.DeepEqual(rejected, want["missingKey"]) {
		t.Fatal("patchDraft missing-key error changed", rejected)
	}
	if got := l.call("bob", path+"/patch", patch, 422); !reflect.DeepEqual(got, want["missingTarget"]) {
		t.Fatal("patchDraft compiler diagnostic changed", got)
	}
	if l.call("bob", path, nil, 200)["revision"] != 1.0 {
		t.Fatal("rejected patch advanced revision")
	}
}
