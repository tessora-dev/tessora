package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func (l *lab) upgradePair(source string) (store.Release, store.Release) {
	return l.mixedRelease(source), l.mixedRelease(strings.NewReplacer("version: 1.0.0", "version: 1.1.0", "done", "updated", "rows:", "upgraded:").Replace(source))
}

func TestUpgrade041Capacity(t *testing.T) {
	if os.Getenv("TESSORA_UPGRADE_SCALE") != "1" {
		t.Skip("opt-in 10k active roots")
	}
	l := operatorLab(t)
	src := strings.Replace(map040(l.mixedRelease(mixedForward).Digest), "start: first", "start: entry", 1)
	src = strings.Replace(src, "nodes:\n", "nodes:\n- {id: entry, kind: task, uses: text.echo@1.0.0, bind: {text: hello}, edges: {ok: first}}\n", 1)
	old, next := l.upgradePair(src)
	start := time.Now()
	run := l.mixedStart(old, obj{"items": []any{"one", "two", "three"}})
	pool, f := l.claimEcho("")
	f.Payload = obj{"text": "hello"}
	check(t, l.db.Apply(t.Context(), pool, rand.Text(), f))
	owner := l.scope
	owner.Actor = "bob"
	ctx := t.Context()
	const total = 10000
	const workers = 8
	done := make(chan error, workers)
	for lane := range workers {
		go func() {
			for k := 1 + lane; k < total; k += workers {
				if _, e := l.db.Start(ctx, owner, rand.Text(), old.ID, rand.Text(), obj{"items": []any{"held"}}); e != nil {
					done <- e
					return
				}
			}
			done <- nil
		}()
	}
	for range workers {
		check(t, <-done)
	}
	t.Log("created", total, time.Since(start))
	path := "registry/runs/" + run.ID + "/recovery"
	start = time.Now()
	plan := l.call("ops", path, obj{"action": "planUpgrade", "release": next.ID, "reference": "OPS-41"}, 200)
	if plan["added"] != float64(total) {
		t.Fatal(plan)
	}
	t.Log("plan", time.Since(start))
	start = time.Now()
	ready := 0
	for i := 0; i < total; i += 32 {
		result := l.call("ops", path, obj{"action": "scanUpgrade", "limit": min(32, total-i), "job": plan["job"]}, 200)
		ready += int(result["ready"].(float64))
	}
	if ready != 1 {
		t.Fatal(ready)
	}
	t.Log("scan", time.Since(start))
	l.call("ops", path, obj{"action": "drainUpgrade", "job": plan["job"]}, 200)
	l.call("ops", path, obj{"action": "advanceUpgrade", "limit": 32, "job": plan["job"]}, 200)
	l.count("upgrade_item WHERE ns=$1 AND result='migrated'", 1)
	l.count("upgrade_item WHERE ns=$1 AND result='blocked'", 9999)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 1)
	l.call("ops", path, obj{"action": "finishUpgrade", "job": plan["job"]}, 409)
	l.call("ops", path, obj{"action": "abortUpgrade", "job": plan["job"]}, 200)
}

