package retention

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRetentionBoundary(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path == "/redirect" {
			t.Error("unexpected redirect")
			return
		}
		if r.Header.Get("Authorization") != "Bearer fake" {
			t.Error("missing session")
		}
		http.Redirect(w, r, "/redirect", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	j := Job{Endpoint: srv.URL, Namespace: "lab", Tail: "tail", Reference: "OPS-30", Revision: 1, Keep: 0, Limit: 1, Target: strings.Repeat("a", 64)}
	if e := j.Run(t.Context(), srv.Client().Transport, "fake", nil); e == nil || !strings.Contains(e.Error(), "307") {
		t.Fatal(e)
	}
	for _, change := range []func(*Job){
		func(q *Job) { q.Endpoint = "http://example.invalid" },
		func(q *Job) { q.Namespace = ".." },
		func(q *Job) { q.Tail = "../foreign" },
		func(q *Job) { q.Limit = 257 },
		func(q *Job) { q.Keep = -1 },
		func(q *Job) { q.Target = "bad" },
		func(q *Job) { q.Endpoint += "/unexpected" },
	} {
		q := j
		change(&q)
		if e := q.Run(t.Context(), srv.Client().Transport, "fake", nil); e == nil {
			t.Fatal("accepted invalid job")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if j.Run(ctx, srv.Client().Transport, "fake", nil) != context.Canceled || calls.Load() != 1 {
		t.Fatal("unexpected request")
	}
}
