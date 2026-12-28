package transport

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func (l *lab) compositionSource(name string) string {
	l.t.Helper()
	raw, e := os.ReadFile("../../examples/" + name + ".yaml")
	check(l.t, e)
	return strings.Replace(string(raw), "namespace: lab", "namespace: '"+l.scope.Namespace+"'", 1)
}
func (l *lab) publishComposition(src string) (store.Release, error) {
	p, e := l.db.Pack.Compile([]byte(src))
	if e != nil {
		return store.Release{}, e
	}
	return l.db.Publish(l.t.Context(), l.scope, rand.Text(), []byte(src), p.LockDigest())
}
func (l *lab) compositionParent() string {
	l.t.Helper()
	leaf, e := l.publishComposition(l.compositionSource("echo-row"))
	check(l.t, e)
	return strings.ReplaceAll(l.compositionSource("ordered-batch"), "3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298", leaf.Digest)
}

func (l *lab) startBatch(labels ...string) store.Run {
	l.t.Helper()
	rel, e := l.publishComposition(l.compositionParent())
	check(l.t, e)
	rows := make([]any, len(labels))
	for i, label := range labels {
		rows[i] = obj{"label": label}
	}
	run, e := l.db.Start(l.t.Context(), l.scope, rand.Text(), rel.ID, "batch", obj{"rows": rows})
	check(l.t, e)
	l.applyItem("begin", "success")
	l.batchTick()
	return run
}
func (l *lab) applyItem(text, status string) store.Result {
	l.t.Helper()
	p, f := l.claimEcho(text)
	f.Status = status
	if status != "success" {
		f.Payload = obj{}
	}
	check(l.t, l.db.Apply(l.t.Context(), p, rand.Text(), f))
	return f
}
func (l *lab) batchTick() { l.t.Helper(); check(l.t, l.db.Tick(l.t.Context(), l.scope)) }
func (l *lab) checkBatch(root string, expected ...string) {
	l.t.Helper()
	var summary struct {
		Header  string
		Ordered []struct {
			Text     string
			Position int
		}
	}
	var raw []byte
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT snapshot->'Summary' FROM wf.runs WHERE ns=$1 AND id=$2 AND state='COMPLETED'", l.scope.Namespace, root).Scan(&raw))
	check(l.t, json.Unmarshal(raw, &summary))
	if summary.Header != "begin" || summary.Ordered == nil || len(summary.Ordered) != len(expected) {
		l.t.Fatal(summary)
	}
	for i, item := range summary.Ordered {
		if item.Text != expected[i] || item.Position != i {
			l.t.Fatal(i, item)
		}
	}
	l.count("history WHERE ns=$1 AND event_type='CHILDREN_COLLECTED'", 2)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
}
func TestCompositionOrder(t *testing.T) {
	for _, mode := range []string{"empty", "reverse", "forward"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			if mode == "empty" {
				root := l.startBatch()
				l.checkBatch(root.ID)
				l.count("children WHERE ns=$1", 1)
				return
			}
			root := l.startBatch("one", "two", "three", "four", "five")
			for _, pair := range [][2]string{{"one", "two"}, {"three", "four"}} {
				if mode == "reverse" {
					pair[0], pair[1] = pair[1], pair[0]
				}
				l.count("tasks WHERE ns=$1 AND state='QUEUED'", 2)
				l.applyItem(pair[0], "success")
				l.batchTick()
				l.count("tasks WHERE ns=$1 AND state='QUEUED'", 1)
				check(t, l.db.Rebuild(t.Context(), l.scope))
				l.applyItem(pair[1], "success")
				l.batchTick()
			}
			l.applyItem("five", "success")
			l.batchTick()
			l.checkBatch(root.ID, "one", "two", "three", "four", "five")
			l.count("children WHERE ns=$1", 6)
		})
	}
}
func TestCompositionRestart(t *testing.T) {
	for _, mode := range []string{"restart", "unknown", "tamper", "summary", "deadline"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			root := l.startBatch("one", "two", "three")
			l.applyItem("one", "success")
			status := "failure"
			if mode == "unknown" {
				status = "unknown"
			}
			bad := l.applyItem("two", status)
			if mode == "summary" {
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Summary,text}','\"forged\"') WHERE ns=$1 AND input->>'text'='one'")
			}
			if mode == "tamper" {
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,ARRAY['Visits',snapshot->>'Pending','Input','items','2','text'],'\"forged\"') WHERE ns=$1 AND state='WAITING'")
			}
			l.batchTick()
			path := "registry/runs/" + root.ID + "/recovery"
			got := l.call("ops", path, obj{"action": "status"}, 200)
			if mode == "unknown" || mode == "tamper" || mode == "summary" {
				if got["status"] != "INCIDENT" || got["restartTargets"] != nil {
					t.Fatal(got)
				}
				l.count("children WHERE ns=$1", 3)
				return
			}
			cmd := obj{"action": "restart", "reason": "transient_failure", "target": bad.Run, "revision": got["revision"], "reference": "OPS-26"}
			l.call("john", path, cmd, 403)
			if mode == "deadline" {
				l.exec("UPDATE wf.timers SET due_at=now()-interval '1 day' WHERE ns=$1 AND restart_pending")
				l.call("ops", path, cmd, 409)
				l.batchTick()
				l.count("children WHERE ns=$1", 3)
				return
			}
			l.call("ops", path, cmd, 200)
			l.call("ops", path, cmd, 409)
			l.count("children WHERE ns=$1 AND generation=1 AND ordinal=1", 1)
			l.count("runs WHERE ns=$1 AND input->>'text'='one'", 1)
			l.count("runs WHERE ns=$1 AND input->>'text'='three'", 0)
			p := l.scope
			p.Actor = "worker"
			p.Pool = "echo"
			if err := l.db.Apply(t.Context(), p, rand.Text(), bad); !errors.Is(err, store.ErrStale) {
				t.Fatal(err)
			}
			l.applyItem("two", "success")
			l.batchTick()
			l.applyItem("three", "success")
			l.batchTick()
			l.checkBatch(root.ID, "one", "two", "three")
		})
	}
}

