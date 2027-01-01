package transport

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

func (l *lab) tree039(id string) obj {
	l.t.Helper()
	return l.call("ops", "registry/runs/"+id+"/recovery", obj{"action": "tree"}, 200)
}

func (l *lab) retry039(id string, tree obj, want int) obj {
	l.t.Helper()
	ids := tree["restartTargets"].([]any)
	if len(ids) != 1 {
		l.t.Fatal(tree)
	}
	return l.call("ops", "registry/runs/"+id+"/recovery", obj{"action": "restart", "target": ids[0], "revision": tree["revision"], "reason": "transient_failure", "reference": "OPS-39"}, want)
}

func (l *lab) nested039() (string, string) {
	l.t.Helper()
	leaf := l.mixedRelease(strings.Replace(strings.Replace(mixedForward, "name: forward", "name: pure_leaf", 1), "nodes:\n- {id: first, kind: end", `nodes:
- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end`, 1))
	middle := l.mixedRelease(`apiVersion: wf/v1
kind: Workflow
namespace: lab
name: middle
version: 1.0.0
start: first
control: {version: 1, vars: {}}
data:
  text: {type: string, minLength: 1}
nodes:
- {id: first, kind: call, deadline: 15m, uses: "release:` + leaf.Digest + `", bind: {restarts: 1, input: {text: $input.text}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, bind: {text: $nodes.first.output.result.text}, edges: {}}
`)
	return middle.Digest, leaf.Digest
}

const lifecycle039 = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: recovery
version: 1.0.0
start: first
control: {version: 1, vars: {}}
data:
  items: {type: array, maxItems: 4, items: {type: string, minLength: 1}}
