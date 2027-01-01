package transport

import (
	"crypto/rand"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func (l *lab) page(id string, cmd obj, want int) obj {
	l.t.Helper()
	return l.call("ops", "registry/runs/"+id+"/recovery", cmd, want)
}
func batchCmd(page obj, keep, limit int) obj {
	return obj{"action": "compactBatch", "reference": "OPS-29", "reason": "history_limit", "target": page["target"], "revision": page["revision"], "keep": keep, "limit": limit}
}
func TestChainPages(t *testing.T) {
	l := operatorLab(t)
	root, mid, tail := l.chainFixture()
	pages := obj{"action": "segments", "limit": 1, "from": 1}
	p := l.page(mid, pages, 200)
	if p["root"] != root || p["latest"] != tail || p["lastGeneration"] != float64(2) || p["segments"].([]any)[0].(obj)["id"] != mid || p["more"] != true {
		t.Fatal(p)
	}
	l.page(tail, batchCmd(p, 0, 1), 409)
	cursor := p["cursor"].(string)
	last := l.page(root, obj{"action": "segments", "limit": 5, "cursor": cursor}, 200)
	if last["more"] != false || last["segments"].([]any)[0].(obj)["id"] != tail {
		t.Fatal(last)
	}
	l.page(tail, obj{"action": "events", "limit": 1, "cursor": cursor}, 409)
	l.page(tail, obj{"action": "segments", "limit": 1, "cursor": cursor + "A"}, 409)
	l.page(tail, obj{"action": "segments", "limit": 1, "from": 0, "cursor": cursor}, 422)
	l.page(root, obj{"action": "events", "limit": 256, "through": 3}, 409)
	l.page(root, obj{"action": "events", "limit": 257}, 422)
	l.page(root, obj{"action": "trace", "limit": 1}, 422)
	l.call("john", "registry/runs/"+mid+"/recovery", pages, 403)
	other := operatorLab(t)
	other.page(mid, pages, 404)
	events := l.page(mid, obj{"action": "events", "limit": 256}, 200)
	b, _ := json.Marshal(events)
	if strings.Contains(string(b), "first-secret") || strings.Contains(string(b), "initiator") || events["more"] != false {
		t.Fatal(events)
	}
	poll := obj{"action": "events", "limit": 256, "cursor": events["cursor"]}
	if l.page(tail, poll, 200)["events"] != nil {
		t.Fatal("duplicate poll")
	}
	l.finishChain(tail)
	extra := l.page(root, poll, 200)
	if extra["events"] == nil {
		t.Fatal("no new events")
	}
	all := append(events["events"].([]any), extra["events"].([]any)...)
	var got []any
	req := obj{"action": "events", "limit": 3}
	for len(got) < len(all) {
		page := l.page(tail, req, 200)
		got = append(got, page["events"].([]any)...)
		req["cursor"] = page["cursor"]
		if page["more"] == false {
			break
		}
	}
	if !reflect.DeepEqual(all, got) {
		t.Fatal("missing or duplicated events")
	}
	l.page(root, obj{"action": "segments", "from": 1, "through": 1, "limit": 3}, 200)
}
func TestChainCursorAcrossCut(t *testing.T) {
	l := operatorLab(t)
	root := l.startBatch("one", "two", "three").ID
	first := l.page(root, obj{"action": "events", "limit": 256}, 200)
	l.applyItem("two", "success")
	l.applyItem("one", "success")
	next := l.cutBatch(root, 200)["next"].(string)
	after := l.page(next, obj{"action": "events", "cursor": first["cursor"], "limit": 256}, 200)
	want := l.page(root, obj{"action": "events", "limit": 256}, 200)
	if !reflect.DeepEqual(want["events"], append(first["events"].([]any), after["events"].([]any)...)) {
		t.Fatal("cut skipped data")
	}
	other := l.startFlow(undoChild, obj{"text": "different"}).ID
	l.page(other, obj{"action": "events", "cursor": first["cursor"], "limit": 1}, 409)
}

func TestChainBatch(t *testing.T) {
	l := operatorLab(t)
	root, mid, tail := l.chainFixture()
	l.finishChain(tail)
	before := l.chainImages()
	view := obj{"action": "segments", "limit": 1}
	p := l.page(root, view, 200)
	start := batchCmd(p, 0, 1)
	p = l.page(tail, start, 200)
	l.page(tail, start, 409)
	l.page(tail, batchCmd(p, 1, 1), 409)
	l.page(tail, retentionBody(l.chainTrace(mid, 200), 0), 409)
	for i := 0; i < 2; i++ {
		p = l.page(tail, batchCmd(p, 0, 1), 200)
	}
	if p["batch"].(obj)["phase"] != "apply" || l.chainImages() != before {
		t.Fatal(p)
	}
	ctx := t.Context()
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	cmd := store.RecoveryCommand{}
	raw, _ := json.Marshal(batchCmd(p, 0, 1))
	check(t, json.Unmarshal(raw, &cmd))
	broken := l.db
	var prior string
	check(t, l.admin.QueryRow(ctx, "SELECT event_id FROM wf.audit WHERE ns=$1 LIMIT 1", l.scope.Namespace).Scan(&prior))
	broken.ID = func() string { return prior }
	key := rand.Text()
	if _, e := broken.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd); e == nil || l.chainImages() != before {
		t.Fatal("audit did not roll back batch")
	}
	result := make(chan error, 2)
	for range 2 {
		go func() { _, err := l.db.RecoverWorkflow(ctx, l.scope, creds, tail, key, cmd); result <- err }()
	}
	check(t, <-result)
	check(t, <-result)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 1)
	l.count("chain_batch WHERE ns=$1", 4)
	// Replace every client connection and resume solely from the indexed page.
	pool, e := pgxpool.NewWithConfig(ctx, l.db.Pool.Config())
	check(t, e)
	defer pool.Close()
	l.db.Pool = pool
	l.api = AccessHandler(l.db, l.scope, nil)
	p = l.page(mid, view, 200)
	if p["batch"].(obj)["nextGeneration"] != float64(1) {
		t.Fatal(p)
	}
	p = l.page(tail, batchCmd(p, 0, 2), 200)
	if p["batch"].(obj)["phase"] != "done" || p["batch"].(obj)["changed"] != float64(2) {
		t.Fatal(p)
	}
	p = l.page(tail, batchCmd(p, 10000, 4), 200)
	cancel := batchCmd(p, 0, 1)
	delete(cancel, "keep")
	delete(cancel, "limit")
	cancel["action"] = "abortBatch"
	p = l.page(tail, cancel, 200)
	if p["batch"].(obj)["phase"] != "aborted" {
		t.Fatal(p)
	}
	p = l.page(tail, batchCmd(p, 10000, 4), 200)
	p = l.page(tail, batchCmd(p, 10000, 4), 200)
	if p["batch"].(obj)["phase"] != "done" || l.chainImages() != before {
		t.Fatal("lossy restore")
	}
	l.page(tail, start, 409)
	l.page(tail, retentionBody(l.chainTrace(root, 200), 0), 200)
	l.page(tail, batchCmd(p, 1, 2), 409)
}
func TestChainPageEvidence(t *testing.T) {
	l := operatorLab(t)
	root, mid, tail := l.chainFixture()
	l.finishChain(tail)
	view := obj{"action": "segments", "limit": 1}
	p := l.page(root, view, 200)
	l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1")
	l.page(tail, batchCmd(p, 0, 3), 409)
	l.count("chain_batch WHERE ns=$1", 0)
	l.exec("DELETE FROM wf.chain_position WHERE ns=$1")
	if l.db.Rebuild(t.Context(), l.scope) != store.ErrEvidence {
		t.Fatal("startup ignored missing index")
	}
	off := l.db
	off.WorkflowRecovery = false
	if off.Rebuild(t.Context(), l.scope) != store.ErrEvidence {
		t.Fatal("flag-off startup ignored missing index")
	}
	l.page(tail, view, 409)
	tx, e := l.db.Pool.Begin(t.Context())
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(t.Context(), "SELECT set_config('wf.tenant','acme',true), set_config('wf.ns',$1,true)", l.scope.Namespace)
	check(t, e)
	for range 2 {
		_, e = tx.Exec(t.Context(), "SELECT wf.index_chains()")
		check(t, e)
	}
	check(t, tx.Commit(t.Context()))
	check(t, l.db.Rebuild(t.Context(), l.scope))
	l.page(mid, view, 200)
	l.exec("UPDATE wf.history SET payload=payload||'{\"checkpoint\":\"bad\"}' WHERE ns=$1 AND run_id=$2 AND sequence=1", mid)
	resp := l.page(root, view, 409)
	if resp["code"] != "MISSING_EVIDENCE" {
		t.Fatal(resp)
	}
}