func TestCompositionAdmission(t *testing.T) {
	l := operatorLab(t)
	src := l.compositionParent()
	for _, bad := range []string{strings.Replace(src, "position: -1", "position: wrong", 1), strings.Replace(src, "position: {type: integer}", "position: {type: string}", 1)} {
		if _, e := l.publishComposition(bad); !errors.Is(e, kernel.ErrInput) {
			t.Fatal(e)
		}
	}
	other := operatorLab(t)
	if _, e := other.publishComposition(strings.Replace(src, l.scope.Namespace, other.scope.Namespace, 1)); !errors.Is(e, store.ErrHidden) {
		t.Fatal(e)
	}
	l.db.WorkflowRecovery = false
	if _, e := l.publishComposition(src); !errors.Is(e, store.ErrDenied) {
		t.Fatal(e)
	}
}

func TestCompositionBroker(t *testing.T) {
	l := operatorLab(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	b := testBroker(t, l.scope.Tenant, localNATS(t))
	b.Service = l.scope
	b.DB.Pack = l.db.Pack
	b.DB.WorkflowRecovery = true
	b.RedeliverEcho = true
	c, e := b.Setup(ctx)
	check(t, e)
	root := l.startBatch("one", "two")
	// Two leases are live before either result is submitted.
	for _, text := range []string{"two", "one"} {
		p, f := l.claimEcho(text)
		b.Workers["echo"] = p
		id := rand.Text()
		raw, e := json.Marshal(obj{"id": id, "kind": "result", "version": 1, "tenant": p.Tenant, "namespace": p.Namespace, "pool": p.Pool, "executionId": f.Run, "taskId": f.Task, "dispatchId": f.Dispatch, "attemptId": f.Attempt, "epoch": f.Epoch, "status": "success", "payload": f.Payload})
		check(t, e)
		_, e = b.JS.Publish(ctx, "evt.v1.acme.echo.result", raw, jetstream.WithMsgID(id))
		check(t, e)
	}
	l.count("tasks WHERE ns=$1 AND state='RUNNING'", 2)
	for delivery := 1; delivery <= 2; delivery++ {
		msgs := make([]jetstream.Msg, 2)
		for i := range msgs {
			msgs[i], e = c.Next(jetstream.FetchMaxWait(5 * time.Second))
			check(t, e)
			meta, e := msgs[i].Metadata()
			check(t, e)
			if meta.NumDelivered != uint64(delivery) {
				t.Fatal(meta.NumDelivered)
			}
		}
		done := make(chan error, 2)
		for _, msg := range msgs {
			go func() { done <- b.Receive(ctx, msg) }()
		}
		for range msgs {
			check(t, <-done)
		}
		if delivery == 1 {
			check(t, l.db.Rebuild(ctx, l.scope))
		}
	}
	info, e := c.Info(ctx)
	check(t, e)
	if info.AckFloor.Stream != 2 || info.NumAckPending != 0 {
		t.Fatal(info.AckFloor)
	}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- l.db.Tick(ctx, l.scope) }()
	}
	for range 2 {
		check(t, <-done)
	}
	l.checkBatch(root.ID, "one", "two")
	l.count("outputs WHERE ns=$1", 3)
}

