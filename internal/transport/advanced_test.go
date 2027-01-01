package transport

import (
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/compiler"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

// Assignment names, terms and correlation fields belong to this fixture Pack.
const mixedCase = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: review_child
version: 1.0.0
start: first
control: {version: 1, vars: {}}
data:
  caseId: {type: string, minLength: 1}
  revision: {type: integer}
  poId: {type: string, minLength: 1}
  amount: {type: string, minLength: 1}
  currency: {type: string, minLength: 1}
`

const mixedChild = mixedCase + `nodes:
- {id: first, kind: fork, pair: collect, edges: {a: review, b: evidence, c: echo}}
- {id: review, kind: human, assign: managerOfRequester, bind: {amount: $input.amount, currency: $input.currency}, edges: {approve: collect, return: collect}}
- {id: evidence, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: collect, timeout: collect}}
- {id: echo, kind: task, uses: text.echo@1.0.0, bind: {text: hello}, edges: {ok: collect}}
- {id: collect, kind: join, pair: first, uses: "quorum:2", edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $input.poId}}
`

func (l *lab) mixedRelease(src string) store.Release {
	l.t.Helper()
	r, e := l.publishComposition(strings.Replace(src, "namespace: lab", "namespace: '"+l.scope.Namespace+"'", 1))
	check(l.t, e)
	return r
}

func (l *lab) mixedStart(r store.Release, in obj) store.Run {
	l.t.Helper()
	owner := l.scope
	owner.Actor = "bob"
	root, e := l.db.Start(l.t.Context(), owner, rand.Text(), r.ID, rand.Text(), in)
	check(l.t, e)
	return root
}

func mixedParent(d string) string {
	return strings.Replace(mixedCase, "review_child", "review_parent", 1) + `nodes:
- {id: first, kind: call, deadline: 5m, uses: "release:` + d + `", bind: {inheritCase: true, input: {poId: $input.poId, amount: $input.amount, currency: $input.currency}, returns: {text: {type: string, minLength: 1}}}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {answer: $nodes.first.output.result.text}}
`
}

func TestAdvancedParallel(t *testing.T) {
	for _, mode := range []string{"approve", "signal", "cancel", "expire", "revised", "race"} {
		t.Run(mode, func(t *testing.T) {
			l := cutLab(t)
			ctx := t.Context()
			in := l.caseInput()
			leaf := l.mixedRelease(mixedChild)
			parent := l.mixedRelease(mixedParent(leaf.Digest))
			l.db.ContinueAfter = 4
			root := l.mixedStart(parent, in)
			l.count("runs WHERE ns=$1 AND input->>'caseId' IS NOT NULL AND input->>'revision'='1'", 2)
			var child string
			check(t, l.admin.QueryRow(ctx, "SELECT run_id FROM wf.human_task WHERE ns=$1", l.scope.Namespace).Scan(&child))
			path := l.path(child)
			body := decision(l.call("john", path, nil, 200))
			decide := func() error {
				_, e := bpm.Human(ctx, l.db, l.scope, store.Credentials{Token: l.sessions["john"].Token}, "decide", strings.TrimPrefix(path, "human-tasks/"), rand.Text(), "", bpm.HumanCommand{Revision: 1, Action: "approve", EvidenceDigest: body["evidenceDigest"].(string)})
				return e
			}
			l.restartScheduler()
			p, f := l.claimEcho("")
			f.Payload = obj{"text": "hello"}
			switch mode {
			case "cancel", "expire":
				if mode == "cancel" {
					_, e := l.db.Action(ctx, l.scope, rand.Text(), root.ID, "cancel", "stop", root.Revision)
					check(t, e)
				} else {
					l.now = l.now.Add(6 * time.Minute)
					l.fresh("john")
					if e := decide(); !errors.Is(e, store.ErrStale) {
						t.Fatal(e)
					}
					l.batchTick()
					l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
				}
				if e := l.db.Apply(ctx, p, rand.Text(), f); !errors.Is(e, store.ErrStale) {
					t.Fatal(e)
				}
				l.sendReceipt(in)
				l.count("human_task WHERE ns=$1 AND status='CANCELLED'", 1)
				l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 0)
			case "revised":
				l.exec("UPDATE wf.case_record SET revision=revision+1 WHERE ns=$1")
				if e := decide(); !errors.Is(e, store.ErrEvidence) {
					t.Fatalf("stale human review %v", e)
				}
				l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 0)
				return
			default:
				check(t, l.db.Apply(ctx, p, rand.Text(), f))
				l.restartScheduler()
				switch mode {
				case "approve":
					check(t, decide())
					l.sendReceipt(in)
				case "signal":
					l.sendReceipt(in)
					if e := decide(); !errors.Is(e, store.ErrDenied) {
						t.Fatalf("late approval %v", e)
					}
				case "race":
					start := make(chan struct{})
					done := make(chan error, 1)
					go func() { <-start; done <- decide() }()
					close(start)
					l.sendReceipt(in)
					e := <-done
					if e == nil {
						l.count("decision WHERE ns=$1", 1)
					} else if errors.Is(e, store.ErrDenied) {
						l.count("decision WHERE ns=$1", 0)
					} else {
						t.Fatal(e)
					}
				}
				l.restartScheduler()
				l.count("runs WHERE ns=$1 AND state='COMPLETED'", 2)
				l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
				l.count("history WHERE ns=$1 AND event_type='CHILDREN_COLLECTED'", 1)
				l.count("runs WHERE ns=$1 AND snapshot->'Summary'->>'answer'='order'", 1)
			}
			l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
		})
	}
}

// A compensation consumes only its own iteration's frozen return value.
const mixedForward = `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: forward
version: 1.0.0
start: first
data:
  text: {type: string, minLength: 1}
