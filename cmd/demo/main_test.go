package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCanaryRecovery(t *testing.T) {
	for _, tc := range []struct {
		method, token string
		status, want  int
	}{
		{"GET", "", 503, 200}, {"POST", "", 503, 503}, {"GET", "", 403, 403}, {"GET", "lab", 503, 503},
	} {
		calls := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls++
			if calls == 1 {
				w.WriteHeader(tc.status)
			}
		}))
		req, err := http.NewRequest(tc.method, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		ep := endpoint{token: tc.token}
		res, err := ep.do(req)
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != tc.want {
			t.Fatalf("%s %d received %d", tc.method, tc.status, res.StatusCode)
		}
	}
}

func TestHistoryReadAfterFailover(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.ContentLength != 0 {
			t.Error("expected a bodyless history read")
		}
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Write([]byte(`["RUN_COMPLETED"]`))
	}))
	defer server.Close()
	var events []string
	endpoint{url: server.URL}.api("/events", "", nil, &events)
	if len(events) != 1 || events[0] != "RUN_COMPLETED" {
		t.Fatal(events)
	}
}
