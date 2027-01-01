package transport

import (
	"crypto/rand"
	"os"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWideHistory(t *testing.T) {
	if os.Getenv("TESSORA_LIVE_LARGE") != "1" {
		t.Skip("large execution only")
	}
	l := operatorLab(t)
	l.db.ContinueAfter = 256
	r := l.startFlow(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: second}}
- {id: second, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {saved: $nodes.first.output.text}}
`, obj{"text": "wide"})
	l.seedInline(r, 1100)
	l.exec("UPDATE wf.history SET payload=jsonb_build_object('text',repeat('a',62000)) WHERE ns=$1 AND sequence>2")
	// The payloads changed under the proofs that seedInline stored.
	l.rechain(r.ID)
	l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Events}',(
 SELECT jsonb_agg(jsonb_build_object('sequence',sequence,'id',id,'type',event_type,'data',payload) ORDER BY sequence)
 FROM wf.history WHERE ns=$1 AND run_id=$2)) WHERE ns=$1 AND id=$2`, r.ID)
	size := l.liveSize(r.ID)
	if size <= 64<<20 {
		t.Fatal(size)
	}
	t.Log("inline bytes", size)
	sampleWide(t, "inline-trace", func() { l.chainTrace(r.ID, 200) })
	for i := range 2 {
		end := capacityPhase(l, []string{"wide-convert", "wide-append"}[i])
		var e error
		r, e = l.flip(r, rand.Text())
		check(t, e)
		end()
	}
	req := obj{"action": "events", "limit": 256}
	seen := 0
	for {
		var page obj
		if seen == 0 {
			end := capacityPhase(l, "wide-page")
			sampleWide(t, "live-cold", func() { page = l.page(r.ID, req, 200) })
			end()
		} else {
			page = l.page(r.ID, req, 200)
		}
		for _, x := range page["events"].([]any) {
			seen++
			if x.(obj)["sequence"] != float64(seen) {
				t.Fatal(seen)
			}
		}
		req["cursor"] = page["cursor"]
		if page["more"] == false {
			break
		}
	}
	if seen != 1102 {
		t.Fatal(seen)
	}
	end := capacityPhase(l, "wide-cut")
	sampleWide(t, "cut", func() { l.applyItem("wide", "success") })
	end()
	tail := l.segmentStatus(r.ID)["next"].(string)
	l.applyItem("wide", "success")
	trace := l.chainTrace(tail, 200)
	before := l.page(r.ID, req, 200)
	ev := before["events"].([]any)
	if ev[0].(obj)["sequence"] != float64(seen+1) || ev[len(ev)-1].(obj)["type"] != "RUN_COMPLETED" {
		t.Fatal(before)
	}
	for _, keep := range []int{0, 1} {
		page := l.page(tail, obj{"action": "segments", "limit": 2}, 200)
		end := capacityPhase(l, []string{"wide-pack", "wide-restore"}[keep])
		for i := 0; i < 2; i++ {
			page = l.page(tail, batchCmd(page, keep, 2), 200)
		}
		end()
		l.db.Pool.Reset()
		after := l.page(tail, req, 200)
		if !reflect.DeepEqual(before["events"], after["events"]) {
			t.Fatal("changed page")
		}
		if keep == 0 && l.liveSize(r.ID) > 65536 {
			t.Fatal("still inline")
		}
	}
	if !reflect.DeepEqual(trace["segments"], l.chainTrace(r.ID, 200)["segments"]) {
		t.Fatal("checkpoint changed")
	}
	l.count("outputs WHERE ns=$1", 2)
}

func TestWideLateFault(t *testing.T) {
	l := operatorLab(t)
	l.seedDense(2048)
	l.exec("UPDATE wf.history SET payload='{}' WHERE ns=$1 AND sequence=2047")
	result := l.page("0", obj{"action": "events", "limit": 1}, 409)
	if result["events"] != nil || result["cursor"] != nil || result["code"] != "MISSING_EVIDENCE" {
		t.Fatal(result)
	}
}

