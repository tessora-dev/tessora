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

	"github.com/jackc/pgx/v5/pgxpool"

	procurementpack "example.com/tessora/examples/procurement/pack"
	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func map040(pin string) string {
	return lifecycle039 + `- {id: first, kind: map, deadline: 5m, uses: "release:` + pin + `", bind: {limit: 4, window: 2, items: $input.items, project: {text: $item}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {rows: $nodes.first.output.results}}
`
}

func TestContinuity040Map(t *testing.T) {
	l := operatorLab(t)
	src := map040(l.mixedRelease(mixedForward).Digest)
	root := l.mixedStart(l.mixedRelease(src), obj{"items": []any{"secret-one", "secret-two", "secret-three"}})
	due := l.batchDue(root.ID)
	path := "registry/runs/" + root.ID + "/recovery"
	status := l.segmentStatus(root.ID)
	v2 := strings.NewReplacer("version: 1.0.0", "version: 1.1.0", "done", "updated", "rows:", "upgraded:").Replace(src)
	good := l.mixedRelease(v2)
	preview := obj{"action": "previewUpgrade", "revision": status["revision"], "target": status["pendingVisit"], "release": good.ID}
	l.call("john", path, preview, 403)
	if got := l.call("ops", path, preview, 200); got["compatible"] != true {
		t.Fatal(got)
	}
	l.count("runs WHERE ns=$1", 3)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
	for _, bad := range []struct{ from, to, issue string }{{"window: 2", "window: 1", "node:first"}, {"maxItems: 4", "maxItems: 3", "input_schema"}} {
		preview["release"] = l.mixedRelease(strings.Replace(v2, bad.from, bad.to, 1)).ID
		if got := l.call("ops", path, preview, 200); got["compatible"] != false || got["issue"] != bad.issue {
			t.Fatal(got)
		}
	}
	req := store.RecoveryCommand{Action: "migrate", Reason: "version_upgrade", Reference: "OPS-40", Revision: root.Revision, Target: status["pendingVisit"].(string), Release: good.ID}
	creds := store.Credentials{Token: l.sessions["ops"].Token}
	result := make(chan error, 2)
	for range 2 {
		go func() {
			_, e := l.db.RecoverWorkflow(t.Context(), l.scope, creds, root.ID, rand.Text(), req)
			result <- e
		}()
	}
	a, b := <-result, <-result
	if !(a == nil && errors.Is(b, kernel.ErrConflict) || b == nil && errors.Is(a, kernel.ErrConflict)) {
		t.Fatal(a, b)
	}
	next := l.segmentStatus(root.ID)["next"].(string)
	if !l.batchDue(next).Equal(due) {
		t.Fatal("new deadline")
	}
	l.restartScheduler()
	l.batchTick()
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 1)
	l.count("children WHERE ns=$1", 3)
	l.count(`runs WHERE ns=$1 AND snapshot->'Summary'->'upgraded'='[{"text":"secret-one"},{"text":"secret-two"},{"text":"secret-three"}]'::jsonb`, 1)
	page := l.call("ops", path, obj{"action": "lineage", "limit": 1}, 200)
	if page["latest"] != next || page["more"] != true || len(page["trees"].([]any)[0].(obj)["nodes"].([]any)) != 3 {
		t.Fatal(page)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "secret-") {
		t.Fatal("leaked input")
	}
	l.call("ops", path, obj{"action": "segments", "limit": 1, "cursor": page["cursor"]}, 409)
	l.call("ops", path, obj{"action": "lineage", "limit": 9}, 422)
	operatorLab(t).call("ops", path, obj{"action": "lineage", "limit": 1}, 404)
	tail := l.call("ops", "registry/runs/"+next+"/recovery", obj{"action": "lineage", "limit": 1, "cursor": page["cursor"]}, 200)
	if tail["root"] != root.ID || tail["more"] != false || len(tail["trees"].([]any)[0].(obj)["nodes"].([]any)) != 2 {
		t.Fatal(tail)
	}
}

