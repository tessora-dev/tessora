package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/store"
)

func (l *lab) cutBatch(run string, want int) obj {
	l.t.Helper()
	view := l.segmentStatus(run)
	return l.call("ops", "registry/runs/"+run+"/recovery", obj{"action": "continue", "reason": "history_limit", "reference": "OPS-27", "revision": view["revision"], "target": view["pendingVisit"]}, want)
}
func (l *lab) batchDue(run string) time.Time {
	l.t.Helper()
	var due time.Time
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT due_at FROM wf.timers WHERE ns=$1 AND run_id=$2 AND kind='children' AND NOT cancelled AND fired_at IS NULL", l.scope.Namespace, run).Scan(&due))
	return due
}
func TestBarrierContinue(t *testing.T) {
	l := operatorLab(t)
	root := l.startBatch("one", "two", "three", "four", "five")
	due := l.batchDue(root.ID)
	p, f := l.claimEcho("one")
	l.applyItem("two", "success")
	l.cutBatch(root.ID, 409)
	check(t, l.db.Rebuild(t.Context(), l.scope))
	check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	next := l.cutBatch(root.ID, 200)["next"].(string)
	if !due.Equal(l.batchDue(next)) || l.segmentStatus(root.ID)["next"] != next {
		t.Fatal("deadline or link")
	}
	l.cutBatch(next, 409)
	check(t, l.db.Rebuild(t.Context(), l.scope))
	l.batchTick()
	l.applyItem("four", "success")
	bad := l.applyItem("three", "failure")
	l.batchTick()
	l.cutBatch(next, 409)
	v := l.segmentStatus(next)
	l.call("ops", "registry/runs/"+next+"/recovery", obj{"action": "restart", "reason": "transient_failure", "reference": "OPS-27", "target": bad.Run, "revision": v["revision"]}, 200)
	l.applyItem("three", "success")
	last := l.cutBatch(next, 200)["next"].(string)
	if !due.Equal(l.batchDue(last)) {
		t.Fatal("reset deadline")
	}
	l.batchTick()
	l.applyItem("five", "success")
	l.batchTick()
	l.checkBatch(last, "one", "two", "three", "four", "five")
	l.count("children WHERE ns=$1", 7)
	l.count("children WHERE ns=$1 AND generation=1 AND ordinal=2", 1)
}
func TestBarrierAutomatic(t *testing.T) {
	l := operatorLab(t)
	l.db.ContinueAfter = 4
	run := l.startBatch("one", "two", "three")
	advance := func(id string) string {
		t.Helper()
		view := l.segmentStatus(id)
		if view["status"] != "CONTINUED" {
			t.Fatal(view)
		}
		next := view["next"].(string)
		if l.segmentStatus(next)["previous"] != id {
			t.Fatal("link")
		}
		check(t, l.db.Rebuild(t.Context(), l.scope))
		l.batchTick()
		return next
	}
	id := advance(run.ID)
	l.applyItem("two", "success")
	l.applyItem("one", "success")
	l.batchTick()
	id = advance(id)
	l.applyItem("three", "success")
	l.batchTick()
	id = advance(id)
	l.checkBatch(id, "one", "two", "three")
	l.count("children WHERE ns=$1", 4)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 3)
}

// Stop the subprocess immediately before the outer transaction sends COMMIT.
// The released savepoint has already inserted the successor and both seals.
type barrierCrash struct{ released, inserted bool }