func TestCompositionReentry(t *testing.T) {
	l := operatorLab(t)
	leaf, e := l.publishComposition(strings.Replace(l.compositionSource("echo-row"), "  position: {type: integer}", "  position: {type: integer, default: 7}", 1))
	check(t, e)
	src := `control: {version: 1, vars: {visits: 0}}
data:
  names: {type: array, maxItems: 3, items: {type: string, minLength: 1}}
nodes:
- {id: first, kind: forEach, bind: {items: $input.names, limit: 3}, edges: {body: fetch, done: finish}}
- {id: fetch, kind: call, uses: "release:` + leaf.Digest + `", bind: {input: {text: $item}, returns: {text: {type: string}, position: {type: integer}}, restarts: 1}, edges: {ok: step}}
- {id: step, kind: set, bind: {visits: {add: [$vars.visits, $nodes.fetch.output.result.position]}}, edges: {ok: first}}
- {id: finish, kind: end, outcome: COMPLETED, bind: {visits: $vars.visits}, edges: {}}
`
	rel := l.dataRelease("1.0.0", src)
	root, e := l.db.Start(t.Context(), l.scope, rand.Text(), rel.ID, "again", obj{"names": []any{"same", "same"}})
	check(t, e)
	l.applyItem("same", "success")
	l.batchTick()
	bad := l.applyItem("same", "failure")
	l.batchTick()
	path := "registry/runs/" + root.ID + "/recovery"
	status := l.call("ops", path, obj{"action": "status"}, 200)
	l.call("ops", path, obj{"action": "restart", "target": bad.Run, "revision": status["revision"], "reason": "transient_failure", "reference": "OPS-26"}, 200)
	l.applyItem("same", "success")
	l.batchTick()
	l.count("history WHERE ns=$1 AND event_type='WAIT_OPENED' AND payload->>'node'='fetch'", 2)
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'visits'='14'", 1)
	l.count("children WHERE ns=$1 AND generation=0", 2)
	l.count("children WHERE ns=$1 AND generation=1", 1)
}

func TestCompositionOverflow(t *testing.T) {
	l := operatorLab(t)
	leaf, e := l.publishComposition(strings.Replace(l.compositionSource("echo-row"), "$nodes.first.output.text", strings.Repeat("z", 33000), 1))
	check(t, e)
	rel := l.dataRelease("1.0.0", `control: {version: 1, vars: {}}
data:
  names: {type: array, maxItems: 2, items: {type: string, minLength: 1}}
nodes:
- id: first
  kind: map
  uses: "release:`+leaf.Digest+`"
  bind:
    items: $input.names
    project: {text: $item, position: $index}
    returns: {text: {type: string}, position: {type: integer}}
  edges: {ok: finish}
- {id: finish, kind: end, outcome: COMPLETED, bind: {rows: $nodes.first.output.results}, edges: {}}
`)
	_, e = l.db.Start(t.Context(), l.scope, rand.Text(), rel.ID, "overflow", obj{"names": []any{"one", "two"}})
	check(t, e)
	l.applyItem("two", "success")
	l.applyItem("one", "success")
	l.batchTick()
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='LIMIT_EXCEEDED'", 1)
	l.count("history WHERE ns=$1 AND event_type='CHILDREN_COLLECTED'", 0)
}

func TestCompositionEvidence(t *testing.T) {
	for _, mode := range []string{"forged_input", "forged_status", "deadline_live_sibling"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			l.startBatch("one", "two", "three")
			l.applyItem("one", "success")
			if mode != "deadline_live_sibling" {
				l.applyItem("two", "success")
			} else {
				l.exec("UPDATE wf.timers SET due_at=now()-interval '1 day' WHERE ns=$1 AND fired_at IS NULL")
			}
			if mode == "forged_status" {
				l.exec(`UPDATE wf.runs SET state='FAILED',snapshot=jsonb_set(snapshot,'{Status}','"FAILED"') WHERE ns=$1 AND input->>'text'='one'`)
			} else {
				l.exec(`UPDATE wf.runs SET input=jsonb_set(input,'{text}','"forged"'), snapshot=jsonb_set(snapshot,'{Input,text}','"forged"') WHERE ns=$1 AND input->>'text'='one'`)
			}
			l.batchTick()
			l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='MISSING_EVIDENCE'", 1)
			l.count("tasks WHERE ns=$1 AND state IN ('RUNNING','QUEUED')", 0)
			l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
			l.count("children WHERE ns=$1", 3)
		})
	}
}

func TestCompositionMultiple(t *testing.T) {
	l := operatorLab(t)
	root := l.startBatch("one", "two", "three")
	a := l.applyItem("one", "failure")
	b := l.applyItem("two", "failure")
	l.batchTick()
	path := "registry/runs/" + root.ID + "/recovery"
	for i, bad := range []store.Result{a, b} {
		status := l.call("ops", path, obj{"action": "status"}, 200)
		l.call("ops", path, obj{"action": "restart", "reason": "transient_failure", "reference": "OPS-26", "target": bad.Run, "revision": status["revision"]}, 200)
		if i == 0 {
			l.applyItem("one", "success")
		} else {
			l.applyItem("two", "failure")
		}
		l.batchTick()
	}
	l.count("children WHERE ns=$1 AND generation=1", 2)
	l.count("runs WHERE ns=$1 AND input->>'text'='three'", 0)
	status := l.call("ops", path, obj{"action": "status"}, 200)
	if status["status"] != "INCIDENT" || status["restartTargets"] != nil {
		t.Fatal(status)
	}
}