func TestContinuity040Pause(t *testing.T) {
	t.Run("rootLease", func(t *testing.T) {
		l := operatorLab(t)
		_, leaf := l.nested039()
		src := strings.Replace(map040(leaf), "start: first", "start: entry", 1)
		src = strings.Replace(src, "nodes:\n", "nodes:\n- {id: entry, kind: task, uses: text.echo@1.0.0, bind: {text: hello}, edges: {ok: first}}\n", 1)
		root := l.mixedStart(l.mixedRelease(src), obj{"items": []any{"one"}})
		p, f := l.claimEcho("")
		if _, e := l.flip(root, rand.Text()); !errors.Is(e, kernel.ErrConflict) {
			t.Fatal(e)
		}
		l.count("runs WHERE ns=$1 AND state='RUNNING'", 1)
		f.Payload = obj{"text": "hello"}
		check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
		l.count("children WHERE ns=$1", 1)
	})

	for _, mode := range []string{"resume", "lease", "expired", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			middle, _ := l.nested039()
			root := l.mixedStart(l.mixedRelease(map040(middle)), obj{"items": []any{"one", "two"}})
			due := l.batchDue(root.ID)
			if mode == "lease" {
				l.claimEcho("two")
				if _, e := l.flip(root, rand.Text()); !errors.Is(e, kernel.ErrConflict) {
					t.Fatal(e)
				}
				l.count("runs WHERE ns=$1 AND state IN ('PAUSED','PAUSING')", 0)
				l.count("history WHERE ns=$1 AND event_type='TREE_CONTROL'", 0)
				return
			}
			key := rand.Text()
			paused, e := l.flip(root, key)
			check(t, e)
			again, e := l.flip(root, key)
			check(t, e)
			if again != paused || paused.Status != "PAUSED" {
				t.Fatal(again)
			}
			l.count("runs WHERE ns=$1 AND state='PAUSED'", 5)
			l.restartScheduler()
			if mode == "cancel" {
				_, e = l.db.Action(t.Context(), l.scope, rand.Text(), root.ID, "cancel", "stop", paused.Revision)
				check(t, e)
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 5)
				return
			}
			if mode == "expired" {
				l.now = l.now.Add(6 * time.Minute)
				l.batchTick()
			}
			l.count("runs WHERE ns=$1 AND state='PAUSED'", 5)
			_, e = l.flip(paused, rand.Text())
			check(t, e)
			if !due.Equal(l.batchDue(root.ID)) {
				t.Fatal("extended deadline")
			}
			if mode == "expired" {
				l.batchTick()
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 4)
				l.count("outbox WHERE ns=$1", 2)
				return
			}
			l.count("outbox WHERE ns=$1", 4)
			l.applyItem("two", "success")
			l.applyItem("one", "success")
			for range 3 {
				l.batchTick()
			}
			l.count("runs WHERE ns=$1 AND state='COMPLETED'", 5)
		})
	}
}

func TestContinuity040Human(t *testing.T) {
	for _, mode := range []string{"automatic", "expired", "migrate"} {
		t.Run(mode, func(t *testing.T) {
			l := cutLab(t)
			l.db.AutoMixed = true
			l.db.ContinueAfter = 4
			in := l.caseInput()
			src := mixedParent(l.mixedRelease(mixedChild).Digest)
			root := l.mixedStart(l.mixedRelease(src), in)
			due := l.batchDue(root.ID)
			child := l.tree039(root.ID)["nodes"].([]any)[1].(obj)["id"].(string)
			path := l.path(child)
			body := decision(l.call("john", path, nil, 200))
			decide := func() error {
				_, e := bpm.Human(t.Context(), l.db, l.scope, store.Credentials{Token: l.sessions["john"].Token}, "decide", strings.TrimPrefix(path, "human-tasks/"), rand.Text(), "", bpm.HumanCommand{Revision: 1, Action: "approve", EvidenceDigest: body["evidenceDigest"].(string)})
				return e
			}
			st := l.segmentStatus(root.ID)
			release := l.mixedRelease(strings.Replace(src, "version: 1.0.0", "version: 1.1.0", 1))
			got := l.call("ops", "registry/runs/"+root.ID+"/recovery", obj{"action": "previewUpgrade", "revision": st["revision"], "target": st["pendingVisit"], "release": release.ID}, 200)
			if got["issue"] != "unsafe_checkpoint" {
				t.Fatal(got)
			}
			paused, e := l.flip(root, rand.Text())
			check(t, e)
			if e = decide(); !errors.Is(e, kernel.ErrConflict) {
				t.Fatal(e)
			}
			l.sendReceipt(in)
			l.count("signals WHERE ns=$1 AND consumed_by IS NULL", 1)
			l.count("decision WHERE ns=$1", 0)
			if mode == "expired" {
				l.now = l.now.Add(6 * time.Minute)
			}
			_, e = l.flip(paused, rand.Text())
			check(t, e)
			if mode == "expired" {
				l.batchTick()
				l.count("signals WHERE ns=$1 AND consumed_by IS NULL", 1)
				l.count("decision WHERE ns=$1", 0)
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 1)
				return
			}
			l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL", 1)
			check(t, decide())
			if mode == "migrate" {
				st = l.segmentStatus(root.ID)
				l.call("ops", "registry/runs/"+root.ID+"/recovery", obj{"action": "migrate", "reason": "version_upgrade", "reference": "OPS-41", "revision": st["revision"], "target": st["pendingVisit"], "release": release.ID}, 200)
				l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED' AND payload->>'action'='migrate'", 1)
			} else {
				l.batchTick()
				l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED' AND payload->>'action'='automatic'", 1)
			}
			st = l.segmentStatus(root.ID)
			next, ok := st["next"].(string)
			if !ok || !due.Equal(l.batchDue(next)) {
				t.Fatal(st)
			}
			l.restartScheduler()
			l.count("decision WHERE ns=$1", 1)
			l.count("children WHERE ns=$1", 1)
			l.count("runs WHERE ns=$1 AND snapshot->'Summary'->>'answer'='order'", 1)
		})
	}
}

