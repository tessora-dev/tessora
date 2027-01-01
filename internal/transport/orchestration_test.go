package transport

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

const parallelReview = `- {id: first, kind: fork, pair: collect, edges: {a: review, b: evidence, c: echo}}
- {id: review, kind: human, assign: managerOfRequester, bind: {amount: $input.amount, currency: $input.currency}, edges: {approve: collect, return: collect}}
- {id: evidence, kind: wait, correlate: poId, deadline: P45D, bind: {poId: $input.poId}, edges: {received: collect, timeout: collect}}
- {id: echo, kind: task, uses: text.echo@1.0.0, bind: {text: hello}, edges: {ok: collect}}
- {id: collect, kind: join, pair: first, uses: "quorum:2", edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {winners: $nodes.collect.output.branches}}
`

func (l *lab) claimEcho(text string) (store.Principal, store.Result) {
	t := l.t
	t.Helper()
	p := l.scope
	p.Actor = "worker"
	p.Pool = "echo"
	var f store.Result
	check(t, l.admin.QueryRow(t.Context(), `SELECT t.run_id,t.id,t.dispatch_id FROM wf.tasks t JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id) WHERE t.ns=$1 AND (r.input->>'text'=$2 OR $2='') AND t.state='QUEUED' AND t.pool='echo'`, p.Namespace, text).Scan(&f.Run, &f.Task, &f.Dispatch))
	lease, err := l.db.Claim(t.Context(), p, rand.Text(), f.Task, f.Dispatch)
	check(t, err)
	f.Epoch = lease.Epoch
	f.Attempt = lease.Attempt
	f.Status = "success"
	f.Payload = obj{"text": text}
	return p, f
}
func (l *lab) sendReceipt(in obj) { check(l.t, l.receipt(in)) }
func (l *lab) receipt(in obj) error {
	p := l.scope
	p.Actor = "shipment"
	p.Role = "signal"
	f := store.Signal{CaseID: in["caseId"].(string), EventID: rand.Text(), Revision: 1, Correlation: "poId", Reference: "order"}
	f.Payload.Receipt = "sealed"
	_, err := l.db.Signal(l.t.Context(), p, f)
	return err
}

func TestOrchestrationJoins(t *testing.T) {
	for _, policy := range []string{"all", "quorum:2", "any"} {
		t.Run(policy, func(t *testing.T) {
			l := evidenceLab(t)
			in := l.caseInput()
			r := l.startFlow(strings.Replace(parallelReview, "quorum:2", policy, 1), in)
			if r.Status != "RUNNING" {
				t.Fatal(r)
			}
			l.count("timers WHERE ns=$1 AND NOT cancelled", 3)
			path := l.path(r.ID)
			body := decision(l.call("john", path, nil, 200))
			p, f := l.claimEcho("")
			f.Payload = obj{"text": "hello"}
			l.sendReceipt(in)
			if policy != "any" {
				l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 0)
				l.call("john", path+"/decisions", body, 200)
			} else {
				l.count("human_task WHERE ns=$1 AND status='CANCELLED'", 1)
			}
			err := l.db.Apply(t.Context(), p, rand.Text(), f)
			if policy == "all" {
				check(t, err)
				l.count("outputs WHERE ns=$1", 1)
			} else {
				if err != store.ErrStale {
					t.Fatalf("late result %v", err)
				}
				l.count("outputs WHERE ns=$1", 0)
				l.count("attempts WHERE ns=$1 AND disposition='CANCELLED'", 1)
			}
			labels := map[string]string{"all": `["a","b","c"]`, "any": `["b"]`, "quorum:2": `["a","b"]`}
			l.count("runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->'winners'='"+labels[policy]+"'::jsonb", 1)
			l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
			l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
		})
	}
}

