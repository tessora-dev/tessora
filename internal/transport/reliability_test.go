package transport

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

const immediateChild = `- {id: first, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $input.text}}
`
const undoChild = `- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`

// A fresh scheduler gets only the runtime DSN, scope and clock. No snapshots
// or user state cross the process boundary.
func TestReliabilityNewScheduler(t *testing.T) {
	ns := os.Getenv("TEST_RESTART_NS")
	if ns == "" {
		t.Skip("subprocess only")
	}
	now, e := time.Parse(time.RFC3339Nano, os.Getenv("TEST_RESTART_TIME"))
	check(t, e)
	pool, e := pgxpool.New(t.Context(), os.Getenv("TESSORA_TEST_DATABASE"))
	check(t, e)
	defer pool.Close()
	pack, e := procurementpack.New()
	check(t, e)
	db := bpm.Install(store.Store{Pack: pack, Pool: pool, ID: rand.Text, Now: func() time.Time { return now }})
	p := store.Principal{Tenant: "acme", Namespace: ns, Actor: "kernel"}
	if run := os.Getenv("TEST_CANCEL_RUN"); run != "" {
		_, e := db.Action(t.Context(), p, os.Getenv("TEST_CANCEL_KEY"), run, "cancel", "recovery", 1)
		check(t, e)
		return
	}
	check(t, db.Rebuild(t.Context(), p))
	check(t, db.Tick(t.Context(), p))
}
func (l *lab) restartScheduler() {
	t := l.t
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReliabilityNewScheduler$", "-test.timeout=30s")
	cmd.Env = []string{"TEST_RESTART_NS=" + l.scope.Namespace, "TEST_RESTART_TIME=" + l.now.Format(time.RFC3339Nano), "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("restart %v %s", e, out)
	}
}

func TestReliabilityCompensation(t *testing.T) {
	for _, mode := range []string{"failure", "cancel", "unknown", "expired", "handler_failure", "rejected"} {
		t.Run(mode, func(t *testing.T) {
			l := accessLab(t)
			forward, e := l.publishChild(immediateChild)
			check(t, e)
			undo, e := l.publishChild(undoChild)
			check(t, e)
			flow := fmt.Sprintf(`- {id: first, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: one}, compensate: "release:%[2]s"}, edges: {ok: second}}
- {id: second, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: two}, compensate: "release:%[2]s"}, edges: {ok: finish}}
- {id: finish, kind: task, uses: text.echo@1.0.0, bind: {text: finish}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`, forward.Digest, undo.Digest)
			if _, e = l.publishChild(strings.ReplaceAll(flow, undo.Digest, strings.Repeat("0", 64))); e != store.ErrHidden {
				t.Fatalf("missing undo %v", e)
			}
			root, e := l.publishChild(flow)
			check(t, e)
			if _, e = l.publishChild(callRelease(root.Digest)); e == nil {
				t.Fatal("nested compensation")
			}
			tick := func() { check(t, l.db.Tick(t.Context(), l.scope)) }
			r := l.startFlow(flow, obj{})
			tick()
			tick()
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_REGISTERED'", 2)
			want := "INCIDENT"
			if mode == "cancel" {
				want = "CANCELLED"
				got, e := l.db.Action(t.Context(), l.scope, rand.Text(), r.ID, "cancel", "test", r.Revision+2)
				check(t, e)
				if got.Status != "COMPENSATING" {
					t.Fatal(got)
				}
			} else {
				p, f := l.claimEcho("")
				f.Status = "failure"
				f.Payload = obj{}
				if mode == "unknown" {
					f.Status = "unknown"
				}
				if mode == "rejected" {
					f.Status = "success"
					f.Payload = obj{"text": "finish"}
					want = "REJECTED"
				}
				key := rand.Text()
				for range 2 {
					check(t, l.db.Apply(t.Context(), p, key, f))
				}
			}
			if mode == "unknown" {
				tick()
				l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
				l.count("timers WHERE ns=$1 AND kind='undo'", 0)
				return
			}
			l.count("runs WHERE ns=$1 AND state='COMPENSATING'", 1)
			if mode == "expired" {
				l.now = l.now.Add(time.Hour)
				tick()
				l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
				l.count("children WHERE ns=$1", 2)
				return
			}
			l.count("history h JOIN wf.runs r USING(tenant,ns) WHERE h.ns=$1 AND h.run_id=r.id AND h.event_type='RUN_COMPLETED' AND r.state='COMPENSATING'", 0)
			if mode == "failure" {
				l.restartScheduler()
			} else {
				tick()
			}
			for i, text := range []string{"two", "one"} {
				if i > 0 {
					tick()
				}
				p, f := l.claimEcho(text)
				if mode == "handler_failure" {
					f.Status = "unknown"
					f.Payload = obj{}
				}
				key := rand.Text()
				for range 2 {
					check(t, l.db.Apply(t.Context(), p, key, f))
				}
				tick()
				if mode == "handler_failure" {
					tick()
					l.count("runs WHERE ns=$1 AND state='INCIDENT'", 2)
					l.count("children WHERE ns=$1", 3)
					l.count("history WHERE ns=$1 AND event_type='COMPENSATION_FINISHED'", 0)
					return
				}
			}
			tick()
			l.count("children WHERE ns=$1", 4)
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 2)
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_FINISHED'", 1)
			got, e := l.db.Get(t.Context(), l.scope, r.ID)
			check(t, e)
			if want == "REJECTED" || want == "CANCELLED" {
				l.count("history h JOIN wf.runs r ON h.run_id=r.id AND h.ns=r.ns AND h.tenant=r.tenant WHERE h.ns=$1 AND h.event_type='RUN_COMPLETED' AND r.state IN ('REJECTED','CANCELLED')", 1)
			}
			if got.Status != want {
				t.Fatal(got)
			}
		})
	}
}

