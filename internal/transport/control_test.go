package transport

import (
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"

	"example.com/tessora/internal/store"
)

func (l *lab) startControl() store.Run {
	l.t.Helper()
	raw, err := os.ReadFile("../../examples/control.yaml")
	check(l.t, err)
	rel := l.dataRelease("1.0.0", "control:"+strings.SplitN(string(raw), "\ncontrol:", 2)[1])
	run, err := l.db.Start(l.t.Context(), l.scope, rand.Text(), rel.ID, "control", obj{"items": []any{"one", "skip", "two", "stop", "three"}})
	check(l.t, err)
	return run
}

func (l *lab) checkControl(root string) {
	l.t.Helper()
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'count'='2' AND snapshot->'Summary'->>'last'='two'", 1)
	l.count("history WHERE ns=$1 AND event_type='CONTROL_STEP' AND payload->>'node'='save'", 2)
	var id string
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT snapshot->'Summary'->>'execution' FROM wf.runs WHERE ns=$1 AND state='COMPLETED'", l.scope.Namespace).Scan(&id))
	if id != root {
		l.t.Fatalf("lost execution identity %s", id)
	}
}

func TestControlBroker(t *testing.T) {
	l := operatorLab(t)
	root := l.startControl()
	l.segmentCrash(root.ID, "", "two")
	l.checkControl(root.ID)
}

func TestControlRetry(t *testing.T) {
	for _, mode := range []string{"failure", "unknown", "tamper"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			root := l.startControl()
			ctx := t.Context()
			p, f := l.claimEcho("")
			f.Payload = obj{"text": "one"}
			check(t, l.db.Apply(ctx, p, rand.Text(), f))
			p, f = l.claimEcho("")
			if mode == "tamper" {
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Control,Frames,:,Vars,count}','99') WHERE ns=$1")
				f.Payload = obj{"text": "two"}
				if e := l.db.Apply(ctx, p, rand.Text(), f); !errors.Is(e, store.ErrEvidence) {
					t.Fatal(e)
				}
				return
			}
			f.Status = mode
			f.Payload = obj{}
			check(t, l.db.Apply(ctx, p, rand.Text(), f))
			info := l.segmentStatus(root.ID)
			body := obj{"action": "retry", "target": f.Task, "revision": info["revision"], "reason": "transient_failure", "reference": "OPS-25"}
			path := "registry/runs/" + root.ID + "/recovery"
			if mode == "unknown" {
				l.call("ops", path, body, 409)
				l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
				l.count("outbox WHERE ns=$1", 2)
				return
			}
			next := l.call("ops", path, body, 200)["next"]
			if e := l.db.Apply(ctx, p, rand.Text(), f); !errors.Is(e, store.ErrStale) {
				t.Fatal(e)
			}
			p, f = l.claimEcho("")
			if f.Run != next {
				t.Fatal("wrong retry")
			}
			l.count("outbox WHERE ns=$1 AND envelope->'input'->>'text'='two'", 2)
			f.Payload = obj{"text": "two"}
			check(t, l.db.Apply(ctx, p, rand.Text(), f))
			l.checkControl(root.ID)
		})
	}
}

func TestControlWait(t *testing.T) {
	l := cutLab(t)
	in := l.caseInput()
	delete(in, "amount")
	delete(in, "currency")
	owner := l.scope
	owner.Actor = "bob"
	flow := `control: {version: 1, vars: {count: 0}}
data:
  caseId: {type: string, minLength: 1}
  revision: {type: integer}
  poId: {type: string, minLength: 1}
nodes:
- {id: first, kind: doWhile, bind: {when: {lt: [$vars.count, 2]}, limit: 2}, edges: {body: proof, done: finish}}
- {id: proof, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: inc, timeout: stop}}
- {id: inc, kind: set, bind: {count: {add: [$vars.count, 1]}}, edges: {ok: skip}}
- {id: skip, kind: continue, edges: {ok: first}}
- {id: stop, kind: break, edges: {ok: finish}}
- {id: finish, kind: end, outcome: COMPLETED, bind: {count: $vars.count}, edges: {}}
`
	rel := l.dataRelease("1.0.0", flow)
	root, err := l.db.Start(t.Context(), owner, rand.Text(), rel.ID, "control", in)
	check(t, err)
	info := l.segmentStatus(root.ID)
	next := l.dataRelease("1.1.0", flow)
	l.call("ops", "registry/runs/"+root.ID+"/recovery", obj{"action": "migrate", "reason": "version_upgrade", "target": info["pendingVisit"], "revision": info["revision"], "reference": "OPS-25", "release": next.ID}, 409)
	l.db.ContinueAfter = 4
	l.sendReceipt(in)
	l.count("runs WHERE ns=$1 AND state='CONTINUED'", 1)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 1)
	l.sendReceipt(in)
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'count'='2'", 1)
	l.count("signals WHERE ns=$1 AND consumed_by IS NOT NULL", 2)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
}
