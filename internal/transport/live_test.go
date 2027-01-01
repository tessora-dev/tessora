package transport

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Seed only the historical prefix. The task, its dispatch and all later
// transitions are real. The baseline is the inline pre-031 representation.
func liveFixture(t *testing.T, n int) (*lab, store.Run) {
	t.Helper()
	l := operatorLab(t)
	r := l.startFlow(undoChild, obj{"text": "live"})
	l.seedInline(r, n)
	return l, r
}
func (l *lab) seedInline(r store.Run, n int) {
	l.exec(`INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload)
 SELECT 'acme',$1,$2,i,'pad-'||i,'STEP','kernel',jsonb_build_object('i',i)
 FROM generate_series(1+(SELECT max(sequence) FROM wf.history WHERE ns=$1 AND run_id=$2),$3::bigint) i`, r.ID, n)
	// The padding, and any event that the test edited before this call,
	// is part of the run's hash chain as the kernel's own events are
	// since work item 19.
	l.rechain(r.ID)
	l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events}',(
 SELECT jsonb_agg(jsonb_build_object('sequence',sequence,'id',id,'type',event_type,'data',payload) ORDER BY sequence)
 FROM wf.history WHERE ns=$1 AND run_id=$2)) WHERE ns=$1 AND id=$2`, r.ID)
}
func (l *lab) flip(r store.Run, key string) (store.Run, error) {
	action := "pause"
	if r.Status == "PAUSED" {
		action = "resume"
	}
	return l.db.Action(l.t.Context(), l.scope, key, r.ID, action, "control", r.Revision)
}

// An edit that fires no trigger, as a restore or a replication apply would.
func (l *lab) quiet(query string) {
	l.t.Helper()
	check(l.t, pgx.BeginFunc(l.t.Context(), l.admin, func(tx pgx.Tx) error {
		if _, e := tx.Exec(l.t.Context(), "SET LOCAL session_replication_role=replica"); e != nil {
			return e
		}
		_, e := tx.Exec(l.t.Context(), query, l.scope.Namespace)
		return e
	}))
}
func (l *lab) liveSize(id string) int {
	var n int
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT octet_length(snapshot::text) FROM wf.runs WHERE ns=$1 AND id=$2", l.scope.Namespace, id).Scan(&n))
	return n
}

func TestLiveAppend(t *testing.T) {
	l, r := liveFixture(t, 1024)
	ctx := t.Context()
	before := l.liveSize(r.ID)
	first, e := l.flip(r, "initial")
	check(t, e)
	replay, e := l.flip(r, "initial")
	check(t, e)
	if replay != first || l.liveSize(r.ID)*4 >= before {
		t.Fatal("snapshot rewrite or replay", before, l.liveSize(r.ID))
	}
	r = first
	reader := *l
	probe := new(denseProbe)
	cfg := l.db.Pool.Config()
	cfg.ConnConfig.Tracer = probe
	pool, e := pgxpool.NewWithConfig(ctx, cfg)
	check(t, e)
	defer pool.Close()
	reader.db.Pool = pool
	reader.api = AccessHandler(reader.db, l.scope, nil)
	cmd := obj{"action": "events", "limit": 256}
	for i := 0; i < 5; i++ {
		page := reader.page(r.ID, cmd, 200)
		cmd["cursor"] = page["cursor"]
	}
	pool.Reset()
	frames := probe.frames.Load()
	for i := 0; i < 15; i++ {
		r, e = l.flip(r, rand.Text())
		check(t, e)
		page := reader.page(r.ID, cmd, 200)
		ev := page["events"].([]any)
		if len(ev) != 1 || ev[0].(obj)["sequence"] != float64(1026+i) || ev[0].(obj)["type"] != "RUN_"+r.Status {
			t.Fatal("wrong delta", i)
		}
		cmd["cursor"] = page["cursor"]
	}
	if frames != 1 || probe.frames.Load() != frames {
		t.Fatal("reconstructed unchanged prefix", probe.frames.Load())
	}
	l.applyItem("live", "success")
	page := reader.page(r.ID, cmd, 200)
	es := page["events"].([]any)
	if es[len(es)-1].(obj)["type"] != "RUN_COMPLETED" {
		t.Fatal("lost terminal")
	}
	l.count("runs WHERE ns=$1 AND snapshot ? 'Live'", 0)
	l.chainTrace(r.ID, 200)
}
func TestLiveConcurrentWriters(t *testing.T) {
	l, r := liveFixture(t, 256)
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; _, e := l.flip(r, fmt.Sprint(i)); results <- e }()
	}
	close(start)
	wg.Wait()
	close(results)
	wins := 0
	for e := range results {
		if e == nil {
			wins++
		} else if !errors.Is(e, kernel.ErrConflict) {
			t.Fatal("expected revision conflict", e)
		}
	}
	if wins != 1 {
		t.Fatal("conflicting revisions", wins)
	}
	l.count("history WHERE ns=$1", 257)
	l.chainTrace(r.ID, 200)
}

// Restore the snapshot and keys before applying two unrelated branches.
// Both share the original epoch, generation, revision and event numbers.
func TestLiveFork(t *testing.T) {
	if os.Getenv("TESSORA_LOAD") != "segments" {
		t.Skip("requires isolated dump/restore")
	}
	l, r := liveFixture(t, 256)
	r, e := l.flip(r, rand.Text())
	check(t, e)
	x := transferLab{t: t, ctx: t.Context(), cid: os.Getenv("TESSORA_TEST_PG_CONTAINER")}
	x.copy("postgres", "forked")
	fork := *l
	fork.db.Pool = x.pool("forked", "DATABASE")
	fork.api = AccessHandler(fork.db, fork.scope, nil)
	first := l.page(r.ID, obj{"action": "events", "limit": 256}, 200)
	a, b := r, r
	for range 2 {
		a, e = l.flip(a, rand.Text())
		check(t, e)
		b, e = fork.flip(b, rand.Text())
		check(t, e)
	}
	cursor := l.page(r.ID, obj{"action": "events", "limit": 10, "cursor": first["cursor"]}, 200)["cursor"]
	_, e = fork.flip(b, rand.Text())
	check(t, e)
	if fork.page(r.ID, obj{"action": "events", "limit": 10, "cursor": cursor}, 409)["code"] != "REVISION_CONFLICT" {
		t.Fatal("accepted fork")
	}
}

// Force the append itself to fail after the new snapshot has been queued.
// The same key can then be used to make exactly one real transition.
func TestLiveRollback(t *testing.T) {
	l, r := liveFixture(t, 256)
	r, e := l.flip(r, rand.Text())
	check(t, e)
	bad := l.db
	bad.ID = func() string { return "pad-120" }
	broken := *l
	broken.db = bad
	key := rand.Text()
	if _, e = broken.flip(r, key); e == nil || !strings.Contains(e.Error(), "23505") {
		t.Fatal(e)
	}
	l.count("history WHERE ns=$1", 257)
	l.count("runs WHERE ns=$1 AND state='PAUSED' AND snapshot#>>'{Live,Count}'='257'", 1)
	_, e = l.flip(r, key)
	check(t, e)
	l.count("history WHERE ns=$1", 258)
	l.chainTrace(r.ID, 200)
}

// Alter the already consumed prefix. Neither reader nor writer may
// proceed under a previously verified epoch, even after a pool reset.
func TestLiveInvalidation(t *testing.T) {
	for _, mode := range []string{"rewrite", "delete", "orphan", "proof", "quiet rewrite", "quiet proof"} {
		t.Run(mode, func(t *testing.T) {
			l, r := liveFixture(t, 256)
			r, e := l.flip(r, rand.Text())
			check(t, e)
			page := l.page(r.ID, obj{"action": "events", "limit": 32}, 200)
			switch mode {
			case "rewrite":
				l.exec("UPDATE wf.history SET payload='{}' WHERE ns=$1 AND sequence=18")
			case "delete":
				l.exec("DELETE FROM wf.history WHERE ns=$1 AND sequence=18")
			case "orphan":
				l.exec("INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload) VALUES('acme',$1,$2,259,'gap','STEP','kernel','{}')", r.ID)
			case "proof":
				l.exec("UPDATE wf.history SET live_prefix=repeat('0',64) WHERE ns=$1 AND sequence=257")
			case "quiet rewrite":
				// No trigger fires and the last row is intact. Only a reader
				// that folds the stored rows from the start can tell.
				l.quiet("UPDATE wf.history SET payload='{}' WHERE ns=$1 AND sequence=18")
				l.db.Pool.Reset()
				if l.page(r.ID, obj{"action": "events", "limit": 32}, 409)["code"] != "MISSING_EVIDENCE" {
					t.Fatal("missed quiet rewrite")
				}
				return
			case "quiet proof":
				l.quiet("UPDATE wf.history SET live_prefix=repeat('0',64) WHERE ns=$1 AND sequence=257")
			}
			l.db.Pool.Reset()
			if l.page(r.ID, obj{"action": "events", "limit": 32, "cursor": page["cursor"]}, 409)["code"] != "MISSING_EVIDENCE" {
				t.Fatal("missed invalidation")
			}
			if _, e = l.flip(r, rand.Text()); !errors.Is(e, store.ErrEvidence) {
				t.Fatal("writer accepted corruption", e)
			}
			l.count("runs WHERE ns=$1 AND state='PAUSED'", 1)
		})
	}
}

func TestLiveLargeCancel(t *testing.T) {
	if os.Getenv("TESSORA_LIVE_LARGE") != "1" {
		t.Skip("large execution only")
	}
	l, r := liveFixture(t, 1100)
	l.exec("UPDATE wf.history SET payload=jsonb_build_object('text',repeat('a',62000)) WHERE ns=$1 AND sequence>2")
	// The payloads changed under the proofs that seedInline stored.
	l.rechain(r.ID)
	l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events}',(
 SELECT jsonb_agg(jsonb_build_object('sequence',sequence,'id',id,'type',event_type,'data',payload) ORDER BY sequence)
 FROM wf.history WHERE ns=$1 AND run_id=$2)) WHERE ns=$1 AND id=$2`, r.ID)
	before := l.liveSize(r.ID)
	if before <= 64<<20 {
		t.Fatal("fixture too small")
	}
	r, e := l.flip(r, rand.Text())
	check(t, e)
	t.Logf("inline bytes=%d live bytes=%d", before, l.liveSize(r.ID))
	if page := l.page(r.ID, obj{"action": "events", "limit": 1}, 200); len(page["events"].([]any)) != 1 || page["more"] != true {
		t.Fatal("cold active read", page)
	}
	done, e := l.db.Action(t.Context(), l.scope, rand.Text(), r.ID, "cancel", "stop", r.Revision)
	check(t, e)
	if done.Status != "CANCELLED" {
		t.Fatal(done.Status)
	}
	l.count("history WHERE ns=$1", 1102)
	if size := l.liveSize(r.ID); size > 4096 {
		t.Fatal("terminal rewrite", size)
	}
	l.db.Pool.Reset()
	page := l.page(r.ID, obj{"action": "events", "limit": 128}, 200)
	seen := 0
	for {
		for _, ev := range page["events"].([]any) {
			seen++
			if ev.(obj)["sequence"] != float64(seen) {
				t.Fatal("wrong event", seen)
			}
		}
		if page["more"] == false {
			break
		}
		page = l.page(r.ID, obj{"action": "events", "limit": 128, "cursor": page["cursor"]}, 200)
	}
	if seen != 1102 {
		t.Fatal(seen)
	}

}

