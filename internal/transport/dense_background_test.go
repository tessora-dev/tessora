package transport

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/retention"
)

// Build a genuine 029 cursor using the old wire shape and prefix rules.
func TestDenseUpgrade(t *testing.T) {
	l := operatorLab(t)
	l.seedDense(513)
	var key string
	var s kernel.State
	check(t, l.admin.QueryRow(t.Context(), `SELECT cursor_key::text,snapshot FROM wf.chain_position x
 JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(x.tenant,x.ns,x.run_id)
 WHERE x.ns=$1 AND x.run_id='0'`, l.scope.Namespace).Scan(&key, &s))
	oldCursor := func(seq int) string {
		t.Helper()
		proof, e := registry.Digest([]any{"0", s.Events[:seq]})
		check(t, e)
		mark := struct {
			Gen, Seq, End int
			Proof         string
		}{0, seq, -1, proof}
		raw, _ := json.Marshal(mark)
		signed, _ := json.Marshal([]any{"chain-page/v1", "acme", l.scope.Namespace, "ops", "0", "events", mark})
		mac := hmac.New(sha256.New, []byte(key))
		mac.Write(signed)
		return base64.RawURLEncoding.EncodeToString(append(raw, mac.Sum(nil)...))
	}
	// A legacy cursor already at the tail must migrate even on an
	// empty page. Force another cold read to check the returned proof.
	cursor := oldCursor(len(s.Events))
	for range 2 {
		empty := l.page("0", obj{"action": "events", "limit": 1, "cursor": cursor}, 200)
		if empty["more"] != false || empty["events"] != nil || empty["cursor"] == "" {
			t.Fatal(empty)
		}
		cursor = empty["cursor"].(string)
		l.exec("UPDATE wf.runs SET snapshot=snapshot WHERE ns=$1 AND id='0'")
	}
	cursor = oldCursor(19)
	w := denseWalk{l: l, n: 513, seen: 19, cursor: cursor}
	w.page(41)
	w.page(200)
	// A new layout with identical data must revalidate, including null events.
	l.exec("UPDATE wf.runs SET snapshot=snapshot WHERE ns=$1 AND id='0'")
	w.page(100)
	w.page(256)
	l.exec("DELETE FROM wf.history WHERE ns=$1 AND run_id='0' AND sequence=513")
	if l.page("0", obj{"action": "events", "limit": 1, "cursor": w.cursor}, 409)["code"] != "MISSING_EVIDENCE" {
		t.Fatal("missing tail")
	}
}

func TestDenseBackground(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	images := l.chainImages()
	view := obj{"action": "segments", "limit": 1}
	current := l.page(root, view, 200)
	poll := l.page(root, obj{"action": "events", "limit": 1}, 200)
	// Simulate a lost HTTP response *after* the authenticated request committed.
	var drop atomic.Bool
	drop.Store(true)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if drop.Swap(false) {
			rec := httptest.NewRecorder()
			l.api.ServeHTTP(rec, r)
			if rec.Code != 200 {
				t.Errorf("initial batch status %d", rec.Code)
			}
			w.WriteHeader(503)
			return
		}
		l.api.ServeHTTP(w, r)
	}))
	defer srv.Close()
	job := retention.Job{Endpoint: srv.URL, Namespace: l.scope.Namespace, Tail: tail, Target: current["target"].(string),
		Revision: int(current["revision"].(float64)), Reference: "OPS-30", Limit: 1, Keep: 0}
	run := func(ctx context.Context, progress func(retention.Progress)) error {
		return job.Run(ctx, srv.Client().Transport, l.sessions["ops"].Token, progress)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	e := run(ctx, func(p retention.Progress) {
		if p.Changed == 1 {
			cancel()
		}
	})
	if !errors.Is(e, context.Canceled) {
		t.Fatalf("interrupted %v", e)
	}
	l.count("chain_batch WHERE ns=$1", 4)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 1)
	// Restart the job from the original decision without a local checkpoint.
	check(t, run(t.Context(), nil))
	check(t, run(t.Context(), nil))
	l.count("chain_batch WHERE ns=$1", 5)
	l.count("audit WHERE ns=$1 AND action='compactWorkflow'", 5)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 2)
	if l.page(tail, obj{"action": "events", "limit": 1, "cursor": poll["cursor"]}, 200)["events"].([]any)[0].(obj)["sequence"] != float64(2) {
		t.Fatal("cursor drift")
	}
	job.Keep = 2
	job.Target = l.page(root, view, 200)["target"].(string)
	check(t, run(t.Context(), nil))
	if l.chainImages() != images {
		t.Fatal("lossy background restore")
	}
	// A competing abort must not be interpreted as permission to start over.
	job.Keep = 0
	job.Target = l.page(root, view, 200)["target"].(string)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if !errors.Is(run(ctx, func(retention.Progress) { stop() }), context.Canceled) {
		t.Fatal("first check")
	}
	next := l.page(root, view, 200)
	abort := batchCmd(next, 0, 1)
	delete(abort, "limit")
	delete(abort, "keep")
	abort["action"] = "abortBatch"
	abort["reference"] = job.Reference
	l.page(tail, abort, 200)
	if e = run(t.Context(), nil); e == nil || !strings.Contains(e.Error(), "409") {
		t.Fatal("abort fence", e)
	}
	l.exec("UPDATE wf.auth_session SET revoked_at=now() WHERE ns=$1 AND actor='ops'")
	if e = run(t.Context(), nil); e == nil || !strings.Contains(e.Error(), "401") {
		t.Fatal("revocation", e)
	}
	if l.chainImages() != images {
		t.Fatal("unexpected rewrite")
	}
}
