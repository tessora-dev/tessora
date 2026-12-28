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

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/blob"
	"example.com/tessora/internal/store"
)

func cutLab(t *testing.T) *lab {
	l := operatorLab(t)
	b, e := blob.Open(t.Context(), os.Getenv("TESSORA_TEST_S3"), "tessora", os.Getenv("TESSORA_TEST_S3_SECRET"), false)
	check(t, e)
	l.db.Objects = b
	l.api = AccessHandler(l.db, l.scope, nil)
	return l
}

const signalCut = `- {id: first, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: done, timeout: late}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
- {id: late, kind: end, outcome: REJECTED, edges: {}}
`

func (l *lab) upgrade(version, nodes string) store.Release {
	l.t.Helper()
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: flow\nversion: " + version + "\nnamespace: '" + l.scope.Namespace + "'\nstart: first\nnodes:\n" + nodes)
	plan, e := l.db.Pack.Compile(src)
	check(l.t, e)
	rel, e := l.db.Publish(l.t.Context(), l.scope, rand.Text(), src, plan.LockDigest())
	check(l.t, e)
	return rel
}

func (l *lab) segmentStatus(id string) obj {
	l.t.Helper()
	return l.call("ops", "registry/runs/"+id+"/recovery", obj{"action": "status"}, 200)
}

func TestSegmentMigration(t *testing.T) {
	l := cutLab(t)
	in := l.caseInput()
	run := l.startFlow(signalCut, in)
	path := "registry/runs/" + run.ID + "/recovery"
	info := l.segmentStatus(run.ID)
	target := l.upgrade("1.1.0", strings.Replace(signalCut, "COMPLETED", "FAILED", 1))
	cmd := obj{"action": "migrate", "reason": "version_upgrade", "target": info["pendingVisit"], "revision": 1, "reference": "OPS-23", "release": target.ID}
	l.call("john", path, cmd, 403)
	for _, other := range []store.Release{l.upgrade("0.9.9", signalCut), l.upgrade("1.2.0", strings.Replace(signalCut, "P45D", "1h", 1))} {
		cmd["release"] = other.ID
		l.call("ops", path, cmd, 409)
	}
	cmd["release"] = target.ID
	cmd["revision"] = 2
	l.call("ops", path, cmd, 409)
	cmd["revision"] = 1
	l.count("runs WHERE ns=$1 AND state='WAITING'", 1)
	// Hold the same advisory lock as Signal. Losing the race must not drop a fact.
	tx, e := l.admin.Begin(t.Context())
	check(t, e)
	defer tx.Rollback(t.Context())
	_, e = tx.Exec(t.Context(), "SELECT pg_advisory_xact_lock(hashtextextended(correlation,0)) FROM wf.timers WHERE ns=$1", l.scope.Namespace)
	check(t, e)
	l.call("ops", path, cmd, 409)
	check(t, tx.Commit(t.Context()))
	l.now = l.now.Add(11 * time.Minute)
	got := l.call("ops", path, cmd, 200)
	id := got["next"].(string)
	if got["status"] != "CONTINUED" || l.segmentStatus(run.ID)["next"] != id || l.segmentStatus(id)["previous"] != run.ID {
		t.Fatal(got)
	}
	l.call("ops", path, cmd, 409)
	l.count("timers t JOIN wf.timers old USING(tenant,ns,correlation) WHERE t.ns=$1 AND old.cancelled AND NOT t.cancelled AND t.due_at=old.due_at", 1)
	l.sendReceipt(in)
	l.count("runs WHERE ns=$1 AND state='FAILED'", 1)
	l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL", 1)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED' AND actor='ops'", 1)
	// The operator who performed the migration can inspect the successor.
	if l.segmentStatus(id)["status"] != "FAILED" {
		t.Fatal(id)
	}
}

