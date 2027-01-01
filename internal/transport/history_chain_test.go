package transport

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
)

// The rule of the hash chain, written out a second time so that a test does
// not check the store with the store's own code: the proof of an event is
// the SHA-256, in hex, of the proof before it followed by the event as
// JSON. The proof before the first event is the hash of a fixed label.
func chainSeed() string {
	sum := sha256.Sum256([]byte("tessora/active-history/v1"))
	return hex.EncodeToString(sum[:])
}

func chainLink(t *testing.T, previous string, ev kernel.Event) string {
	t.Helper()
	raw, err := json.Marshal(ev)
	check(t, err)
	sum := sha256.Sum256([]byte(previous + string(raw)))
	return hex.EncodeToString(sum[:])
}

// rechain writes the proofs of a run's events as the kernel would have, for
// a fixture that builds or edits a history with SQL. It fires no trigger.
func (l *lab) rechain(run string) {
	l.t.Helper()
	ctx := l.t.Context()
	rows, err := l.admin.Query(ctx, "SELECT sequence,id,event_type,payload FROM wf.history WHERE ns=$1 AND run_id=$2 ORDER BY sequence", l.scope.Namespace, run)
	check(l.t, err)
	proof := chainSeed()
	sequences, proofs := []int64{}, []string{}
	for rows.Next() {
		var ev kernel.Event
		check(l.t, rows.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data))
		proof = chainLink(l.t, proof, ev)
		sequences, proofs = append(sequences, int64(ev.Sequence)), append(proofs, proof)
	}
	check(l.t, rows.Err())
	check(l.t, pgx.BeginFunc(ctx, l.admin, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "SET LOCAL session_replication_role=replica"); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `UPDATE wf.history h SET live_prefix=v.proof FROM unnest($3::bigint[],$4::text[]) AS v(sequence,proof)
 WHERE h.ns=$1 AND h.run_id=$2 AND h.sequence=v.sequence`, l.scope.Namespace, run, sequences, proofs)
		return e
	}))
}

// chained checks the hash chain of every run in the lab's namespace with
// the store, and again with a second reading of the rule that is written
// out here. Every event must carry a proof. It returns how many
// runs and events it covered.
func (l *lab) chained() (int, int) {
	l.t.Helper()
	ctx := l.t.Context()
	rows, err := l.admin.Query(ctx, "SELECT id FROM wf.runs WHERE ns=$1 ORDER BY id", l.scope.Namespace)
	check(l.t, err)
	var ids []string
	for rows.Next() {
		var id string
		check(l.t, rows.Scan(&id))
		ids = append(ids, id)
	}
	check(l.t, rows.Err())
	events := 0
	for _, id := range ids {
		got, err := l.db.VerifyHistory(ctx, l.scope, id)
		if err != nil || got.Unproven != 0 || got.Events == 0 || len(got.Head) != 64 {
			l.t.Fatalf("run %s: chain %+v: %v", id, got, err)
		}
		proof := chainSeed()
		history, err := l.admin.Query(ctx, "SELECT sequence,id,event_type,payload,live_prefix FROM wf.history WHERE ns=$1 AND run_id=$2 ORDER BY sequence", l.scope.Namespace, id)
		check(l.t, err)
		n := 0
		for history.Next() {
			var ev kernel.Event
			var stored *string
			check(l.t, history.Scan(&ev.Sequence, &ev.ID, &ev.Type, &ev.Data, &stored))
			proof = chainLink(l.t, proof, ev)
			n++
			if ev.Sequence != n || stored == nil || *stored != proof {
				l.t.Fatalf("run %s: event %d is not a link of the chain", id, ev.Sequence)
			}
		}
		check(l.t, history.Err())
		if n != got.Events || proof != got.Head {
			l.t.Fatalf("run %s: %d events and head %s, the store read %+v", id, n, proof, got)
		}
		events += n
	}
	return len(ids), events
}

// proofOf reads the stored proof of one event.
func (l *lab) proofOf(run string, sequence int) string {
	l.t.Helper()
	var proof string
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT live_prefix FROM wf.history WHERE ns=$1 AND run_id=$2 AND sequence=$3", l.scope.Namespace, run, sequence).Scan(&proof))
	return proof
}

