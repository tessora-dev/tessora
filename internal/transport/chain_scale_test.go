package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/registry"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5"
)

// Synthetic ledger fixture, not a change to compiler or execution budgets.
// Build genuine adjacent checkpoint and budget seals before loading PostgreSQL.
func (l *lab) seedPages(n int) {
	ctx := l.t.Context()
	rel, err := l.publishComposition(l.compositionSource("echo-row"))
	check(l.t, err)
	var runs, history [][]any
	var prev string
	seg := func(k int) *kernel.Segment { return &kernel.Segment{Previous: fmt.Sprint(k - 1), Number: k} }
	for i := 0; i < n; i++ {
		id := fmt.Sprint(i)
		s := kernel.State{Input: obj{"label": "hidden"}, Status: "CONTINUED", Digest: rel.Digest}
		first := kernel.Event{ID: id + "-a", Type: "RUN_STARTED", Sequence: 1, Data: obj{}}
		if i > 0 {
			s.Segment = seg(i)
			first.Type = "SEGMENT_STARTED"
			first.Data = obj{"previous": fmt.Sprint(i - 1), "generation": i, "checkpoint": prev, "release": rel.Digest, "initiator": "kernel", "action": "continue"}
		}
		budget, e := registry.Digest(seg(i + 1))
		check(l.t, e)
		last := kernel.Event{ID: id + "-b", Type: "SEGMENT_CLOSED", Sequence: 2, Data: obj{"next": fmt.Sprint(i + 1), "budget": budget, "release": rel.Digest, "action": "continue"}}
		if i == n-1 {
			s.Status = "COMPLETED"
			s.Summary = obj{"ok": true}
			last.Type = "RUN_COMPLETED"
			last.Data = obj{"outcome": "COMPLETED", "output": s.Summary}
		}
		s.Events = []kernel.Event{first, last}
		prev, e = registry.Digest(s)
		check(l.t, e)
		runs = append(runs, []any{"acme", l.scope.Namespace, id, rel.ID, "synthetic", s.Input, s.Status, s})
		for _, ev := range s.Events {
			history = append(history, []any{"acme", l.scope.Namespace, id, int64(ev.Sequence), ev.ID, ev.Type, "kernel", ev.Data})
		}
	}
	_, err = l.admin.CopyFrom(ctx, pgx.Identifier{"wf", "runs"}, []string{"tenant", "ns", "id", "release_id", "business_key", "input", "state", "snapshot"}, pgx.CopyFromRows(runs))
	check(l.t, err)
	_, err = l.admin.CopyFrom(ctx, pgx.Identifier{"wf", "history"}, []string{"tenant", "ns", "run_id", "sequence", "id", "event_type", "actor", "payload"}, pgx.CopyFromRows(history))
	check(l.t, err)
	_, err = l.admin.Exec(ctx, "ANALYZE wf.runs; ANALYZE wf.history")
	check(l.t, err)
	tx, err := l.db.Pool.Begin(ctx)
	check(l.t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, "SELECT set_config('wf.tenant','acme',true),set_config('wf.ns',$1,true)", l.scope.Namespace)
	check(l.t, err)
	_, err = tx.Exec(ctx, "SELECT wf.index_chains()")
	check(l.t, err)
	check(l.t, tx.Commit(ctx))
	_, err = l.admin.Exec(ctx, "ANALYZE wf.chain_position")
	check(l.t, err)
}
func (l *lab) chainSum() string {
	var sum string
	check(l.t, l.admin.QueryRow(l.t.Context(), `SELECT encode(sha256(convert_to(string_agg(r.snapshot::text,'' ORDER BY r.id),'UTF8')),'hex')
 FROM wf.runs r WHERE ns=$1 AND business_key='synthetic'`, l.scope.Namespace).Scan(&sum))
	return sum
}