func (l *lab) publishChild(nodes string) (store.Release, error) {
	src := []byte("apiVersion: wf/v1\nkind: Workflow\nname: child\nversion: 1.0.0\nnamespace: '" + l.scope.Namespace + "'\nstart: first\nnodes:\n" + nodes)
	plan, err := l.db.Pack.Compile(src)
	if err != nil {
		return store.Release{}, err
	}
	return l.db.Publish(l.t.Context(), l.scope, rand.Text(), src, plan.LockDigest())
}
func callRelease(digest string) string {
	return `- {id: first, kind: call, deadline: 1h, uses: "release:` + digest + `", bind: {input: $input}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {child: $nodes.first.output.result}}
`
}
func TestOrchestrationPause(t *testing.T) {
	l := evidenceLab(t)
	in := l.caseInput()
	r := l.startFlow(`- {id: first, kind: fork, pair: collect, edges: {x: echo, y: other}}
- {id: echo, kind: task, uses: text.echo@1.0.0, bind: {text: first}, edges: {ok: evidence}}
- {id: other, kind: task, uses: text.length@1.0.0, bind: {text: second}, edges: {ok: collect}}
- {id: evidence, kind: wait, correlate: poId, deadline: 1h, bind: {poId: $input.poId}, edges: {received: collect, timeout: collect}}
- {id: collect, kind: join, pair: first, uses: any, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`, in)
	p, f := l.claimEcho("")
	action := func(name, status string) {
		snapshot, err := l.db.Get(t.Context(), l.scope, r.ID)
		check(t, err)
		got, err := l.db.Action(t.Context(), l.scope, rand.Text(), r.ID, name, "drain", snapshot.Revision)
		check(t, err)
		if got.Status != status {
			t.Fatal(got)
		}
	}
	action("pause", "PAUSING")
	f.Payload = obj{"text": "first"}
	check(t, l.db.Apply(t.Context(), p, rand.Text(), f))
	l.count("runs WHERE ns=$1 AND state='PAUSED'", 1)
	l.sendReceipt(in)
	l.count("signals WHERE ns=$1 AND consumed_by IS NULL", 1)
	l.now = l.now.Add(2 * time.Hour)
	action("resume", "COMPLETED")
	l.count("outbox WHERE ns=$1 AND subject LIKE 'cmd.v1.%'", 2)
	l.count("history WHERE ns=$1 AND event_type='SIGNAL_CONSUMED'", 1)
	l.count("tasks WHERE ns=$1 AND state='CANCELLED'", 1)
}

func TestOrchestrationApprovalBoundary(t *testing.T) {
	l := accessLab(t)
	nodes := strings.Replace(parallelReview, "managerOfRequester", "procurementGroup", 1)
	if _, err := l.publishChild(strings.Replace(nodes, "quorum:2", "all", 1)); err != nil {
		t.Fatal(err)
	}
	refused := func(nodes string) {
		if _, err := l.publishChild(nodes); err == nil || !strings.Contains(err.Error(), "approval can start") {
			t.Fatalf("unsafe admission: %v", err)
		}
	}
	refused(nodes)
	leaf, err := l.publishChild(strings.ReplaceAll(strings.ReplaceAll(reviewNode, "review", "first"), "managerOfRequester", "procurementGroup"))
	check(t, err)
	lines := strings.Split(parallelReview, "\n")
	lines[1] = `- {id: review, kind: call, uses: "release:` + leaf.Digest + `", bind: {input: $input}, edges: {ok: collect}}`
	refused(strings.Join(lines, "\n"))
	refused(callRelease(leaf.Digest))
}

func TestOrchestrationCancelSubtree(t *testing.T) {
	l := evidenceLab(t)
	leaf, err := l.publishChild(strings.ReplaceAll(reviewNode, "review", "first"))
	check(t, err)
	mid, err := l.publishChild(callRelease(leaf.Digest))
	check(t, err)
	in := l.caseInput()
	src := `- {id: first, kind: fork, pair: merge, edges: {review: sub, signal: proof}}
- {id: sub, kind: call, uses: "release:` + mid.Digest + `", bind: {input: $input}, edges: {ok: merge}}
- {id: proof, kind: wait, correlate: poId, deadline: 1h, bind: {poId: $input.poId}, edges: {received: merge, timeout: merge}}
- {id: merge, kind: join, pair: first, uses: any, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	l.startFlow(src, in)
	l.count("runs WHERE ns=$1 AND state='WAITING'", 3)
	l.sendReceipt(in)
	l.count("runs WHERE ns=$1 AND state='CANCELLED'", 2)
	l.count("human_task WHERE ns=$1 AND status='CANCELLED'", 1)
	l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
	l.now = l.now.Add(72 * time.Hour)
	for range 3 {
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	l.count("history WHERE ns=$1 AND event_type='JOIN_RELEASED'", 1)
	l.count("history WHERE ns=$1 AND event_type='TIMER_FIRED'", 0)
}

func TestOrchestrationTree(t *testing.T) {
	l := accessLab(t)
	leaf, err := l.publishChild(`- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {text: $nodes.first.output.text}}
