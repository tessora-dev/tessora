package sdk

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClaimConflictDisposition(t *testing.T) {
	for _, tc := range []struct {
		body     string
		terminal bool
	}{
		{`{"code":"STALE_LEASE"}`, true}, {`{"code":"KEY_REUSED"}`, true},
		{`{"code":"REVISION_CONFLICT"}`, false}, {`{}`, false}, {"", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(409); _, _ = w.Write([]byte(tc.body)) }))
		w := Worker{API: srv.URL, Namespace: "lab"}
		status, err := w.call(t.Context(), "task/claim", "key", Object{}, new(lease))
		srv.Close()
		if err == nil || (status == 409) != tc.terminal {
			t.Fatalf("body %q: status=%d, err=%v", tc.body, status, err)
		}
	}
}