// Model damaged storage in the disposable database without firing a
// layout invalidation. A cold reader must detect a bad final payload even
// though the reference, stamp, ledger length and tail proof still match.
func TestWideProofFailure(t *testing.T) {
	for _, mode := range []string{"Live", "Closed", "HistoryRef"} {
		t.Run(mode, func(t *testing.T) {
			var l *lab
			var run, tail string
			if mode == "HistoryRef" {
				l = operatorLab(t)
				run, _, tail = l.chainFixture()
				l.finishChain(tail)
				l.call("ops", "registry/runs/"+tail+"/recovery", retentionBody(l.chainTrace(run, 200), 0), 200)
			} else {
				db, r := liveFixture(t, 512)
				l = db
				run = r.ID
				r, e := l.flip(r, rand.Text())
				check(t, e)
				if mode == "Closed" {
					_, e = l.db.Action(t.Context(), l.scope, rand.Text(), r.ID, "cancel", "stop", r.Revision)
					check(t, e)
				}
			}
			l.page(run, obj{"action": "events", "limit": 1}, 200)
			tx, err := l.admin.Begin(t.Context())
			check(t, err)
			defer tx.Rollback(t.Context())
			_, err = tx.Exec(t.Context(), "SET LOCAL session_replication_role=replica")
			check(t, err)
			tag, err := tx.Exec(t.Context(), `UPDATE wf.history SET payload=coalesce(nullif(payload,'null'::jsonb),'{}'::jsonb)||'{"badTail":true}'::jsonb
 WHERE ns=$1 AND run_id=$2 AND sequence=(SELECT max(sequence) FROM wf.history WHERE ns=$1 AND run_id=$2)
 AND EXISTS(SELECT FROM wf.runs WHERE ns=$1 AND id=$2 AND snapshot ? $3)`, l.scope.Namespace, run, mode)
			check(t, err)
			if tag.RowsAffected() != 1 {
				t.Fatal("fault not injected")
			}
			check(t, tx.Commit(t.Context()))
			result := l.page(run, obj{"action": "events", "limit": 1}, 409)
			if result["events"] != nil || result["cursor"] != nil || result["code"] != "MISSING_EVIDENCE" {
				t.Fatal(result)
			}
			if tail != "" {
				l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 2)
			}
		})
	}
}

func TestWideManualCut(t *testing.T) {
	l := cutLab(t)
	in := l.caseInput()
	r := l.startFlow(`- {id: first, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: second, timeout: late}}
- {id: second, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: done, timeout: late}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
- {id: late, kind: end, outcome: REJECTED, edges: {}}
`, in)
	l.seedInline(r, 300)
	l.sendReceipt(in)
	l.count("runs WHERE ns=$1 AND snapshot ? 'Live' AND state='WAITING'", 1)
	info := l.segmentStatus(r.ID)
	req := obj{"action": "continue", "reason": "history_limit", "target": info["pendingVisit"], "revision": info["revision"], "reference": "OPS-33"}
	path := "registry/runs/" + r.ID + "/recovery"
	next := l.call("ops", path, req, 200)["next"].(string)
	if l.chainTrace(next, 200)["root"] != r.ID {
		t.Fatal("missing predecessor")
	}
	l.count("timers WHERE ns=$1 AND NOT cancelled", 1)
}

// Sampling covers the Go process only. It excludes fixture construction,
// PostgreSQL memory and filesystem cache. This is evidence, not an RSS cap.
func sampleWide(t *testing.T, label string, fn func()) {
	t.Helper()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	baseline := m.HeapAlloc
	stop := make(chan struct{})
	done := make(chan uint64, 1)
	go func() {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		high := baseline
		for {
			select {
			case <-stop:
				done <- high - baseline
				return
			case <-tick.C:
				runtime.ReadMemStats(&m)
				high = max(high, m.HeapAlloc)
			}
		}
	}()
	defer func() { close(stop); t.Logf("sample %s heap growth bytes=%d", label, <-done) }()
	fn()
}