// rewrite changes a history row without firing a trigger, as a restore or
// a replication apply would.
func (l *lab) rewrite(run string, sequence int, set string) {
	l.t.Helper()
	// The identifiers are the lab's own random text.
	l.quiet("UPDATE wf.history SET " + set + " WHERE ns=$1 AND run_id='" + run + "' AND sequence=" + strconv.Itoa(sequence))
}

// Work item 19. Every run, of any length and kind, has a hash chain from
// its first event: a root, the child runs of a map and of a call, and a run
// that ends in an incident. A changed proof, a missing proof and a rewrite
// of the history together with the restart image are each found by the
// check, by the operator's reader and by the next append.
func TestHistoryChain(t *testing.T) {
	l := operatorLab(t)
	ctx := t.Context()
	leaf, err := l.publishChild(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $nodes.first.output.text}}
`)
	check(t, err)
	mid, err := l.publishChild(callRelease(leaf.Digest))
	check(t, err)
	l.startFlow(`- {id: first, kind: map, uses: "release:`+mid.Digest+`", bind: {items: $input.items}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {list: $nodes.first.output.results}}
`, obj{"items": []any{obj{"text": "a"}, obj{"text": "b"}}})
	l.batchTick()
	// While the runs wait, and after each step.
	if runs, _ := l.chained(); runs != 5 {
		t.Fatal("runs while waiting: ", runs)
	}
	for _, text := range []string{"b", "a"} {
		l.applyItem(text, "success")
		l.batchTick()
		l.chained()
	}
	l.batchTick()
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 5)
	l.count("children WHERE ns=$1", 4)
	failed := l.startFlow(undoChild, obj{"text": "failed"})
	l.applyItem("failed", "failure")
	l.count("runs WHERE ns=$1 AND id='"+failed.ID+"' AND state='INCIDENT'", 1)
	short := l.startFlow(undoChild, obj{"text": "short"})
	for range 2 {
		short, err = l.flip(short, rand.Text())
		check(t, err)
	}
	runs, events := l.chained()
	if runs != 7 {
		t.Fatal("runs: ", runs)
	}
	l.count("history WHERE ns=$1 AND live_prefix IS NOT NULL", events)
	l.count("history WHERE ns=$1 AND live_prefix IS NULL", 0)
	l.count("runs WHERE ns=$1 AND snapshot ?| ARRAY['Live','Closed']", 0)
	read := obj{"action": "events", "limit": 32}
	l.page(short.ID, read, 200)
	var count int
	check(t, l.admin.QueryRow(ctx, "SELECT count(*) FROM wf.history WHERE ns=$1 AND run_id=$2", l.scope.Namespace, short.ID).Scan(&count))
	if count < 4 || count > 9 {
		t.Fatal("events of the short run: ", count)
	}
	last, second := l.proofOf(short.ID, count), l.proofOf(short.ID, 2)
	// A reader that continues after the second event reads the rest of
	// the run without the events before it.
	rest := obj{"action": "events", "limit": 32, "cursor": l.page(short.ID, obj{"action": "events", "limit": 2}, 200)["cursor"]}
	continued := func(what string) {
		t.Helper()
		if got := l.page(short.ID, rest, 200)["events"].([]any); len(got) != count-2 {
			t.Fatal(what, ": the continued page: ", got)
		}
	}
	continued("untouched")
	refused := func(what string, writer bool) {
		t.Helper()
		l.db.Pool.Reset()
		if _, err := l.db.VerifyHistory(ctx, l.scope, short.ID); !errors.Is(err, store.ErrEvidence) {
			t.Fatal(what, ": the check passed: ", err)
		}
		if l.page(short.ID, read, 409)["code"] != "MISSING_EVIDENCE" {
			t.Fatal(what, ": the operator's reader passed")
		}
		// The first event is before the continued page, and only a
		// reader of the whole run sees a change to it.
		if what != "rewritten history and image" && l.page(short.ID, rest, 409)["code"] != "MISSING_EVIDENCE" {
			t.Fatal(what, ": the operator's reader passed a continued page")
		}
		if !writer {
			return
		}
		if _, err := l.flip(short, rand.Text()); !errors.Is(err, store.ErrEvidence) {
			t.Fatal(what, ": the next event was appended: ", err)
		}
	}
	// A proof in the middle. The events and the image are untouched.
	l.rewrite(short.ID, 2, "live_prefix=repeat('0',64)")
	refused("changed proof", false)
	l.rewrite(short.ID, 2, "live_prefix=NULL")
	refused("missing proof", false)
	// A proof inside the continued page, as a review of this work did it.
	fourth := l.proofOf(short.ID, 4)
	l.rewrite(short.ID, 2, "live_prefix='"+second+"'")
	l.rewrite(short.ID, 4, "live_prefix=repeat('0',64)")
	refused("changed proof in a continued page", false)
	l.rewrite(short.ID, 4, "live_prefix='"+fourth+"'")
	l.rewrite(short.ID, 2, "live_prefix='"+second+"'")
	l.chained()
	continued("restored")
	// The proof of the last event. The next append continues from it.
	l.rewrite(short.ID, count, "live_prefix=repeat('0',64)")
	refused("changed head", true)
	l.rewrite(short.ID, count, "live_prefix='"+last+"'")
	l.chained()
	continued("restored")
	// The last event loses its proof. The run's first event has one, so
	// the run is chained throughout, and the next append is refused as
	// well: it would leave an event without a proof in the middle.
	l.rewrite(short.ID, count, "live_prefix=NULL")
	refused("missing head", true)
	l.count("history WHERE ns=$1 AND run_id='"+short.ID+"'", count)
	l.rewrite(short.ID, count, "live_prefix='"+last+"'")
	l.chained()
	continued("restored")
	// The first event is rewritten in the history and in the restart
	// image alike, so the two still agree with each other.
	l.quiet(`UPDATE wf.history SET payload=payload||'{"forged":true}' WHERE ns=$1 AND run_id='` + short.ID + `' AND sequence=1`)
	l.quiet(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,0,data}',(snapshot#>'{Events,0,data}')||'{"forged":true}') WHERE ns=$1 AND id='` + short.ID + `'`)
	l.count("runs r WHERE ns=$1 AND id='"+short.ID+"' AND "+"jsonb_array_length(snapshot->'Events')="+strconv.Itoa(count)+" AND snapshot#>>'{Events,0,data,forged}'='true'", 1)
	refused("rewritten history and image", true)
	l.count("history WHERE ns=$1 AND run_id='"+short.ID+"'", count)
}