`)
	check(t, err)
	mid, err := l.publishChild(callRelease(leaf.Digest))
	check(t, err)
	nodes := `- {id: first, kind: map, uses: "release:` + mid.Digest + `", bind: {items: $input.items}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {list: $nodes.first.output.results}}
`
	l.startFlow(nodes, obj{"items": []any{obj{"text": "a"}, obj{"text": "b"}}})
	tick := func() { check(t, l.db.Tick(t.Context(), l.scope)) }
	tick()
	l.count("runs WHERE ns=$1 AND state='WAITING'", 3)
	for _, text := range []string{"b", "a"} {
		p, f := l.claimEcho(text)
		key := rand.Text()
		for range 2 {
			check(t, l.db.Apply(t.Context(), p, key, f))
		}
		tick()
	}
	tick()
	l.count(`runs WHERE ns=$1 AND state='COMPLETED' AND snapshot->'Summary'->'list'='[{"child":{"text":"a"}},{"child":{"text":"b"}}]'::jsonb`, 1)
	l.count("runs WHERE ns=$1 AND state='COMPLETED'", 5)
	if _, err = l.publishChild(callRelease(strings.Repeat("0", 64))); err != store.ErrHidden {
		t.Fatal(err)
	}
	if _, err = l.publishChild(strings.Replace(nodes, mid.Digest, strings.Repeat("1", 64), 1)); err != store.ErrHidden {
		t.Fatal(err)
	}
	bad := l.startFlow(nodes, obj{"items": []any{obj{"text": "c"}, obj{"caseId": "another"}}})
	if bad.Status != "INCIDENT" {
		t.Fatal(bad)
	}
	l.count("children WHERE ns=$1", 4)
	admin := l.scope
	admin.Role = "release-admin"
	check(t, l.db.Retire(t.Context(), admin, leaf.ID, rand.Text()))
	if _, err = l.publishChild(nodes); err != kernel.ErrConflict {
		t.Fatalf("retired leaf %v", err)
	}
}

func TestOrchestrationNestedWait(t *testing.T) {
	for _, mode := range []string{"cancel", "expire", "complete"} {
		t.Run(mode, func(t *testing.T) {
			l := evidenceLab(t)
			leaf, err := l.publishChild(strings.ReplaceAll(reviewNode, "review", "first"))
			check(t, err)
			mid, err := l.publishChild(strings.Replace(callRelease(leaf.Digest), "1h", "3h", 1))
			check(t, err)
			r := l.startFlow(strings.Replace(callRelease(mid.Digest), "1h", "5m", 1), l.caseInput())
			tick := func() { check(t, l.db.Tick(t.Context(), l.scope)) }
			tick()
			l.count("runs WHERE ns=$1 AND state='WAITING'", 3)
			var child string
			check(t, l.admin.QueryRow(t.Context(), "SELECT run_id FROM wf.human_task WHERE ns=$1", l.scope.Namespace).Scan(&child))
			path := l.path(child)
			body := decision(l.call("john", path, nil, 200))
			switch mode {
			case "cancel":
				_, err = l.db.Action(t.Context(), l.scope, rand.Text(), r.ID, "cancel", "stop", r.Revision)
				check(t, err)
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 3)
			case "expire":
				l.now = l.now.Add(6 * time.Minute)
				l.fresh("john")
				_, err = bpm.Human(t.Context(), l.db, l.scope, store.Credentials{Token: l.sessions["john"].Token}, "decide", strings.TrimPrefix(path, "human-tasks/"), rand.Text(), "", bpm.HumanCommand{Revision: 1, Action: "approve", EvidenceDigest: body["evidenceDigest"].(string)})
				if err != store.ErrStale {
					t.Fatalf("expired %v", err)
				}
				tick()
				l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
				l.count("runs WHERE ns=$1 AND state='CANCELLED'", 2)
			case "complete":
				l.call("john", path+"/decisions", body, 200)
				tick()
				tick()
				l.count("runs WHERE ns=$1 AND state='COMPLETED'", 3)
			}
			l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 0)
			l.count("human_task WHERE ns=$1 AND status IN ('PENDING','CLAIMED')", 0)
		})
	}
}