func TestSegmentWait(t *testing.T) {
	l := cutLab(t)
	r := l.startFlow(signalCut, l.caseInput())
	path := "registry/runs/" + r.ID + "/recovery"
	cmd := obj{"action": "continue", "reason": "history_limit", "target": l.segmentStatus(r.ID)["pendingVisit"], "revision": 1, "reference": "OPS-24"}
	cmd["release"] = "injected"
	l.call("ops", path, cmd, 422)
	delete(cmd, "release")
	// Abort after closing the predecessor. The original timer and all facts survive.
	// Force a duplicate ID on the successor after acquiring the original lock.
	broken := l.db
	broken.ID = func() string { return r.ID }
	_, err := broken.RecoverWorkflow(t.Context(), l.scope, store.Credentials{Token: l.sessions["ops"].Token}, r.ID, rand.Text(), store.RecoveryCommand{Action: "continue", Reason: "history_limit", Target: cmd["target"].(string), Revision: 1, Reference: "OPS-24"})
	if err == nil {
		t.Fatal("expected rollback")
	}
	l.count("runs WHERE ns=$1 AND state='WAITING' AND revision=1", 1)
	l.count("timers WHERE ns=$1 AND NOT cancelled", 1)
	next := l.call("ops", path, cmd, 200)["next"].(string)
	l.now = l.now.Add(46 * 24 * time.Hour)
	check(t, l.db.Tick(t.Context(), l.scope))
	got, e := l.db.Get(t.Context(), l.scope, next)
	check(t, e)
	if got.Status != "REJECTED" {
		t.Fatal(got)
	}
	l.count("timers WHERE ns=$1 AND fired_at IS NOT NULL", 1)
}

const retryFork = `- {id: first, kind: fork, pair: merge, edges: {a: one, b: two}}
- {id: one, kind: task, uses: text.echo@1.0.0, bind: {text: one}, edges: {ok: merge}}
- {id: two, kind: task, uses: text.echo@1.0.0, bind: {text: two}, edges: {ok: merge}}
- {id: merge, kind: join, pair: first, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {first: $nodes.one.output.text, second: $nodes.two.output.text}}
`

func TestSegmentRetry(t *testing.T) {
	for _, mode := range []string{"parallel", "unfinished", "unknown", "limit", "corrupt", "race"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			ctx := t.Context()
			flow := undoChild
			if mode == "parallel" || mode == "unfinished" {
				flow = retryFork
			}
			root := l.startFlow(flow, obj{"text": "fixture"})
			if mode == "parallel" {
				p, f := l.claimEcho("")
				f.Payload = obj{"text": "kept"}
				check(t, l.db.Apply(ctx, p, rand.Text(), f))
			}
			p, f := l.claimEcho("")
			f.Payload = obj{}
			f.Status = "failure"
			if mode == "unknown" {
				f.Status = "unknown"
			}
			check(t, l.db.Apply(ctx, p, rand.Text(), f))
			path := "registry/runs/" + root.ID + "/recovery"
			info := l.segmentStatus(root.ID)
			body := obj{"action": "retry", "target": f.Task, "revision": info["revision"], "reason": "transient_failure", "reference": "OPS-25"}
			switch mode {
			case "unknown", "unfinished":
				l.call("ops", path, body, 409)
				l.count("runs WHERE ns=$1", 1)
				return
			case "corrupt":
				l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1")
				_, e := l.db.RecoverWorkflow(ctx, l.scope, store.Credentials{Token: l.sessions["ops"].Token}, root.ID, rand.Text(), store.RecoveryCommand{Action: "retry", Target: f.Task, Revision: int(info["revision"].(float64)), Reason: "transient_failure", Reference: "OPS-25"})
				if e != store.ErrEvidence {
					t.Fatal(e)
				}
				l.count("runs WHERE ns=$1", 1)
				return
			case "race":
				creds := store.Credentials{Token: l.sessions["ops"].Token}
				req := store.RecoveryCommand{Action: "retry", Target: f.Task, Revision: int(info["revision"].(float64)), Reason: "transient_failure", Reference: "OPS-25"}
				key := rand.Text()
				errs := make(chan error, 2)
				for range 2 {
					go func() { _, e := l.db.RecoverWorkflow(ctx, l.scope, creds, root.ID, key, req); errs <- e }()
				}
				for range 2 {
					check(t, <-errs)
				}
				req.Reference = "OPS-99"
				if _, e := l.db.RecoverWorkflow(ctx, l.scope, creds, root.ID, key, req); e != store.ErrReused {
					t.Fatal(e)
				}
				l.count("runs WHERE ns=$1", 2)
				l.count("tasks WHERE ns=$1 AND state='QUEUED'", 1)
				return
			}
			if info["failedTask"] != f.Task {
				t.Fatal(info)
			}
			for gen := 1; gen <= 3; gen++ {
				id := l.call("ops", path, body, 200)["next"].(string)
				if e := l.db.Apply(ctx, p, rand.Text(), f); e != store.ErrStale {
					t.Fatal(e)
				}
				p, f = l.claimEcho("fixture")
				if f.Run != id {
					t.Fatal("wrong generation")
				}
				if mode == "limit" {
					f.Status = "failure"
					f.Payload = obj{}
				}
				check(t, l.db.Apply(ctx, p, rand.Text(), f))
				path = "registry/runs/" + id + "/recovery"
				info = l.segmentStatus(id)
				if mode == "parallel" {
					if info["status"] != "COMPLETED" {
						t.Fatal(info)
					}
					l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
					l.count("tasks WHERE ns=$1", 3)
					l.count("runs WHERE ns=$1 AND (snapshot->'Summary'->>'first'='kept' OR snapshot->'Summary'->>'second'='kept')", 1)
					return
				}
				body["target"] = f.Task
				body["revision"] = info["revision"]
			}
			l.call("ops", path, body, 409)
			l.count("runs WHERE ns=$1", 4)
		})
	}
}