// A restored, locally consistent fork with the same root, length and signing
// key must not silently accept the cursor from the discarded branch.
func TestChainCursorFork(t *testing.T) {
	l := operatorLab(t)
	r := l.startFlow(undoChild, obj{"text": "fork"}).ID
	initial := l.page(r, obj{"action": "events", "limit": 1}, 200)
	l.exec("UPDATE wf.history SET id='replacement' WHERE ns=$1 AND run_id=$2 AND sequence=1", r)
	l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,0,id}',to_jsonb('replacement'::text)) WHERE ns=$1 AND id=$2", r)
	// The fork is consistent in its hash chain too.
	l.rechain(r)
	l.page(r, obj{"action": "events", "limit": 1}, 200)
	l.page(r, obj{"action": "events", "limit": 1, "cursor": initial["cursor"]}, 409)
}

func TestChainPageAcrossStorage(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	view := l.page(root, obj{"action": "segments", "limit": 1}, 200)
	events := l.page(root, obj{"action": "events", "limit": 2}, 200)
	p := l.page(tail, batchCmd(view, 0, 4), 200)
	p = l.page(tail, batchCmd(p, 0, 1), 200)
	if p["batch"].(obj)["changed"] != float64(1) {
		t.Fatal(p)
	}
	l.page(root, obj{"action": "segments", "limit": 1, "cursor": view["cursor"]}, 409)
	after := l.page(root, obj{"action": "events", "limit": 2, "cursor": events["cursor"]}, 200)
	if after["events"].([]any)[0].(obj)["sequence"] != float64(3) {
		t.Fatal(after)
	}
	// Stop after a partial rewrite. The latest committed prefix stays readable.
	abort := batchCmd(p, 0, 1)
	abort["action"] = "abortBatch"
	delete(abort, "keep")
	delete(abort, "limit")
	l.page(tail, abort, 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 1)
	l.page(tail, retentionBody(l.chainTrace(root, 200), 2), 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 0)
}