func TestContinuity040Fork(t *testing.T) {
	l := operatorLab(t)
	_, leaf := l.nested039()
	src := lifecycle039 + `- {id: first, kind: fork, pair: collect, edges: {a: left, b: right}}
- {id: left, kind: call, uses: "release:` + leaf + `", bind: {input: {text: one}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: collect}}
- {id: right, kind: call, uses: "release:` + leaf + `", bind: {input: {text: two}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: collect}}
- {id: collect, kind: join, pair: first, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	root := l.mixedStart(l.mixedRelease(src), obj{"items": []any{"one", "two"}})
	paused, e := l.flip(root, rand.Text())
	check(t, e)
	l.count("runs WHERE ns=$1 AND state='PAUSED'", 3)
	if _, e = l.db.Action(t.Context(), l.scope, rand.Text(), root.ID, "pause", "repeat", paused.Revision); !errors.Is(e, kernel.ErrConflict) {
		t.Fatal(e)
	}
	resumed, e := l.flip(paused, rand.Text())
	check(t, e)
	if resumed.Status != "WAITING" {
		t.Fatal(resumed)
	}
	l.applyItem("two", "success")
	l.batchTick()
	l.applyItem("one", "success")
	l.batchTick()
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
}

func TestContinuity040Compensation(t *testing.T) {
	if ns := os.Getenv("TESSORA_MIXED_CRASH_NS"); ns != "" {
		cfg, e := pgxpool.ParseConfig(os.Getenv("TESSORA_TEST_DATABASE"))
		check(t, e)
		cfg.ConnConfig.Tracer = &barrierCrash{}
		pool, e := pgxpool.NewWithConfig(t.Context(), cfg)
		check(t, e)
		defer pool.Close()
		pack, e := procurementpack.New()
		check(t, e)
		db := bpm.Install(store.Store{Pool: pool, Pack: pack, ID: rand.Text, WorkflowRecovery: true, AutoMixed: true, ContinueAfter: 4})
		check(t, db.Tick(t.Context(), store.Principal{Tenant: "acme", Namespace: ns, Actor: "kernel"}))
		t.Fatal("missed commit")
	}
	l := operatorLab(t)
	forward := l.mixedRelease(mixedForward)
	middle, _ := l.nested039()
	src := lifecycle039 + `- {id: first, kind: forEach, bind: {items: $input.items, limit: 4}, edges: {body: send, done: done}}
- {id: send, kind: call, deadline: 5m, uses: "release:` + forward.Digest + `", bind: {input: {text: $item}, returns: {text: {type: string, minLength: 1}}, compensate: "release:` + middle + `"}, edges: {ok: first}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	root := l.mixedStart(l.mixedRelease(src), obj{"items": []any{"one", "two"}})
	due := l.batchDue(root.ID)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestContinuity040Compensation$")
	cmd.Env = []string{"TESSORA_MIXED_CRASH_NS=" + l.scope.Namespace, "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	var exit *exec.ExitError
	if out, e := cmd.CombinedOutput(); !errors.As(e, &exit) || exit.ExitCode() != 77 {
		t.Fatalf("unexpected crash %v %s", e, out)
	}
	if !due.Equal(l.batchDue(root.ID)) {
		t.Fatal("partial timer transfer")
	}
	l.count("history WHERE ns=$1 AND event_type IN ('COMPENSATION_REGISTERED','COMPENSATION_CARRIED','SEGMENT_CLOSED','SEGMENT_STARTED')", 0)
	l.db.ContinueAfter = 4
	l.db.AutoMixed = true
	l.batchTick()
	next := l.segmentStatus(root.ID)["next"].(string)
	_, e := l.db.Action(ctx, l.scope, rand.Text(), next, "cancel", "stop", 1)
	check(t, e)
	l.batchTick()
	l.applyItem("one", "success")
	l.batchTick()
	l.batchTick()
	for _, kind := range []string{"COMPENSATION_REGISTERED", "COMPENSATION_CARRIED", "COMPENSATION_COMPLETED", "COMPENSATION_FINISHED"} {
		l.count("history WHERE ns=$1 AND event_type='"+kind+"'", 1)
	}
	l.count("runs WHERE ns=$1 AND input->>'text'='two'", 0)
}