// Observe an actual blocked rewrite, then read the same chain and drive a
// different live Map to completion on the same tenant and namespace.
func (l *lab) blockedPage(cmd obj, tail, live string) obj {
	t := l.t
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(t.Context())
	var pid int
	check(t, tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM wf.runs WHERE ns=$1 AND id='0' FOR UPDATE", l.scope.Namespace).Scan(&pid))
	raw, _ := json.Marshal(cmd)
	var c store.RecoveryCommand
	check(t, json.Unmarshal(raw, &c))
	done := make(chan error, 1)
	go func() {
		_, e := l.db.RecoverWorkflow(ctx, l.scope, store.Credentials{Token: l.sessions["ops"].Token}, tail, rand.Text(), c)
		done <- e
	}()
	for {
		var blocked bool
		check(t, l.admin.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", pid).Scan(&blocked))
		if blocked {
			break
		}
		select {
		case e := <-done:
			t.Fatalf("batch never blocked %v", e)
		case <-time.After(10 * time.Millisecond):
		}
	}
	start := time.Now()
	p := l.page(tail, obj{"action": "segments", "limit": 1}, 200)
	if p["target"] != cmd["target"] {
		t.Fatal("uncommitted progress visible")
	}
	if live != "" {
		l.finishChain(live)
	} else {
		r := l.startFlow(undoChild, obj{"text": "during-restore"})
		l.applyItem("during-restore", "success")
		got, e := l.db.Get(ctx, l.scope, r.ID)
		check(t, e)
		if got.Status != "COMPLETED" {
			t.Fatal(got)
		}
	}
	t.Logf("read and live execution with blocked batch keep=%v elapsed=%v", cmd["keep"], time.Since(start))
	check(t, tx.Commit(ctx))
	check(t, <-done)
	return l.page(tail, obj{"action": "segments", "limit": 1}, 200)
}

func TestChainScale(t *testing.T) {
	if os.Getenv("TESSORA_CHAIN_SCALE") != "1" {
		t.Skip("opt in with TESSORA_CHAIN_SCALE=1")
	}
	l := operatorLab(t)
	const n = 10001
	start := time.Now()
	l.seedPages(n)
	l.count("chain_position WHERE ns=$1", n)
	t.Logf("synthetic %d generations indexed in %v including fixture", n, time.Since(start))
	sum := l.chainSum()
	ledger := func() string {
		var d string
		check(t, l.admin.QueryRow(t.Context(), `SELECT encode(sha256(convert_to(string_agg(to_jsonb(h)::text,'' ORDER BY h.run_id,h.sequence),'UTF8')),'hex')
 FROM wf.history h JOIN wf.runs r ON (h.tenant,h.ns,h.run_id)=(r.tenant,r.ns,r.id)
 WHERE r.ns=$1 AND r.business_key='synthetic'`, l.scope.Namespace).Scan(&d))
		return d
	}
	original := ledger()
	view := obj{"action": "segments", "from": 9876, "limit": 1}
	start = time.Now()
	end := capacityPhase(l, "chain-seek")
	p := l.page("5000", view, 200)
	end()
	if p["root"] != "0" || p["latest"] != "10000" || p["segments"].([]any)[0].(obj)["id"] != "9876" {
		t.Fatal(p)
	}
	t.Logf("seek from 5000 to 9876 %v", time.Since(start))
	_, _, live := l.chainFixture()
	for _, keep := range []int{0, n} {
		end = capacityPhase(l, fmt.Sprintf("chain-keep-%d", keep))
		start = time.Now()
		for step := 1; ; step++ {
			if step > 82 {
				t.Fatal("batch stuck")
			}
			b := p["batch"].(obj)
			cmd := batchCmd(p, keep, 256)
			if b["phase"] == "apply" && b["nextGeneration"] == float64(0) {
				p = l.blockedPage(cmd, "10000", live)
				live = ""
			} else {
				p = l.page("10000", cmd, 200)
			}
			if p["batch"].(obj)["phase"] == "done" {
				if p["batch"].(obj)["changed"] != float64(n-1) {
					t.Fatal(p)
				}
				t.Logf("keep %d changed %d in %d requests %v", keep, n-1, step, time.Since(start))
				break
			}
		}
		end()
		if original != ledger() {
			t.Fatal("authoritative history changed")
		}
		if keep == 0 {
			l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", n-1)
			for _, mode := range []string{"segments", "events"} {
				req := obj{"action": mode, "limit": 256}
				k := 0
				start = time.Now()
				for {
					page := l.page("7890", req, 200)
					for _, v := range page[mode].([]any) {
						row := v.(obj)
						g := k
						if mode == "events" {
							g = k / 2
							if row["sequence"] != float64(k%2+1) {
								t.Fatal(k, row)
							}
						}
						if row["generation"] != float64(g) {
							t.Fatal(k, row)
						}
						k++
					}
					if page["more"] == false {
						break
					}
					req["cursor"] = page["cursor"]
				}
				if mode == "segments" && k != n || mode == "events" && k != 2*n {
					t.Fatal(mode, k)
				}
				t.Logf("%s read %d in %v", mode, k, time.Since(start))
			}
		}
	}
	if sum != l.chainSum() {
		t.Fatal("snapshot round trip mismatch")
	}
	l.count("runs WHERE ns=$1 AND snapshot ? 'HistoryRef'", 0)
}