func (b *barrierCrash) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	sql := strings.ToLower(q.SQL)
	if strings.Contains(sql, "insert into wf.runs") {
		b.inserted = true
	}
	if strings.HasPrefix(sql, "release savepoint") {
		b.released = true
	}
	if b.released && b.inserted && sql == "commit" {
		os.Exit(77)
	}
	return ctx
}
func (*barrierCrash) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestBarrierRollback(t *testing.T) {
	if ns := os.Getenv("TESSORA_BARRIER_CRASH_NS"); ns != "" {
		cfg, e := pgxpool.ParseConfig(os.Getenv("TESSORA_TEST_DATABASE"))
		check(t, e)
		cfg.ConnConfig.Tracer = &barrierCrash{}
		pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
		check(t, e)
		defer pool.Close()
		pack, e := procurementpack.New()
		check(t, e)
		db := bpm.Install(store.Store{Pool: pool, Pack: pack, ID: rand.Text, WorkflowRecovery: true, ContinueAfter: 4})
		check(t, db.Tick(t.Context(), store.Principal{Tenant: "acme", Namespace: ns, Actor: "kernel"}))
		t.Fatal("did not reach commit")
	}
	l := operatorLab(t)
	root := l.startBatch("one", "two", "three")
	l.applyItem("one", "success")
	l.applyItem("two", "success")
	due := l.batchDue(root.ID)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestBarrierRollback$")
	cmd.Env = []string{"TESSORA_BARRIER_CRASH_NS=" + l.scope.Namespace, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 77 {
		t.Fatal("unexpected crash point", err)
	}
	if l.segmentStatus(root.ID)["status"] != "WAITING" || !due.Equal(l.batchDue(root.ID)) {
		t.Fatal("partial cut")
	}
	l.count("history WHERE ns=$1 AND event_type IN ('SEGMENT_STARTED','SEGMENT_CLOSED')", 0)
	l.db.ContinueAfter = 4
	check(t, l.db.Rebuild(ctx, l.scope))
	l.batchTick()
	next := l.segmentStatus(root.ID)["next"].(string)
	l.db.ContinueAfter = 0
	l.batchTick()
	l.applyItem("three", "success")
	l.batchTick()
	l.checkBatch(next, "one", "two", "three")
}

func TestBarrierRedelivery(t *testing.T) {
	l := operatorLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url := localNATS(t)
	b := testBroker(t, "acme", url)
	b.Service = l.scope
	b.DB.Pack = l.db.Pack
	c, e := b.Setup(ctx)
	check(t, e)
	info, e := c.Info(ctx)
	check(t, e)
	cfg := info.Config
	cfg.AckWait = time.Second
	c, e = b.JS.UpdateConsumer(ctx, "RESULTS", cfg)
	check(t, e)
	root := l.startBatch("one", "two", "three")
	l.applyItem("two", "success")
	p, f := l.claimEcho("one")
	b.Workers["echo"] = p
	id := rand.Text()
	raw, e := json.Marshal(obj{"id": id, "kind": "result", "version": 1, "tenant": p.Tenant, "namespace": p.Namespace, "pool": p.Pool, "executionId": f.Run, "taskId": f.Task, "dispatchId": f.Dispatch, "attemptId": f.Attempt, "epoch": f.Epoch, "status": "success", "payload": f.Payload})
	check(t, e)
	ack, e := b.JS.Publish(ctx, "evt.v1.acme.echo.result", raw, jetstream.WithMsgID(id))
	check(t, e)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReliabilityCrashConsumer$")
	cmd.Env = []string{"TEST_RESTART_NS=" + p.Namespace, "TEST_REPLAY_BROKER=" + url, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	var exit *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 76 {
		t.Fatal("missing consumer crash", err)
	}
	l.db.ContinueAfter = 4
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- l.db.Tick(ctx, l.scope) }()
	}
	for range 2 {
		check(t, <-done)
	}
	next := l.segmentStatus(root.ID)["next"].(string)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED'", 1)
	check(t, l.db.Rebuild(ctx, l.scope))
	m, e := c.Next(jetstream.FetchMaxWait(6 * time.Second))
	check(t, e)
	meta, e := m.Metadata()
	check(t, e)
	if meta.NumDelivered != 2 || meta.Sequence.Stream != ack.Sequence {
		t.Fatal("missing redelivery")
	}
	check(t, b.Receive(ctx, m))
	info, e = c.Info(ctx)
	check(t, e)
	if info.AckFloor.Stream != ack.Sequence {
		t.Fatal("ack pending")
	}
	l.db.ContinueAfter = 0
	l.batchTick()
	l.applyItem("three", "success")
	l.batchTick()
	l.checkBatch(next, "one", "two", "three")
	l.count("children WHERE ns=$1", 4)
	l.count("outputs WHERE ns=$1", 4)
}