func TestChainFlagOff(t *testing.T) {
	l := operatorLab(t)
	l.db.WorkflowRecovery = false
	root := l.startFlow(undoChild, obj{"text": "plain"}).ID
	l.db.WorkflowRecovery = true
	check(t, l.db.Rebuild(t.Context(), l.scope))
	view := l.page(root, obj{"action": "segments", "limit": 1}, 200)
	if view["root"] != root || view["latest"] != root || view["lastGeneration"] != float64(0) {
		t.Fatal(view)
	}
}

func TestChainBatchContenders(t *testing.T) {
	l := operatorLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	view := l.page(root, obj{"action": "segments", "limit": 1}, 200)
	raw, _ := json.Marshal(batchCmd(view, 0, 1))
	var cmd store.RecoveryCommand
	check(t, json.Unmarshal(raw, &cmd))
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	ready := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-ready
			_, err := l.db.RecoverWorkflow(t.Context(), l.scope, creds, tail, rand.Text(), cmd)
			results <- err
		}()
	}
	close(ready)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || b != kernel.ErrConflict {
		t.Fatalf("wanted success and conflict, got %v %v", a, b)
	}
	l.count("chain_batch WHERE ns=$1 AND next_gen=1", 1)
	l.count("audit WHERE ns=$1 AND action='compactWorkflow'", 1)
}

func TestChainLateEffect(t *testing.T) {
	l, _, _, svc, _ := effectLab(t)
	root, _, tail := l.chainFixture()
	l.finishChain(tail)
	p := l.page(root, obj{"action": "segments", "limit": 1}, 200)
	p = l.page(tail, batchCmd(p, 0, 3), 200)
	if p["batch"].(obj)["phase"] != "apply" {
		t.Fatal(p)
	}
	_, e := l.db.PrepareEffects(t.Context(), svc, tail, steps(l, 1))
	check(t, e)
	l.page(tail, batchCmd(p, 0, 1), 409)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 0)
	l.count("chain_batch WHERE ns=$1", 1)
}