nodes:
`

func TestLifecycleNested(t *testing.T) {
	for _, mode := range []string{"retry", "unknown", "expired", "cancel", "tamper", "race", "competing"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			middle, _ := l.nested039()
			r := l.mixedRelease(lifecycle039 + `- {id: first, kind: map, deadline: 5m, uses: "release:` + middle + `", bind: {limit: 4, window: 2, items: $input.items, project: {text: $item}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {rows: $nodes.first.output.results}}
`)
			root := l.mixedStart(r, obj{"items": []any{"private-one", "private-two", "private-three"}})
			due := l.batchDue(root.ID)
			path := "registry/runs/" + root.ID + "/recovery"
			l.call("john", path, obj{"action": "tree"}, 403)
			l.call("ops", path, obj{"action": "tree", "target": "bogus"}, 422)
			if mode == "cancel" {
				p, f := l.claimEcho("private-two")
				tree := l.tree039(root.ID)
				if len(tree["nodes"].([]any)) != 5 {
					t.Fatal(tree)
				}
				_, e := l.db.Action(t.Context(), l.scope, rand.Text(), root.ID, "cancel", "stop", root.Revision)
				check(t, e)
				if err := l.db.Apply(t.Context(), p, rand.Text(), f); !errors.Is(err, store.ErrStale) {
					t.Fatal(err)
				}
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 5)
				l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
				return
			}
			l.applyItem("private-one", "success")
			status := "failure"
			if mode == "unknown" {
				status = "unknown"
			}
			l.applyItem("private-two", status)
			l.batchTick()
			l.batchTick()
			tree := l.tree039(root.ID)
			raw, _ := json.Marshal(tree)
			if strings.Contains(string(raw), "private-") || len(tree["nodes"].([]any)) != 5 {
				t.Fatal(tree)
			}
			ids := tree["restartTargets"].([]any)
			if mode == "unknown" {
				if len(ids) != 0 {
					t.Fatal(tree)
				}
				l.batchTick()
				l.count("children WHERE ns=$1 AND generation>0", 0)
				return
			}
			if len(ids) != 1 {
				t.Fatal(tree)
			}
			l.call("ops", "registry/runs/"+ids[0].(string)+"/recovery", obj{"action": "tree"}, 403)
			if mode == "expired" {
				l.now = l.now.Add(6 * time.Minute)
				l.fresh("ops")
				l.retry039(root.ID, tree, 409)
				l.count("children WHERE ns=$1 AND generation>0", 0)
				return
			}
			if mode == "tamper" {
				l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1 AND disposition='failure'")
				l.retry039(root.ID, tree, 409)
				l.count("children WHERE ns=$1 AND generation>0", 0)
				return
			}
			if mode == "race" || mode == "competing" {
				key := rand.Text()
				req := store.RecoveryCommand{Action: "restart", Target: ids[0].(string), Revision: int(tree["revision"].(float64)), Reason: "transient_failure", Reference: "OPS-39"}
				credentials := store.Credentials{Token: l.sessions["ops"].Token}
				results := make(chan error, 2)
				ready := make(chan struct{})
				for range 2 {
					go func() {
						key := key
						if mode == "competing" {
							key = rand.Text()
						}
						<-ready
						_, err := l.db.RecoverWorkflow(t.Context(), l.scope, credentials, root.ID, key, req)
						results <- err
					}()
				}
				close(ready)
				conflicts := 0
				for range 2 {
					e := <-results
					if errors.Is(e, kernel.ErrConflict) {
						conflicts++
					} else {
						check(t, e)
					}
				}
				if mode == "race" && conflicts != 0 || mode == "competing" && conflicts != 1 {
					t.Fatalf("unexpected conflicts %d", conflicts)
				}
			} else {
				other := operatorLab(t)
				other.call("ops", path, obj{"action": "tree"}, 404)
				l.retry039(root.ID, tree, 200)
			}
			l.retry039(root.ID, tree, 409)
			if !due.Equal(l.batchDue(root.ID)) {
				t.Fatal("deadline changed")
			}
			view := l.tree039(root.ID)
			if len(view["nodes"].([]any)) != 6 || len(view["restartTargets"].([]any)) != 0 {
				t.Fatal(view)
			}
			l.applyItem("private-two", "success")
			l.batchTick()
			l.batchTick()
			l.applyItem("private-three", "success")
			l.batchTick()
			l.batchTick()
			l.count("history WHERE ns=$1 AND event_type='DESCENDANT_RESTARTED'", 1)
			l.count("children WHERE ns=$1 AND generation=1", 1)
			l.count("tasks WHERE ns=$1", 4)
			l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->'rows'->0->>'text'='private-one' AND snapshot->'Summary'->'rows'->1->>'text'='private-two' AND snapshot->'Summary'->'rows'->2->>'text'='private-three'", 1)
		})
	}
}

func TestLifecycleHuman(t *testing.T) {
	l := cutLab(t)
	in := l.caseInput()
	leaf := l.mixedRelease(mixedChild)
	root := l.mixedStart(l.mixedRelease(mixedParent(leaf.Digest)), in)
	due := l.batchDue(root.ID)
	view := l.tree039(root.ID)
	child := view["nodes"].([]any)[1].(map[string]any)
	if len(child["humanTasks"].([]any)) != 1 || len(child["work"].([]any)) != 1 || len(child["timers"].([]any)) < 2 {
		t.Fatal(view)
	}
	foundSignal := false
	for _, raw := range child["timers"].([]any) {
		if raw.(obj)["awaitsSignal"] == true {
			foundSignal = true
		}
	}
	if !foundSignal {
		t.Fatal("missing signal wait")
	}
	l.cutBatch(root.ID, 409)
	path := l.path(child["id"].(string))
	body := decision(l.call("john", path, nil, 200))
	_, e := bpm.Human(t.Context(), l.db, l.scope, store.Credentials{Token: l.sessions["john"].Token}, "decide", strings.TrimPrefix(path, "human-tasks/"), rand.Text(), "", bpm.HumanCommand{Revision: 1, Action: "approve", EvidenceDigest: body["evidenceDigest"].(string)})
	check(t, e)
	l.sendReceipt(in)
	next := l.cutBatch(root.ID, 200)["next"].(string)
	if !due.Equal(l.batchDue(next)) {
		t.Fatal("deadline changed")
	}
	l.restartScheduler()
	l.count("decision WHERE ns=$1", 1)
	l.count("children WHERE ns=$1", 1)
	l.count("runs WHERE ns=$1 AND snapshot->'Summary'->>'answer'='order'", 1)
}
func TestLifecycleStack(t *testing.T) {
	for _, mode := range []string{"nested", "cancel", "tamper", "unknown", "call", "cutCancel", "cutTamper", "cutDeadline", "cutVisit"} {
		t.Run(mode, func(t *testing.T) {
			l, key := incidentLab(t)
			forward := l.mixedRelease(mixedForward)
			middle, _ := l.nested039()
			src := lifecycle039 + `- {id: first, kind: forEach, bind: {items: $input.items, limit: 4}, edges: {body: send, done: waitall}}
- {id: send, kind: call, deadline: 5m, uses: "release:` + forward.Digest + `", bind: {input: {text: $item}, returns: {text: {type: string, minLength: 1}}, compensate: "release:` + middle + `"}, edges: {ok: first}}
- {id: waitall, kind: map, deadline: 5m, uses: "release:` + forward.Digest + `", bind: {limit: 4, window: 1, items: $input.items, project: {text: $item}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`
			root := l.mixedStart(l.mixedRelease(src), obj{"items": []any{"one", "two"}})
			if strings.HasPrefix(mode, "cut") {
				next := l.cutBatch(root.ID, 200)["next"].(string)
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_REGISTERED'", 1)
				if mode != "cutCancel" {
					switch mode {
					case "cutTamper":
						l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Segment,Barrier,Results,0,text}','"forged"') WHERE ns=$1 AND id=$2`, next)
					case "cutDeadline":
						l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Segment,Barrier,DueMicros}','1') WHERE ns=$1 AND id=$2`, next)
					case "cutVisit":
						l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Segment,Barrier,Visit}','"other"') WHERE ns=$1 AND id=$2`, next)
					}
					l.batchTick()
					l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='MISSING_EVIDENCE'", 1)
					l.count("children WHERE ns=$1", 1)
					return
				}
				_, e := l.db.Action(t.Context(), l.scope, rand.Text(), next, "cancel", "stop", 1)
				check(t, e)
				l.batchTick()
				l.applyItem("one", "success")
				l.batchTick()
				l.batchTick()
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 1)
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_FINISHED' AND payload->>'outcome'='CANCELLED'", 1)
				l.count("runs WHERE ns=$1 AND input->>'text'='two'", 0)
				return
			}
			if mode == "call" {
				first := l.cutBatch(root.ID, 200)["next"].(string)
				l.batchTick()
				root.ID = first
			} else {
				l.batchTick()
			}
			l.batchTick()
			due := l.batchDue(root.ID)
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_REGISTERED'", 2)
			next := l.cutBatch(root.ID, 200)["next"].(string)
			l.batchTick()
			next = l.cutBatch(next, 200)["next"].(string)
			if !due.Equal(l.batchDue(next)) {
				t.Fatal("lost deadline")
			}
			carried := 4
			if mode == "call" {
				carried++
			}
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_CARRIED'", carried)
			l.count("children WHERE ns=$1", 4)
			outcome := "REJECTED"
			if mode == "cancel" {
				_, err := l.db.Action(t.Context(), l.scope, rand.Text(), next, "cancel", "stop", 1)
				check(t, err)
				outcome = "CANCELLED"
			} else {
				l.batchTick()
			}
			if mode == "tamper" {
				l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Undo,1,Origin}','"foreign"') WHERE ns=$1 AND state='COMPENSATING'`)
				l.batchTick()
				l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='COMPENSATION_INVALID'", 1)
				l.count("children WHERE ns=$1", 4)
				return
			}
			l.batchTick()
			switch mode {
			case "nested":
				l.applyItem("two", "failure")
				l.batchTick()
				l.retry039(next, l.tree039(next), 200)
			case "unknown":
				l.applyItem("two", "unknown")
				l.batchTick()
				l.batchTick()
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 0)
				l.count("tasks WHERE ns=$1", 1)
				l.call("bob", "registry/runs/"+next+"/recovery", obj{"action": "tree"}, 403)
				cmd := l.propose(key, next)
				l.call("ops", reviews, cmd, 403)
				l.exec("UPDATE wf.history SET event_type='BROKEN' WHERE ns=$1 AND event_type='COMPENSATION_REGISTERED'")
				l.call("john", reviews, cmd, 409)
				l.exec("UPDATE wf.history SET event_type='COMPENSATION_REGISTERED' WHERE ns=$1 AND event_type='BROKEN'")
				l.call("john", reviews, cmd, 200)
				cmd, digest := l.proofWithReference(key, next, "OPS-390")
				proposal := l.call("ops", reviews, cmd, 200)
				l.call("john", reviews, obj{"action": "approve", "run": next, "proposal": digest, "revision": proposal["revision"]}, 200)
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_WAIVED'", 2)
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 0)
				l.count("tasks WHERE ns=$1", 1)
				l.count("runs WHERE ns=$1 AND state='INCIDENT' AND NOT snapshot ? 'Undo' AND snapshot->>'AfterUndo'='REJECTED'", 1)
				return
			}
			l.applyItem("two", "success")
			l.batchTick()
			l.batchTick()
			l.batchTick()
			l.applyItem("one", "success")
			l.batchTick()
			l.batchTick()
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 2)
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_FINISHED' AND payload->>'outcome'='"+outcome+"'", 1)
		})
	}
}

func TestLifecycleFork(t *testing.T) {
	l := operatorLab(t)
	_, leaf := l.nested039()
	src := lifecycle039 + `- {id: first, kind: fork, pair: collect, edges: {a: left, b: right}}
- {id: left, kind: call, uses: "release:` + leaf + `", bind: {restarts: 1, input: {text: one}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: collect}}
- {id: right, kind: call, uses: "release:` + leaf + `", bind: {restarts: 1, input: {text: two}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: collect}}
- {id: collect, kind: join, pair: first, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	if _, e := l.db.Pack.Compile([]byte(strings.Replace(src, "kind: join", "kind: join, uses: any", 1))); e == nil {
		t.Fatal("early release allowed")
	}
	root := l.mixedStart(l.mixedRelease(src), obj{"items": []any{"one", "two"}})
	l.applyItem("one", "success")
	l.applyItem("two", "failure")
	l.batchTick()
	l.batchTick()
	l.retry039(root.ID, l.tree039(root.ID), 200)
	l.applyItem("two", "success")
	l.batchTick()
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
	l.count("runs WHERE ns=$1 AND input->>'text'='one'", 1)
	l.count("children WHERE ns=$1", 3)
}