func TestBarrierGuard(t *testing.T) {
	for _, mode := range []string{"prefix", "due", "expired", "predecessor", "input", "delete_segment", "cancel", "unknown", "cursor"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			root := l.startBatch("one", "two", "three")
			l.applyItem("two", "success")
			if mode == "unknown" {
				l.applyItem("one", "unknown")
				l.cutBatch(root.ID, 409)
				l.db.ContinueAfter = 4
				l.batchTick()
				l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED'", 0)
				if l.segmentStatus(root.ID)["status"] != "INCIDENT" {
					t.Fatal("unknown skipped")
				}
				return
			}
			l.applyItem("one", "success")
			next := l.cutBatch(root.ID, 200)["next"].(string)
			switch mode {
			case "prefix":
				l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Segment,Barrier,Results,1,text}','"forged"') WHERE ns=$1 AND id=$2`, next)
			case "input":
				l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Input,rows,2,label}','"forged"') WHERE ns=$1 AND id=$2`, next)
			case "cursor":
				l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,ARRAY['Visits',snapshot->>'Pending','Spawned'],'3') WHERE ns=$1 AND id=$2`, next)
			case "delete_segment":
				l.exec("UPDATE wf.runs SET snapshot=snapshot-'Segment' WHERE ns=$1 AND id=$2", next)
			case "predecessor":
				l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Outputs,first,result,text}','"forged"') WHERE ns=$1 AND id=$2`, root.ID)
			case "due":
				l.exec("UPDATE wf.timers SET due_at=due_at+interval '1 hour' WHERE ns=$1 AND run_id=$2", next)
			case "cancel":
				_, e := l.db.Action(t.Context(), l.scope, rand.Text(), next, "cancel", "operator", 1)
				check(t, e)
			case "expired":
				l.now = l.batchDue(next)
			}
			l.batchTick()
			want := "MISSING_EVIDENCE"
			if mode == "expired" {
				want = "MAP_DEADLINE"
			}
			if mode != "cancel" {
				l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='"+want+"'", 1)
			}
			l.count("children WHERE ns=$1", 3)
			l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
		})
	}
}

func TestBarrierReceipt(t *testing.T) {
	l := operatorLab(t)
	root := l.startBatch("one", "two")
	l.applyItem("one", "success")
	l.applyItem("two", "success")
	v := l.segmentStatus(root.ID)
	cmd := store.RecoveryCommand{Action: "continue", Reason: "history_limit", Reference: "OPS-27", Target: v["pendingVisit"].(string), Revision: int(v["revision"].(float64))}
	key := rand.Text()
	cred := store.Credentials{Token: l.sessions["ops"].Token}
	done := make(chan error, 2)
	for range 2 {
		go func() {
			_, e := l.db.RecoverWorkflow(t.Context(), l.scope, cred, root.ID, key, cmd)
			done <- e
		}()
	}
	for range 2 {
		check(t, <-done)
	}
	next := l.segmentStatus(root.ID)["next"].(string)
	if _, e := l.db.RecoverWorkflow(t.Context(), l.scope, cred, root.ID, rand.Text(), cmd); e == nil {
		t.Fatal("stale revision")
	}
	cmd.Reference = "OPS-28"
	if _, e := l.db.RecoverWorkflow(t.Context(), l.scope, cred, root.ID, key, cmd); !errors.Is(e, store.ErrReused) {
		t.Fatal("key reuse", e)
	}
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED'", 1)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 1)
	l.batchTick()
	l.checkBatch(next, "one", "two")
}

func TestBarrierParallelWait(t *testing.T) {
	l := operatorLab(t)
	leaf, e := l.publishComposition(l.compositionSource("echo-row"))
	check(t, e)
	l.db.ContinueAfter = 4
	rel := l.dataRelease("1.0.0", `control: {version: 1, vars: {}}
data: {text: {type: string, minLength: 1}}
nodes:
- {id: first, kind: fork, pair: collect, edges: {a: left, b: right}}
- {id: left, kind: call, uses: "release:`+leaf.Digest+`", bind: {input: {text: $input.text, position: 0}, returns: {text: {type: string}, position: {type: integer}}}, edges: {ok: collect}}
- {id: right, kind: call, uses: "release:`+leaf.Digest+`", bind: {input: {text: two, position: 1}, returns: {text: {type: string}, position: {type: integer}}}, edges: {ok: collect}}
- {id: collect, kind: join, pair: first, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`)
	root, e := l.db.Start(t.Context(), l.scope, rand.Text(), rel.ID, "both", obj{"text": "one"})
	check(t, e)
	l.applyItem("one", "success")
	l.batchTick()
	l.applyItem("two", "success")
	l.batchTick()
	if l.segmentStatus(root.ID)["status"] != "COMPLETED" {
		t.Fatal("split open fork")
	}
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED'", 0)
}