nodes:
- {id: first, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $input.text}}
`

func TestAdvancedUndo(t *testing.T) {
	for _, mode := range []string{"reject", "unknown", "cancel", "handlerUnknown", "handlerFailure", "tamper", "missingLayer", "swap", "queued", "inFlight"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			ctx := t.Context()
			forward := l.mixedRelease(mixedForward)
			handler := l.mixedRelease(strings.Replace(strings.Replace(mixedForward, "name: forward", "name: reverse", 1), "nodes:\n- {id: first, kind: end", `nodes:
- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end`, 1))
			src := `apiVersion: wf/v1
kind: Workflow
namespace: lab
name: repeat
version: 1.0.0
start: first
control: {version: 1, vars: {}}
data:
  items: {type: array, maxItems: 4, items: {type: string, minLength: 1}}
nodes:
- {id: first, kind: forEach, bind: {items: $input.items, limit: 4}, edges: {body: send, done: verify}}
- {id: send, kind: call, uses: "release:` + forward.Digest + `", bind: {input: {text: $item}, returns: {text: {type: string, minLength: 1}}, compensate: "release:` + handler.Digest + `"}, edges: {ok: first}}
- {id: verify, kind: task, uses: text.echo@1.0.0, bind: {text: check}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`
			if mode == "inFlight" {
				active := l.mixedRelease(strings.Replace(strings.Replace(mixedForward, "name: forward", "name: active", 1), "nodes:\n- {id: first, kind: end", `nodes:
- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end`, 1))
				src = strings.Replace(src, forward.Digest, active.Digest, 1)
			}
			r := l.mixedRelease(src)
			l.db.ContinueAfter = 4
			root := l.mixedStart(r, obj{"items": []any{"one", "two"}})
			if mode == "inFlight" {
				l.applyItem("one", "success")
				l.batchTick()
				p, f := l.claimEcho("two")
				_, e := l.db.Action(ctx, l.scope, rand.Text(), root.ID, "cancel", "stop", root.Revision+1)
				check(t, e)
				if err := l.db.Apply(ctx, p, rand.Text(), f); !errors.Is(err, store.ErrStale) {
					t.Fatal(err)
				}
				l.restartScheduler()
				l.applyItem("one", "success")
				l.batchTick()
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_REGISTERED'", 1)
				l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 1)
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 2)
				l.count("children WHERE ns=$1", 3)
				return
			}
			l.batchTick()
			l.batchTick()
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_REGISTERED'", 2)
			l.count("history WHERE ns=$1 AND event_type='SEGMENT_CLOSED'", 0)
			want := "REJECTED"
			if mode == "cancel" {
				_, e := l.db.Action(ctx, l.scope, rand.Text(), root.ID, "cancel", "stop", root.Revision+2)
				check(t, e)
				want = "CANCELLED"
			} else {
				p, f := l.claimEcho("")
				f.Payload = obj{"text": "check"}
				if mode == "unknown" {
					f.Status = "unknown"
					f.Payload = obj{}
				}
				check(t, l.db.Apply(ctx, p, rand.Text(), f))
				if mode == "unknown" {
					l.batchTick()
					l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
					l.count("timers WHERE ns=$1 AND kind='undo'", 0)
					return
				}
			}
			if mode == "tamper" || mode == "missingLayer" || mode == "swap" || mode == "queued" {
				if mode == "swap" {
					l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Undo}',jsonb_build_array(snapshot#>'{Undo,1}',snapshot#>'{Undo,0}')) WHERE ns=$1 AND state='COMPENSATING'`)
				} else if mode == "queued" {
					l.exec(`UPDATE wf.runs SET snapshot=jsonb_set(snapshot,ARRAY['Visits',snapshot->>'Pending','Input','input','text'],'"changed"') WHERE ns=$1 AND state='COMPENSATING'`)
				} else if mode == "missingLayer" {
					l.exec("UPDATE wf.runs SET snapshot=snapshot #- '{Undo,0}' WHERE ns=$1 AND state='COMPENSATING'")
				} else {
					l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Undo,1,Input,text}','\"changed\"') WHERE ns=$1 AND state='COMPENSATING'")
				}
				l.batchTick()
				l.count("children WHERE ns=$1", 2)
				l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='COMPENSATION_INVALID'", 1)
				l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
				return
			}
			for _, text := range []string{"two", "one"} {
				l.restartScheduler()
				l.count("tasks WHERE ns=$1 AND state='QUEUED'", 1)
				if mode == "handlerUnknown" || mode == "handlerFailure" {
					outcome := "unknown"
					if mode == "handlerFailure" {
						outcome = "failure"
					}
					l.applyItem(text, outcome)
					l.batchTick()
					l.count("runs WHERE ns=$1 AND state='INCIDENT'", 2)
					l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 0)
					l.count("children WHERE ns=$1", 3)
					return
				}
				l.applyItem(text, "success")
				l.batchTick()
			}
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 2)
			l.count("runs WHERE ns=$1 AND state='"+want+"'", 1)
		})
	}
}