func TestReliabilityLongWait(t *testing.T) {
	l := evidenceLab(t)
	l.startFlow(strings.Replace(waiting, "P45D", "P365D", 1), l.caseInput())
	l.now = l.now.Add(365*24*time.Hour - time.Second)
	l.restartScheduler()
	l.count("runs WHERE ns=$1 AND state='WAITING'", 1)
	l.now = l.now.Add(time.Second)
	l.restartScheduler()
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("runs WHERE ns=$1 AND state='REJECTED'", 1)
	l.count("history WHERE ns=$1 AND event_type='WAIT_CLOSED'", 1)
}

func windowFlow(digest string) string {
	return `- {id: first, kind: map, uses: "release:` + digest + `", deadline: 1h, bind: {items: $input.items, limit: 128, window: 8}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {list: $nodes.first.output.results}}
`
}
func TestReliabilityScale(t *testing.T) {
	l := accessLab(t)
	child, e := l.publishChild(immediateChild)
	check(t, e)
	flow := windowFlow(child.Digest)
	const roots = 8
	items := make([]any, 128)
	for i := range items {
		items[i] = obj{"text": fmt.Sprintf("item%03d", i)}
	}
	t0 := time.Now()
	l.startFlow(flow, obj{"items": items})
	l.count("children WHERE ns=$1", 8)
	l.restartScheduler()
	l.count("children WHERE ns=$1", 16)
	l.count("timers WHERE ns=$1 AND fired_at IS NULL AND NOT cancelled", 1)
	for i := 1; i < roots; i++ {
		l.startFlow(flow, obj{"items": items})
	}
	l.count("children WHERE ns=$1", 8*(roots+1))
	start := make(chan struct{})
	done := make(chan error, 4)
	for range 4 {
		go func() {
			<-start
			for range 20 {
				stats, e := l.db.Drain(t.Context(), l.scope, 16)
				if e != nil || stats.Timers == 0 {
					done <- e
					return
				}
			}
			done <- fmt.Errorf("scheduler did not drain")
		}()
	}
	close(start)
	for range 4 {
		check(t, <-done)
	}
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", roots*129)
	l.count("runs WHERE ns=$1 AND snapshot->'Summary'->'list'=input->'items'", roots)
	l.count("children WHERE ns=$1", roots*128)
	l.count("timers WHERE ns=$1 AND fired_at IS NOT NULL", roots)
	l.count("history WHERE ns=$1 AND event_type='MAP_WINDOW_OPENED'", roots*16)
	t.Logf("scale=%d roots x 128 children, window=8, schedulers=4, elapsed=%s including restart", roots, time.Since(t0))
}