func TestSegmentAutomatic(t *testing.T) {
	l := operatorLab(t)
	l.db.ContinueAfter = 4
	var flow strings.Builder
	from := "first"
	for i := 0; i < 12; i++ {
		to := fmt.Sprintf("s%d", i)
		if i == 11 {
			to = "done"
		}
		fmt.Fprintf(&flow, "- {id: %s, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: %s}}\n", from, to)
		from = to
	}
	flow.WriteString("- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {saved: $nodes.first.output.text}}\n")
	root := l.startFlow(flow.String(), obj{"text": "fixture"})
	id := root.ID
	for i := 0; i < 12; i++ {
		p, f := l.claimEcho("fixture")
		if f.Run != id {
			t.Fatal("lost link", i)
		}
		f.Payload = obj{"text": fmt.Sprintf("value%d", i)}
		check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
		view := l.segmentStatus(id)
		if i < 11 {
			id = view["next"].(string)
			if err := l.db.Apply(t.Context(), p, rand.Text(), f); err != store.ErrStale {
				t.Fatalf("late result: %v", err)
			}
		} else if view["status"] != "COMPLETED" || view["generation"] != float64(11) {
			t.Fatal(view)
		}
	}
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 11)
	l.count("runs WHERE ns=$1 AND jsonb_array_length(snapshot->'Events')>6", 0)
	l.count("runs WHERE ns=$1 AND snapshot->'Summary'->>'saved'='value0'", 1)
	l.count("outputs WHERE ns=$1", 12)
	l.count("outbox WHERE ns=$1 AND envelope->>'kind'='dispatch'", 12)
}

func TestSegmentLoop(t *testing.T) {
	l := cutLab(t)
	l.db.ContinueAfter = 4
	flow := `- {id: first, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: first, timeout: late}, maxVisits: 3}
- {id: late, kind: end, outcome: REJECTED, edges: {}}
`
	in := l.caseInput()
	r := l.startFlow(flow, in)
	for i := 0; i < 3; i++ {
		l.sendReceipt(in)
	}
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 2)
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='LOOP_LIMIT'", 1)
	l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL", 3)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
	if l.segmentStatus(r.ID)["next"] == nil {
		t.Fatal("missing link")
	}
}

func TestSegmentTamper(t *testing.T) {
	l := operatorLab(t)
	r := l.startFlow(retryFork, obj{"text": "fixture"})
	p, a := l.claimEcho("fixture")
	check(t, l.db.Apply(t.Context(), p, rand.Text(), a))
	p, b := l.claimEcho("fixture")
	b.Payload = obj{}
	b.Status = "failure"
	check(t, l.db.Apply(t.Context(), p, rand.Text(), b))
	l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Outputs}','{}') WHERE ns=$1")
	view := l.segmentStatus(r.ID)
	_, e := l.db.RecoverWorkflow(t.Context(), l.scope, store.Credentials{Token: l.sessions["ops"].Token}, r.ID, rand.Text(), store.RecoveryCommand{Action: "retry", Reason: "transient_failure", Target: b.Task, Revision: int(view["revision"].(float64)), Reference: "OPS-35"})
	if e != store.ErrEvidence {
		t.Fatal(e)
	}
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
	l.count("tasks WHERE ns=$1 AND state='QUEUED'", 0)
}