// Build the entire live prefix via public store operations, then continue
// at a real task boundary. Keep the original cursor across retention.
func TestLiveCut(t *testing.T) {
	l := operatorLab(t)
	l.db.ContinueAfter = 256
	r := l.startFlow(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: second}}
- {id: second, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {saved: $nodes.first.output.text}}
`, obj{"text": "cut"})
	old := l.page(r.ID, obj{"action": "events", "limit": 1}, 200)
	for range 260 {
		var e error
		r, e = l.flip(r, rand.Text())
		check(t, e)
	}
	l.count("runs WHERE ns=$1 AND live_epoch IS NOT NULL", 1)
	m := l.page(r.ID, obj{"action": "events", "limit": 256, "cursor": old["cursor"]}, 200)
	last := l.page(r.ID, obj{"action": "events", "limit": 256, "cursor": m["cursor"]}, 200)
	if last["more"] != false {
		t.Fatal("lost live prefix")
	}
	l.applyItem("cut", "success")
	tail, ok := l.segmentStatus(r.ID)["next"].(string)
	if !ok || tail == "" {
		t.Fatal("no continuation")
	}
	l.applyItem("cut", "success")
	trace := l.chainTrace(tail, 200)
	l.call("ops", "registry/runs/"+tail+"/recovery", retentionBody(trace, 0), 200)
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 1)
	follow := obj{"action": "events", "limit": 256, "cursor": last["cursor"]}
	compressed := l.page(r.ID, follow, 200)
	events := compressed["events"].([]any)
	if events[0].(obj)["sequence"] != float64(263) || events[len(events)-1].(obj)["type"] != "RUN_COMPLETED" {
		t.Fatal("lost successor")
	}
	trace = l.chainTrace(tail, 200)
	l.call("ops", "registry/runs/"+tail+"/recovery", retentionBody(trace, 1), 200)
	restored := l.page(r.ID, follow, 200)
	if !reflect.DeepEqual(restored["events"], events) {
		t.Fatal("events changed")
	}
	l.count("outputs WHERE ns=$1", 2)
}