func TestUpgrade041Crash(t *testing.T) {
	if ns := os.Getenv("TESSORA_UPGRADE_CRASH_NS"); ns != "" {
		cfg, e := pgxpool.ParseConfig(os.Getenv("TESSORA_TEST_DATABASE"))
		check(t, e)
		cfg.ConnConfig.Tracer = &barrierCrash{}
		pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
		check(t, e)
		defer pool.Close()
		pack, e := procurementpack.New()
		check(t, e)
		db := bpm.Install(store.Store{Pool: pool, Pack: pack, ID: rand.Text, WorkflowRecovery: true})
		var args [4]string
		check(t, json.NewDecoder(os.Stdin).Decode(&args))
		_, e = db.RecoverWorkflow(t.Context(), store.Principal{Tenant: "acme", Namespace: ns, Actor: "kernel"}, store.Credentials{Token: args[0]}, args[1], args[2], store.RecoveryCommand{Action: "advanceUpgrade", Job: args[3], Limit: 1})
		t.Fatal("missed crash", e)
	}
	l := operatorLab(t)
	old, next := l.upgradePair(map040(l.mixedRelease(mixedForward).Digest))
	var root store.Run
	for range 3 {
		root = l.mixedStart(old, obj{"items": []any{"one", "two", "three"}})
	}
	path := "registry/runs/" + root.ID + "/recovery"
	job := l.call("ops", path, obj{"action": "planUpgrade", "release": next.ID, "reference": "OPS-41"}, 200)["job"].(string)
	l.call("ops", path, obj{"action": "scanUpgrade", "limit": 3, "job": job}, 200)
	l.call("ops", path, obj{"action": "drainUpgrade", "job": job}, 200)
	l.call("ops", path, obj{"action": "advanceUpgrade", "limit": 1, "job": job}, 200)
	key := rand.Text()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUpgrade041Crash$")
	cmd.Env = []string{"TESSORA_UPGRADE_CRASH_NS=" + l.scope.Namespace, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	args, _ := json.Marshal([]string{l.sessions["ops"].Token, root.ID, key, job})
	cmd.Stdin = strings.NewReader(string(args))
	var exit *exec.ExitError
	if e := cmd.Run(); !errors.As(e, &exit) || exit.ExitCode() != 77 {
		t.Fatalf("unexpected exit %v", e)
	}
	l.count("upgrade_item WHERE ns=$1 AND result='ready'", 2)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 1)
	l.count("upgrade_log WHERE ns=$1 AND result='migrated'", 1)
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	request := store.RecoveryCommand{Action: "advanceUpgrade", Job: job, Limit: 1}
	result := make(chan error, 2)
	for range 2 {
		go func() {
			_, e := l.db.RecoverWorkflow(ctx, l.scope, creds, root.ID, key, request)
			result <- e
		}()
	}
	for range 2 {
		check(t, <-result)
	}
	request.Limit = 2
	_, e := l.db.RecoverWorkflow(ctx, l.scope, creds, root.ID, key, request)
	if !errors.Is(e, store.ErrReused) {
		t.Fatal(e)
	}
	l.count("upgrade_item WHERE ns=$1 AND result='ready'", 1)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 2)
	l.count("upgrade_log WHERE ns=$1 AND result='migrated' AND actor='ops' AND successor IS NOT NULL", 2)
	l.call("ops", path, obj{"action": "abortUpgrade", "job": job}, 200)
	l.call("ops", path, obj{"action": "advanceUpgrade", "limit": 1, "job": job}, 409)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 2)
	l.count("upgrade_log WHERE ns=$1 AND result='aborted'", 1)
	operatorLab(t).call("ops", path, obj{"action": "upgradeStatus", "job": job, "limit": 1}, 404)

}

func TestUpgrade041Compensating(t *testing.T) {
	l := operatorLab(t)
	forward, e := l.publishChild(immediateChild)
	check(t, e)
	undo, e := l.publishChild(undoChild)
	check(t, e)
	src := fmt.Sprintf(`apiVersion: wf/v1
kind: Workflow
name: flow
namespace: lab
version: 1.0.0
start: first
nodes:
- {id: first, kind: call, deadline: 1h, uses: "release:%s", bind: {input: {text: one}, compensate: "release:%s"}, edges: {ok: finish}}
- {id: finish, kind: task, uses: text.echo@1.0.0, bind: {text: finish}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`, forward.Digest, undo.Digest)
	old, next := l.upgradePair(src)
	root := l.mixedStart(old, obj{})
	l.batchTick()
	current, e := l.db.Action(t.Context(), l.scope, rand.Text(), root.ID, "cancel", "stop", root.Revision+1)
	check(t, e)
	if current.Status != "COMPENSATING" {
		t.Fatal(current.Status)
	}
	path := "registry/runs/" + root.ID + "/recovery"
	job := l.call("ops", path, obj{"action": "planUpgrade", "release": next.ID, "reference": "OPS-41"}, 200)["job"]
	scan := obj{"action": "scanUpgrade", "job": job, "limit": 1}
	if res := l.call("ops", path, scan, 200); res["blocked"] != float64(1) {
		t.Fatal(res)
	}
	l.call("ops", path, obj{"action": "drainUpgrade", "job": job}, 200)
	finish := obj{"action": "finishUpgrade", "job": job}
	l.call("ops", path, finish, 409)
	l.batchTick()
	l.applyItem("one", "success")
	l.batchTick()
	l.count("history WHERE ns=$1 AND event_type='COMPENSATION_FINISHED'", 1)
	if res := l.call("ops", path, scan, 200); res["settled"] != float64(1) {
		t.Fatal(res)
	}
	l.call("ops", path, finish, 200)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
}