func TestSegmentBroker(t *testing.T) {
	l := operatorLab(t)
	root := l.startFlow(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: second}}
- {id: second, kind: task, uses: text.echo@1.0.0, bind: {text: $nodes.first.output.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`, obj{"text": "start"})
	l.segmentCrash(root.ID, "start", "carried")
}

func (l *lab) segmentCrash(rootID, text, expected string) {
	t := l.t
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	url := localNATS(t)
	b := testBroker(t, "acme", url)
	b.Service = l.scope
	b.DB.Pack = l.db.Pack
	b.DB.WorkflowRecovery = true
	b.DB.ContinueAfter = 4
	c, e := b.Setup(ctx)
	check(t, e)
	info, e := c.Info(ctx)
	check(t, e)
	cfg := info.Config
	cfg.AckWait = time.Second
	c, e = b.JS.UpdateConsumer(ctx, "RESULTS", cfg)
	check(t, e)
	p, f := l.claimEcho(text)
	b.Workers["echo"] = p
	id := rand.Text()
	raw, e := json.Marshal(obj{"id": id, "kind": "result", "version": 1, "tenant": p.Tenant, "namespace": p.Namespace, "pool": p.Pool, "executionId": f.Run, "taskId": f.Task, "dispatchId": f.Dispatch, "attemptId": f.Attempt, "epoch": f.Epoch, "status": "success", "payload": obj{"text": "carried"}})
	check(t, e)
	ack, e := b.JS.Publish(ctx, "evt.v1.acme.echo.result", raw, jetstream.WithMsgID(id))
	check(t, e)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReliabilityCrashConsumer$")
	cmd.Env = []string{"TEST_RESTART_NS=" + p.Namespace, "TEST_REPLAY_BROKER=" + url, "TEST_SEGMENT_RESULT=1", "TESSORA_TEST_DATABASE=" + os.Getenv("TESSORA_TEST_DATABASE")}
	e = cmd.Run()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 76 {
		t.Fatal("missing post-commit crash", e)
	}
	successor := l.segmentStatus(rootID)["next"]
	if successor == nil {
		t.Fatal("crash preceded successor")
	}
	check(t, b.DB.Rebuild(ctx, l.scope))
	msg, e := c.Next(jetstream.FetchMaxWait(6 * time.Second))
	check(t, e)
	meta, e := msg.Metadata()
	check(t, e)
	if meta.NumDelivered != 2 || meta.Sequence.Stream != ack.Sequence {
		t.Fatal("not redelivery")
	}
	check(t, b.Receive(ctx, msg))
	info, e = c.Info(ctx)
	check(t, e)
	if info.AckFloor.Stream != ack.Sequence {
		t.Fatal("acknowledgment missing")
	}
	l.count("runs WHERE ns=$1", 2)
	l.count("history WHERE ns=$1 AND event_type='SEGMENT_STARTED'", 1)
	l.count("tasks WHERE ns=$1 AND state='QUEUED'", 1)
	var matches int
	check(t, l.admin.QueryRow(ctx, "SELECT count(*) FROM wf.outbox WHERE ns=$1 AND envelope->'input'->>'text'=$2", l.scope.Namespace, expected).Scan(&matches))
	if matches != 1 {
		t.Fatal("unexpected dispatch count", matches)
	}
	l.count("outbox WHERE ns=$1", 2)
	p, f = l.claimEcho(text)
	if f.Run != successor {
		t.Fatal("orphan task")
	}
	if text == "" {
		f.Payload = obj{"text": expected}
	}
	check(t, b.DB.Apply(ctx, p, rand.Text(), f))
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 1)
}

func TestSegmentPrefix(t *testing.T) {
	l := cutLab(t)
	in := l.caseInput()
	flow := `- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: prefix}, edges: {ok: proof}}
