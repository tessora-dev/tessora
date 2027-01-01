package transport

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"example.com/tessora/examples/packs"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

// The operations of the process management module are mounted only on a
// store that the binary registered the module on (ADR 008, item 35). The
// operations of the core are mounted either way.
func TestModuleOperations(t *testing.T) {
	p, err := packs.Load("procurement")
	check(t, err)
	core := store.Store{Pack: p, WorkflowRecovery: true, ReconciliationKey: strings.Repeat("0", 64)}
	scope := store.Principal{Tenant: "test", Namespace: "lab"}
	module := []string{"GET human-tasks", "GET human-tasks/one", "POST human-tasks/one/claim", "POST human-tasks/one/decisions", "POST human-tasks/one/action-sessions", "POST registry/incidents", "POST registry/effects"}
	always := []string{"GET capabilities", "GET cases/one", "POST cases", "POST registry/runs/one/recovery", "GET artifacts/one"}
	for name, db := range map[string]store.Store{"core": core, "bpm": bpm.Install(core)} {
		for _, route := range append(module[:len(module):len(module)], always...) {
			method, path, _ := strings.Cut(route, " ")
			rr := httptest.NewRecorder()
			AccessHandler(db, scope, nil).ServeHTTP(rr, httptest.NewRequest(method, "/v1/namespaces/lab/"+path, nil))
			// Without credentials a mounted operation answers 401.
			want := 401
			if name == "core" && slices.Contains(module, route) {
				want = 404
			}
			if rr.Code != want {
				t.Fatalf("%s %s: status %d want %d", name, route, rr.Code, want)
			}
		}
		operator := httptest.NewRecorder()
		OperatorHandler(db, scope, nil, nil).ServeHTTP(operator, httptest.NewRequest("POST", "/v1/namespaces/lab/registry/incidents", nil))
		if want := map[string]int{"core": 404, "bpm": 401}[name]; operator.Code != want {
			t.Fatalf("%s operator incidents: status %d want %d", name, operator.Code, want)
		}
	}
	// A binary's own registration is kept, and the store that was passed in
	// is not changed.
	own := func(context.Context, store.Store, store.Request) (any, error) { return nil, store.ErrDenied }
	custom := bpm.Install(store.Store{Operations: map[string]store.Operation{"decide": own}})
	if _, err := custom.Operations["decide"](t.Context(), custom, store.Request{}); err != store.ErrDenied {
		t.Fatalf("own operation replaced: %v", err)
	}
	if core.Operations != nil || core.Waits != nil || core.Cases != nil {
		t.Fatal("Install changed its argument")
	}
	if custom.Waits["human"] == nil || custom.Cases == nil || custom.Operations["reviewIncidents"] == nil {
		t.Fatal("module not registered")
	}
}