func TestAdvancedNestedRetry(t *testing.T) {
	l := operatorLab(t)
	leaf := l.mixedRelease(l.compositionSource("echo-row"))
	parent := l.mixedRelease(strings.ReplaceAll(l.compositionSource("nested-batch"), "3360a7671e93e526ea1c486edee5263f318af61391c6e551d9fc38119676d298", leaf.Digest))
	batch := func(mode string, labels ...any) obj { return obj{"mode": mode, "labels": labels} }
	root := l.mixedStart(parent, obj{"groups": []any{
		obj{"batches": []any{batch("skip", "never"), batch("run", "one", "two", "three"), batch("stop", "never")}},
		obj{"batches": []any{batch("run", "four"), batch("stop", "never"), batch("run", "never")}},
	}})
	l.applyItem("two", "failure")
	l.restartScheduler()
	l.count("history WHERE ns=$1 AND event_type='CHILD_RESTART_REQUIRED'", 0)
	l.applyItem("one", "success")
	l.batchTick()
	check(t, l.db.Rebuild(t.Context(), l.scope))
	path := "registry/runs/" + root.ID + "/recovery"
	st := l.call("ops", path, obj{"action": "status"}, 200)
	ids, ok := st["restartTargets"].([]any)
	if !ok || len(ids) != 1 {
		t.Fatal(st)
	}
	l.call("ops", path, obj{"action": "restart", "target": ids[0], "revision": st["revision"], "reason": "transient_failure", "reference": "OPS-38"}, 200)
	l.count("runs WHERE ns=$1 AND input->>'text'='one'", 1)
	l.applyItem("two", "success")
	l.batchTick()
	l.applyItem("three", "success")
	l.restartScheduler()
	l.applyItem("four", "success")
	l.batchTick()
	l.count("children WHERE ns=$1", 5)
	l.count("children WHERE ns=$1 AND generation=1 AND ordinal=1", 1)
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->>'batches'='2'", 1)
	l.count("runs WHERE ns=$1 AND input->>'text'='never'", 0)
	l.count("history WHERE ns=$1 AND event_type='CHILDREN_COLLECTED'", 2)
}