func TestWideColdAppend(t *testing.T) {
	for _, when := range []string{"beforeScan", "afterScan"} {
		t.Run(when, func(t *testing.T) {
			l, r := liveFixture(t, 256)
			r, e := l.flip(r, rand.Text())
			check(t, e)
			var once atomic.Bool
			appendOne := func() {
				if once.CompareAndSwap(false, true) {
					_, err := l.flip(r, rand.Text())
					check(t, err)
				}
			}
			probe := new(denseProbe)
			if when == "beforeScan" {
				probe.beforeFrame = appendOne
			} else {
				var n atomic.Int32
				probe.beforeView = func() {
					if n.Add(1) == 2 {
						appendOne()
					}
				}
			}
			reader := *l
			cfg := l.db.Pool.Config()
			cfg.ConnConfig.Tracer = probe
			pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
			check(t, e)
			defer pool.Close()
			reader.db.Pool = pool
			reader.api = AccessHandler(reader.db, l.scope, nil)
			first := reader.page(r.ID, obj{"action": "events", "limit": 256}, 200)
			want := r.Revision
			state := "PAUSED"
			if when == "beforeScan" {
				want++
				state = "RUNNING"
			}
			if !once.Load() || first["revision"] != float64(want) || first["status"] != state || first["more"] != true {
				t.Fatal("mixed header", first["revision"], first["status"])
			}
			second := reader.page(r.ID, obj{"action": "events", "limit": 10, "cursor": first["cursor"]}, 200)
			got := second["events"].([]any)
			if len(got) != 2 || got[0].(obj)["sequence"] != float64(257) || got[1].(obj)["sequence"] != float64(258) || second["more"] != false {
				t.Fatal("missing committed tail", second)
			}
		})
	}
}

// Exercise the cut projection independently of workflow graph size.
// The synthetic prefix has more task receipts than the ordinary 4096-row
// fast path. The operator must still be able to inspect the live run.
func TestWideVisitBudget(t *testing.T) {
	l, r := liveFixture(t, 4100)
	l.exec(`UPDATE wf.history SET event_type='TASK_SUCCEEDED',payload=jsonb_build_object('taskId',id,'outputDigest',repeat('a',64)) WHERE ns=$1 AND run_id=$2 AND sequence>2`, r.ID)
	l.seedInline(r, 4100)
	r, err := l.flip(r, rand.Text())
	check(t, err)
	if got := l.segmentStatus(r.ID)["status"]; got != r.Status {
		t.Fatal(got)
	}
}

// Seed only padding receipts. The completed call, Map windows, timer,
// cut and successor are real. Both cases use the live cut projection.
func TestWideBarrier(t *testing.T) {
	for _, mode := range []string{"manual", "automatic"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			root := l.startBatch("one", "two", "three", "four", "five")
			due := l.batchDue(root.ID)
			n := 300
			if mode == "manual" {
				n = 4120 // exceed the ordinary execution projection
			}
			l.seedInline(root, n)
			l.exec(`UPDATE wf.history SET event_type='TASK_SUCCEEDED',payload=jsonb_build_object('taskId',id,'outputDigest',repeat('a',64)) WHERE ns=$1 AND run_id=$2 AND id LIKE 'pad-%'`, root.ID)
			l.seedInline(root, n)
			l.applyItem("two", "success")
			l.applyItem("one", "success")
			l.batchTick()
			l.count("runs WHERE ns=$1 AND live_epoch IS NOT NULL AND state='WAITING'", 1)
			l.applyItem("three", "success")
			l.applyItem("four", "success")
			if mode == "manual" {
				l.cutBatch(root.ID, 200)
			} else {
				l.db.ContinueAfter = 256
				l.batchTick()
				l.db.ContinueAfter = 0
			}
			tail := l.segmentStatus(root.ID)["next"].(string)
			if !due.Equal(l.batchDue(tail)) {
				t.Fatal("deadline changed")
			}
			l.batchTick()
			l.applyItem("five", "success")
			l.batchTick()
			l.checkBatch(tail, "one", "two", "three", "four", "five")
			l.count("children WHERE ns=$1", 6)
		})
	}
}