func TestReliabilityNestedDrain(t *testing.T) {
	l := accessLab(t)
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	middle, e := l.publishChild(callRelease(leaf.Digest))
	check(t, e)
	flow := windowFlow(middle.Digest)
	items := make([]any, 33)
	for i := range items {
		items[i] = obj{"text": fmt.Sprintf("%d", i)}
	}
	l.sendReceipt(obj{"caseId": rand.Text()})
	l.now = l.now.Add(24 * time.Hour)
	l.startFlow(flow, obj{"items": items})
	for _, limit := range []int{0, 65} {
		if _, e = l.db.Drain(t.Context(), l.scope, limit); e == nil {
			t.Fatal(limit)
		}
	}
	p := l.scope
	p.Pool = "echo"
	if _, e = l.db.Drain(t.Context(), p, 1); e != store.ErrDenied {
		t.Fatal("worker sweep", e)
	}
	stats, e := l.db.Drain(t.Context(), l.scope, 1)
	check(t, e)
	if stats.Timers != 1 {
		t.Fatal(stats)
	}
	l.count("outbox WHERE ns=$1 AND envelope->>'kind'='unmatched'", 1)
	l.count("children WHERE ns=$1", 16)
	l.restartScheduler()
	stats, e = l.db.Drain(t.Context(), l.scope, 64)
	check(t, e)
	if stats.Timers != 36 {
		t.Fatal(stats)
	}
	l.count("children WHERE ns=$1", 66)
	l.count("outbox WHERE ns=$1 AND envelope->>'kind'='unmatched'", 1)
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 67)
	l.count("runs WHERE ns=$1 AND snapshot#>>'{Summary,list,32,child,text}'='32'", 1)
}

// Hold a previously completed child across an intermediate checkpoint.
// The final barrier still rechecks every ordinal.
func TestReliabilityWindowLocks(t *testing.T) {
	l := accessLab(t)
	child, e := l.publishChild(immediateChild)
	check(t, e)
	items := make([]any, 25)
	for i := range items {
		items[i] = obj{"text": "ok"}
	}
	l.startFlow(windowFlow(child.Digest), obj{"items": items})
	check(t, l.db.Tick(t.Context(), l.scope))
	tx, e := l.admin.Begin(t.Context())
	check(t, e)
	defer tx.Rollback(t.Context())
	var id string
	check(t, tx.QueryRow(t.Context(), "SELECT r.id FROM wf.runs r JOIN wf.children c ON r.id=c.child_id AND r.ns=c.ns AND r.tenant=c.tenant WHERE c.ns=$1 AND c.ordinal=0 FOR UPDATE OF r", l.scope.Namespace).Scan(&id))
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	check(t, l.db.Tick(ctx, l.scope))
	l.count("children WHERE ns=$1", 24)
	check(t, tx.Rollback(t.Context()))
	stats, e := l.db.Drain(t.Context(), l.scope, 3)
	check(t, e)
	if stats.Timers != 2 {
		t.Fatal(stats)
	}
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 26)
}