func TestAdvancedMapCase(t *testing.T) {
	l := cutLab(t)
	ctx := t.Context()
	in := l.caseInput()
	leaf := l.mixedRelease(mixedChild)
	src := strings.Replace(mixedCase, "review_child", "mapped_review", 1) + `  refs: {type: array, maxItems: 2, items: {type: string, minLength: 1}}
nodes:
- id: first
  kind: map
  uses: "release:` + leaf.Digest + `"
  bind:
    inheritCase: true
    items: $input.refs
    project: {poId: $item, amount: $input.amount, currency: $input.currency}
    returns: {text: {type: string, minLength: 1}}
    limit: 2
    window: 2
  edges: {ok: done}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {ordered: $nodes.first.output.results}}
`
	for i, bad := range []string{
		strings.Replace(src, "inheritCase: true", "inheritCase: false", 1),
		strings.Replace(src, "inheritCase: true", "inheritCase: true\n    restarts: 1", 1),
		strings.Replace(src, "inheritCase: true", "", 1),
		strings.Replace(src, "project: {", "project: {caseId: $item, ", 1),
		strings.Replace(src, "project: {", "project: {revision: $index, ", 1),
		strings.Replace(src, "caseId: {type: string, minLength: 1}", "caseId: {type: string}", 1),
	} {
		_, err := l.publishComposition(strings.Replace(bad, "namespace: lab", "namespace: '"+l.scope.Namespace+"'", 1))
		if i == 2 {
			if !errors.Is(err, kernel.ErrInput) {
				t.Fatalf("unbound target: %v", err)
			}
			continue
		}
		path := "/nodes/0/bind/inheritCase"
		if i == 3 || i == 4 {
			path = "/nodes/0/bind"
		}
		var diag *compiler.Diagnostic
		if !errors.As(err, &diag) || diag.Pointer != path {
			t.Fatalf("case %d expected %s, got %v", i, path, err)
		}
	}
	rel := l.mixedRelease(src)
	in["refs"] = []any{"left", "right"}
	if _, e := l.db.Start(ctx, l.scope, rand.Text(), rel.ID, rand.Text(), in); e == nil {
		t.Fatal("non-owner start")
	}
	l.mixedStart(rel, in)
	l.count("human_task WHERE ns=$1 AND status='CLAIMED'", 2)
	l.restartScheduler()
	for _, ref := range []string{"right", "left"} {
		var child string
		check(t, l.admin.QueryRow(ctx, "SELECT id FROM wf.runs WHERE ns=$1 AND input->>'poId'=$2 AND input->>'caseId'=$3 AND input->>'revision'='1'", l.scope.Namespace, ref, in["caseId"]).Scan(&child))
		path := l.path(child)
		body := decision(l.call("john", path, nil, 200))
		l.call("john", path+"/decisions", body, 200)
		p := l.scope
		p.Actor, p.Role = "shipment", "signal"
		fact := store.Signal{CaseID: in["caseId"].(string), EventID: rand.Text(), Revision: 1, Correlation: "poId", Reference: ref}
		fact.Payload.Receipt = "sealed"
		for range 2 {
			_, e := l.db.Signal(ctx, p, fact)
			check(t, e)
		}
		l.batchTick()
	}
	l.count("decision WHERE ns=$1", 2)
	l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->'ordered'='[{\"text\":\"left\"},{\"text\":\"right\"}]'::jsonb", 1)
	l.count("tasks WHERE ns=$1 AND state='CANCELLED'", 2)
}