func TestUpgrade041Locks(t *testing.T) {
	l := operatorLab(t)
	old, next := l.upgradePair(map040(l.mixedRelease(mixedForward).Digest))
	root := l.mixedStart(old, obj{"items": []any{"one", "two", "three"}})
	path := "registry/runs/" + root.ID + "/recovery"
	job := l.call("ops", path, obj{"action": "planUpgrade", "release": next.ID, "reference": "OPS-41"}, 200)["job"]
	scan := obj{"action": "scanUpgrade", "job": job, "limit": 2}
	l.call("ops", path, scan, 200)
	drain := obj{"action": "drainUpgrade", "job": job}
	lock := func(mode string) func() {
		tx, e := l.admin.Begin(t.Context())
		check(t, e)
		_, e = tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock"+mode+"(hashtextextended($1,1))", l.scope.Tenant+"/"+l.scope.Namespace+"/release/"+old.ID)
		check(t, e)
		t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
		return func() { check(t, tx.Commit(t.Context())) }
	}
	// An overlapping admission keeps the drain from publishing a partial roster.
	release := lock("_shared")
	l.call("ops", path, drain, 409)
	release()
	// A scheduler holding a run row must not wait behind the exclusive lock.
	release = lock("")
	l.db.AutoMixed = true
	l.db.ContinueAfter = 4
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	check(t, l.db.Tick(ctx, l.scope))
	release()
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
	l.call("ops", path, drain, 200)
	res := l.call("ops", path, obj{"action": "advanceUpgrade", "job": job, "limit": 1}, 200)
	if res["moved"] != float64(0) || res["blocked"] != float64(1) {
		t.Fatal(res)
	}
	l.count("upgrade_item WHERE ns=$1 AND issues=ARRAY['stale_revision']", 1)
	l.batchTick()
	l.call("ops", path, scan, 200)
	l.call("ops", path, obj{"action": "finishUpgrade", "job": job}, 200)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
	l.call("ops", path, obj{"action": "reopenUpgrade", "job": job}, 200)
	l.mixedStart(old, obj{"items": []any{"new"}})
}

func TestUpgrade041Isolation(t *testing.T) {
	l := operatorLab(t)
	old, next := l.upgradePair(map040(l.mixedRelease(mixedForward).Digest))
	in := obj{"items": []any{"one", "two", "three"}}
	root := l.mixedStart(old, in)
	other := l.mixedStart(old, in)
	p := l.scope
	p.Actor = "ops"
	own, e := l.db.Start(t.Context(), p, rand.Text(), old.ID, rand.Text(), in)
	check(t, e)
	path := "registry/runs/" + root.ID + "/recovery"
	plan := obj{"action": "planUpgrade", "release": next.ID, "reference": "OPS-41"}
	l.call("ops", "registry/runs/"+own.ID+"/recovery", plan, 403)
	job := l.call("ops", path, plan, 200)["job"]
	scan := obj{"action": "scanUpgrade", "job": job, "limit": 3}
	l.call("ops", path, scan, 200)
	l.call("ops", path, obj{"action": "drainUpgrade", "job": job}, 200)
	status := obj{"action": "upgradeStatus", "job": job, "limit": 3}
	if rows := l.call("ops", path, status, 200)["items"].([]any); len(rows) != 2 {
		t.Fatal(rows)
	}
	l.call("ops", "registry/runs/"+other.ID+"/recovery", status, 404)
	l.call("ops", path, obj{"action": "advanceUpgrade", "job": job, "limit": 33}, 422)
	locked, e := l.admin.Begin(t.Context())
	check(t, e)
	defer locked.Rollback(context.Background())
	_, e = locked.Exec(t.Context(), "SELECT id FROM wf.runs WHERE ns=$1 AND id=$2 FOR UPDATE", l.scope.Namespace, other.ID)
	check(t, e)
	step := obj{"action": "advanceUpgrade", "job": job, "limit": 3}
	if res := l.call("ops", path, step, 200); res["moved"] != float64(1) || res["blocked"] != float64(1) {
		t.Fatal(res)
	}
	check(t, locked.Rollback(t.Context()))
	l.call("ops", path, scan, 200)
	l.call("ops", path, step, 200)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 2)
	l.call("ops", path, obj{"action": "finishUpgrade", "job": job}, 409)
	l.call("ops", path, obj{"action": "abortUpgrade", "job": job}, 200)
	if _, e = l.db.Start(t.Context(), p, rand.Text(), old.ID, rand.Text(), in); errors.Is(e, kernel.ErrConflict) {
		t.Fatal("fence retained")
	} else {
		check(t, e)
	}
}
