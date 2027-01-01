package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/tessora/examples/newchat"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

func TestNewChatRoutes(t *testing.T) {
	db := bpm.Install(store.Store{})
	scope := store.Principal{Namespace: "lab"}
	for _, tc := range []struct {
		name    string
		handler http.Handler
		want    int
	}{
		{"default", AccessHandler(db, scope, nil), 404},
		{"disabled", AccessWithAdapter(db, scope, nil, nil), 404},
		{"enabled", AccessWithAdapter(db, scope, nil, newchat.Card), 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := func(method, path string, want int) {
				t.Helper()
				w := httptest.NewRecorder()
				tc.handler.ServeHTTP(w, httptest.NewRequest(method, "/v1/namespaces/lab/"+path, nil))
				if w.Code != want {
					t.Errorf("%s %s got %d, want %d", method, path, w.Code, want)
				}
			}
			probe("GET", "human-tasks/id", 401)
			probe("GET", "newchat/cards/id", tc.want)
			for _, action := range []string{"action-sessions", "claim", "decisions"} {
				probe("POST", "newchat/cards/id/"+action, tc.want)
			}
		})
	}
}