// A run from before work item 19 has events without a proof. It keeps
// working: its next events are chained, each proof covers the unproven
// events before it, and the check says how many those are.
func TestHistoryChainOlderRun(t *testing.T) {
	l := operatorLab(t)
	r := l.startFlow(undoChild, obj{"text": "older"})
	var before int
	check(t, l.admin.QueryRow(t.Context(), "SELECT count(*) FROM wf.history WHERE ns=$1 AND run_id=$2", l.scope.Namespace, r.ID).Scan(&before))
	l.quiet("UPDATE wf.history SET live_prefix=NULL WHERE ns=$1")
	if got, err := l.db.VerifyHistory(t.Context(), l.scope, r.ID); err != nil || got.Events != before || got.Unproven != before || got.Head != "" {
		t.Fatalf("an older run: %+v: %v", got, err)
	}
	r, err := l.flip(r, rand.Text())
	check(t, err)
	r, err = l.flip(r, rand.Text())
	check(t, err)
	got, err := l.db.VerifyHistory(t.Context(), l.scope, r.ID)
	if err != nil || got.Events != before+2 || got.Unproven != before || len(got.Head) != 64 {
		t.Fatalf("an older run after two events: %+v: %v", got, err)
	}
	l.page(r.ID, obj{"action": "events", "limit": 32}, 200)
	l.applyItem("older", "success")
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
	if got, err = l.db.VerifyHistory(t.Context(), l.scope, r.ID); err != nil || got.Unproven != before || got.Events <= before+2 {
		t.Fatalf("an older run at its end: %+v: %v", got, err)
	}
	// The unproven events are covered by the proofs after them.
	l.quiet(`UPDATE wf.history SET payload=payload||'{"forged":true}' WHERE ns=$1 AND sequence=1`)
	l.quiet(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events,0,data}',(snapshot#>'{Events,0,data}')||'{"forged":true}') WHERE ns=$1`)
	if _, err = l.db.VerifyHistory(t.Context(), l.scope, r.ID); !errors.Is(err, store.ErrEvidence) {
		t.Fatal("a rewritten unproven event passed: ", err)
	}
}