func TestReliabilityCancelCrash(t *testing.T) {
	l := accessLab(t)
	child, e := l.publishChild(undoChild)
	check(t, e)
	r := l.startFlow(windowFlow(child.Digest), obj{"items": []any{obj{"text": "one"}, obj{"text": "two"}}})
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	tx, e := l.admin.Begin(ctx)
	check(t, e)
	defer tx.Rollback(t.Context())
	var pid int
	check(t, tx.QueryRow(ctx, "SELECT pg_backend_pid() FROM wf.runs r JOIN wf.children c ON r.id=c.child_id AND r.ns=c.ns AND r.tenant=c.tenant WHERE c.ns=$1 AND c.ordinal=1 FOR UPDATE OF r", l.scope.Namespace).Scan(&pid))
	key := rand.Text()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReliabilityNewScheduler$")
	cmd.Env = []string{"TEST_CANCEL_RUN=" + r.ID, "TEST_CANCEL_KEY=" + key, "TEST_RESTART_NS=" + l.scope.Namespace, "TEST_RESTART_TIME=" + l.now.Format(time.RFC3339Nano), "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	check(t, cmd.Start())
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	// Ordinal zero is cancelled inside the uncommitted transaction before
	// the second row blocks. A lost client must roll back both the inbox
	// and those child transitions.
	for {
		var waiting bool
		check(t, tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_locks WHERE NOT granted AND $1::int=ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting))
		if waiting {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	check(t, cmd.Process.Kill())
	if cmd.Wait() == nil {
		t.Fatal("cancel client survived")
	}
	// Confirm that the disconnected transaction has released its parent
	// lock before checking for rollback. No commit was sent by the client.
	check(t, tx.Rollback(ctx))
	var locked string
	check(t, l.admin.QueryRow(ctx, "SELECT id FROM wf.runs WHERE ns=$1 AND id=$2 FOR UPDATE", l.scope.Namespace, r.ID).Scan(&locked))
	check(t, l.db.Rebuild(ctx, l.scope))
	l.count("runs WHERE ns=$1 AND state='RUNNING'", 2)
	l.count("runs WHERE ns=$1 AND state='WAITING'", 1)
	l.count("history WHERE ns=$1 AND event_type='RUN_CANCELLED'", 0)
	for range 2 {
		got, e := l.db.Action(ctx, l.scope, key, r.ID, "cancel", "recovery", r.Revision)
		check(t, e)
		if got.Status != "CANCELLED" {
			t.Fatal(got)
		}
	}
	l.count("history WHERE ns=$1 AND event_type='RUN_CANCELLED'", 3)
	l.count("tasks WHERE ns=$1 AND state='CANCELLED'", 2)
	l.count("timers WHERE ns=$1 AND NOT cancelled", 0)
}

func TestReliabilityPoisonTimer(t *testing.T) {
	l := accessLab(t)
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	flow := windowFlow(leaf.Digest)
	input := obj{"items": []any{obj{"text": "ok"}}}
	bad := l.startFlow(flow, input)
	l.now = l.now.Add(time.Minute)
	l.startFlow(flow, input)
	// A damaged snapshot sorts first. It cannot be decoded or committed.
	l.exec("UPDATE wf.runs SET snapshot='false'::jsonb WHERE ns=$1 AND id=$2", bad.ID)
	stats, e := l.db.Drain(t.Context(), l.scope, 3)
	if e == nil || stats.Timers != 1 {
		t.Fatal(stats, e)
	}
	l.count("timers WHERE ns=$1 AND fired_at IS NULL AND NOT cancelled", 1)
	l.count("runs WHERE ns=$1 AND state='WAITING'", 1)
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 3)
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("sweep_retry WHERE ns=$1 AND failures=1", 1)
	l.now = l.now.Add(time.Second)
	if e = l.db.Tick(t.Context(), l.scope); e == nil {
		t.Fatal("failed timer was lost")
	}
}

func TestReliabilityBounds(t *testing.T) {
	l := accessLab(t)
	child, e := l.publishChild(immediateChild)
	check(t, e)
	flow := windowFlow(child.Digest)
	for _, bad := range []string{"limit: 1", "window: 8", "limit: 257, window: 1", "limit: 2, window: 3", "limit: 64, window: 17", "limit: 64, window: 0", "limit: 64, window: 1.5"} {
		if _, e = l.publishChild(strings.Replace(flow, "limit: 128, window: 8", bad, 1)); e == nil {
			t.Fatal(bad)
		}
	}
	input := make([]any, 129)
	for i := range input {
		input[i] = obj{"text": "ok"}
	}
	l.startFlow(flow, obj{"items": input})
	input[127] = obj{"caseId": "other"}
	l.startFlow(flow, obj{"items": input[:128]})
	l.count("children WHERE ns=$1", 0)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 2)
	l.startFlow(flow, obj{"items": input[:19]})
	l.now = l.now.Add(time.Hour)
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("children WHERE ns=$1", 8)
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 3)
}