- {id: proof, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: done, timeout: late}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {saved: $nodes.first.output.text}}
- {id: late, kind: end, outcome: REJECTED, edges: {}}
`
	r := l.startFlow(flow, in)
	p, f := l.claimEcho("")
	f.Payload = obj{"text": "kept"}
	check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	view := l.segmentStatus(r.ID)
	path := "registry/runs/" + r.ID + "/recovery"
	bad := l.upgrade("1.1.0", strings.Replace(flow, "text: prefix", "text: changed", 1))
	cmd := obj{"action": "migrate", "reason": "version_upgrade", "target": view["pendingVisit"], "revision": view["revision"], "reference": "OPS-51", "release": bad.ID}
	l.call("ops", path, cmd, 409)
	other := operatorLab(t)
	other.call("ops", path, cmd, 404)
	retired := l.upgrade("1.2.0", flow)
	admin := l.scope
	admin.Role = "release-admin"
	check(t, l.db.Retire(t.Context(), admin, retired.ID, rand.Text()))
	cmd["release"] = retired.ID
	l.call("ops", path, cmd, 409)
	cmd["release"] = l.upgrade("1.3.0", strings.Replace(flow, "saved:", "carried:", 1)).ID
	next := l.call("ops", path, cmd, 200)["next"].(string)
	l.sendReceipt(in)
	if l.segmentStatus(next)["status"] != "COMPLETED" {
		t.Fatal("missing completion")
	}
	l.count("runs WHERE ns=$1 AND snapshot->'Summary'->>'carried'='kept'", 1)
	l.count("tasks WHERE ns=$1", 1)
}

func TestSegmentTimeoutBoundary(t *testing.T) {
	l := cutLab(t)
	l.db.ContinueAfter = 4
	r := l.startFlow(`- {id: first, kind: wait, correlate: poId, deadline: 1h, bind: {poId: $input.poId}, edges: {received: stop, timeout: work}}
- {id: work, kind: task, uses: text.echo@1.0.0, bind: {text: resumed}, edges: {ok: done}}
- {id: stop, kind: end, outcome: REJECTED, edges: {}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`, l.caseInput())
	l.now = l.now.Add(2 * time.Hour)
	check(t, l.db.Tick(t.Context(), l.scope))
	p, f := l.claimEcho("")
	if f.Run == r.ID {
		t.Fatal("expected automatic boundary")
	}
	f.Payload = obj{"text": "resumed"}
	check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Outputs'->'first'='{}'::jsonb", 1)
	l.count("timers WHERE ns=$1 AND fired_at IS NOT NULL", 1)
}

func TestSegmentMissingCorrelation(t *testing.T) {
	l := cutLab(t)
	r := l.startFlow(signalCut, l.caseInput())
	for _, correlation := range []any{nil, strings.Repeat("a", 64)} {
		l.exec("UPDATE wf.timers SET correlation=$2 WHERE ns=$1", correlation)
		view := l.segmentStatus(r.ID)
		_, e := l.db.RecoverWorkflow(t.Context(), l.scope, store.Credentials{Token: l.sessions["ops"].Token}, r.ID, rand.Text(), store.RecoveryCommand{Action: "continue", Reason: "history_limit", Target: view["pendingVisit"].(string), Revision: 1, Reference: "OPS-40"})
		if e != store.ErrEvidence {
			t.Fatal(e)
		}
		l.count("runs WHERE ns=$1 AND state='WAITING'", 1)
	}
}

func TestSegmentCorruptCarry(t *testing.T) {
	for _, mode := range []string{"digest", "shape", "initiator", "absent"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			l.db.ContinueAfter = 4
			l.startFlow(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: second}}
- {id: second, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: third}}
- {id: third, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`, obj{"text": "fixture"})
			p, f := l.claimEcho("fixture")
			check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
			p, f = l.claimEcho("fixture")
			switch mode {
			case "digest":
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Outputs}','{}') WHERE ns=$1 AND state='CONTINUED'")
			case "shape":
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Outputs}','42') WHERE ns=$1 AND state='CONTINUED'")
			case "initiator":
				l.exec("UPDATE wf.history SET payload=payload-'initiator' WHERE ns=$1 AND event_type='SEGMENT_STARTED'")
			case "absent":
				l.exec("DELETE FROM wf.history WHERE ns=$1 AND event_type='SEGMENT_STARTED'")
			}
			key := rand.Text()
			check(t, l.db.Apply(t.Context(), p, key, f))
			check(t, l.db.Apply(t.Context(), p, key, f))
			l.count("runs WHERE ns=$1", 2)
			l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
			l.count("outputs WHERE ns=$1", 2)
			l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='MISSING_EVIDENCE'", 1)
			l.count("outbox WHERE ns=$1 AND envelope->>'kind'='dispatch'", 2)
		})
	}
}