// A root run that the mainline wrote before work item 19 and closed as
// continued has proofs only in the middle: none for its first 256 events,
// and none for the events that closed the segment. Its successor has none
// at all. Both are read, checked and continued as they are.
func TestHistoryChainMainlineRun(t *testing.T) {
	l := operatorLab(t)
	ctx := t.Context()
	l.db.ContinueAfter = 256
	r := l.startFlow(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: second}}
- {id: second, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {saved: $nodes.first.output.text}}
`, obj{"text": "mainline"})
	for range 260 {
		var e error
		r, e = l.flip(r, rand.Text())
		check(t, e)
	}
	l.count("runs WHERE ns=$1 AND live_epoch IS NOT NULL", 1)
	events := func(run string) (n int) {
		check(t, l.admin.QueryRow(ctx, "SELECT count(*) FROM wf.history WHERE ns=$1 AND run_id=$2", l.scope.Namespace, run).Scan(&n))
		return n
	}
	live := events(r.ID)
	l.applyItem("mainline", "success")
	tail, ok := l.segmentStatus(r.ID)["next"].(string)
	if !ok || tail == "" {
		t.Fatal("no continuation")
	}
	closed, begun := events(r.ID), events(tail)
	if closed <= live || begun == 0 {
		t.Fatal("events of the closed segment and of its successor: ", live, closed, begun)
	}
	// As the mainline left them.
	l.quiet("UPDATE wf.history SET live_prefix=NULL WHERE ns=$1 AND (run_id='" + tail + "' OR sequence<=256 OR sequence>" + strconv.Itoa(live) + ")")
	l.db.Pool.Reset()
	got, err := l.db.VerifyHistory(ctx, l.scope, r.ID)
	if err != nil || got.Events != closed || got.Unproven != 256+closed-live || len(got.Head) != 64 {
		t.Fatalf("the closed segment: %+v: %v", got, err)
	}
	if got, err = l.db.VerifyHistory(ctx, l.scope, tail); err != nil || got.Events != begun || got.Unproven != begun || got.Head != "" {
		t.Fatalf("the successor: %+v: %v", got, err)
	}
	page := l.page(r.ID, obj{"action": "events", "limit": 256}, 200)
	if len(page["events"].([]any)) != 256 || page["more"] != true {
		t.Fatal("the operator's reader: ", len(page["events"].([]any)), page["more"])
	}
	// The successor goes on, and its new events are chained.
	l.applyItem("mainline", "success")
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
	if got, err = l.db.VerifyHistory(ctx, l.scope, tail); err != nil || got.Events <= begun || got.Unproven != begun || len(got.Head) != 64 {
		t.Fatalf("the successor at its end: %+v: %v", got, err)
	}
	// The proofs that the mainline did store are still compared.
	stored := l.proofOf(r.ID, 258)
	l.rewrite(r.ID, 258, "live_prefix=repeat('0',64)")
	l.db.Pool.Reset()
	if _, err = l.db.VerifyHistory(ctx, l.scope, r.ID); !errors.Is(err, store.ErrEvidence) {
		t.Fatal("a changed proof of an older run passed: ", err)
	}
	if l.page(r.ID, obj{"action": "events", "limit": 256}, 409)["code"] != "MISSING_EVIDENCE" {
		t.Fatal("the operator's reader passed a changed proof of an older run")
	}
	l.rewrite(r.ID, 258, "live_prefix='"+stored+"'")
	// The closed segment's events move to an archive. Its image then
	// names no head and holds no events, and the history must still end
	// with the event that closed the segment.
	trace := l.chainTrace(tail, 200)
	l.call("ops", "registry/runs/"+tail+"/recovery", retentionBody(trace, 0), 200)
	l.count("runs WHERE ns=$1 AND id='"+r.ID+"' AND snapshot ? 'HistoryRef'", 1)
	l.db.Pool.Reset()
	if got, err = l.db.VerifyHistory(ctx, l.scope, r.ID); err != nil || got.Events != closed || got.Unproven != 256+closed-live {
		t.Fatalf("the archived segment: %+v: %v", got, err)
	}
	l.quiet("DELETE FROM wf.history WHERE ns=$1 AND run_id='" + r.ID + "' AND sequence=" + strconv.Itoa(closed))
	l.db.Pool.Reset()
	if _, err = l.db.VerifyHistory(ctx, l.scope, r.ID); !errors.Is(err, store.ErrEvidence) {
		t.Fatal("a continued run without its closing event passed: ", err)
	}
}
