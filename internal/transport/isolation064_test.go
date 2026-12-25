package transport

import (
	"strings"
	"testing"
	"time"
)

// A missing pinned reader in the first run must not starve later work.
// Corrupt only a disposable release via the fixture administrator.
func TestPinnedReaderIsolation(t *testing.T) {
	for _, mode := range []string{"timer", "lease", "pausing"} {
		t.Run(mode, func(t *testing.T) {
			l := evidenceLab(t)
			var firstInput obj
			start := func(next string) string {
				if mode == "timer" {
					input := l.caseInput()
					if firstInput == nil {
						firstInput = input
					}
					return l.startFlow(strings.ReplaceAll(waiting, " late", " "+next), input).ID
				}
				nodes := "- {id: first, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: " + next + "}}\n- {id: " + next + ", kind: end, outcome: COMPLETED, edges: {}}\n"
				return l.startFlow(nodes, obj{"text": "hello"}).ID
			}
			first := start("bad")
			l.now = l.now.Add(time.Second)
			second := start("good")
			l.exec("UPDATE wf.releases SET graph='{}' WHERE ns=$1 AND id=(SELECT release_id FROM wf.runs WHERE ns=$1 AND id=$2)", first)
			scan := l.db.Tick
			if mode == "timer" {
				l.now = l.now.Add(46 * 24 * time.Hour)
			} else {
				if mode == "pausing" {
					l.exec(`UPDATE wf.runs SET state='PAUSING',snapshot=jsonb_set(snapshot,'{Status}','"PAUSING"') WHERE ns=$1`)
				}
				l.exec(`UPDATE wf.tasks SET state='RUNNING',epoch=3,due_at=now()-CASE WHEN run_id=$2 THEN interval '2 hours' ELSE interval '1 hour' END WHERE ns=$1`, first)
				l.exec(`INSERT INTO wf.attempts(tenant,ns,task_id,epoch,id,worker_id,grant_id,expires_at) SELECT tenant,ns,id,epoch,id,'fixture','test',due_at FROM wf.tasks WHERE ns=$1`)
				scan = l.db.Expire
			}
			for range 3 {
				check(t, scan(t.Context(), l.scope))
			}
			l.count("history WHERE ns=$1 AND event_type='INCIDENT_OPENED' AND payload->>'code'='PINNED_PLAN_UNAVAILABLE'", 1)
			var a, b string
			check(t, l.admin.QueryRow(t.Context(), "SELECT a.state,b.state FROM wf.runs a JOIN wf.runs b USING(tenant,ns) WHERE a.ns=$1 AND a.id=$2 AND b.id=$3", l.scope.Namespace, first, second).Scan(&a, &b))
			if a != "INCIDENT" {
				t.Fatal(a)
			}
			if mode == "timer" {
				if b != "REJECTED" {
					t.Fatal(b)
				}
				l.count("timers WHERE ns=$1 AND fired_at IS NOT NULL", 1)
				l.count("timers WHERE ns=$1 AND cancelled AND fired_at IS NULL", 1)
				// Prove the unique correlation slot is reusable.
				if next := l.startFlow(waiting, firstInput); next.ID == "" {
					t.Fatal("missing replacement run")
				}
				l.count("timers WHERE ns=$1 AND NOT cancelled AND fired_at IS NULL", 1)
			} else {
				l.count("history WHERE ns=$1 AND payload->>'code'='ATTEMPTS_EXHAUSTED'", 1)
				l.count("attempts WHERE ns=$1 AND disposition='EXPIRED'", 2)
				l.count("tasks WHERE ns=$1 AND state='FAILED'", 2)
			}
		})
	}
}

func TestPinnedHumanIsolation(t *testing.T) {
	l := evidenceLab(t)
	r := l.startFlow(strings.ReplaceAll(reviewNode, "review", "first"), l.caseInput())
	l.exec("UPDATE wf.releases SET graph='{}' WHERE ns=$1 AND id=(SELECT release_id FROM wf.runs WHERE ns=$1 AND id=$2)", r.ID)
	l.now = l.now.Add(49 * time.Hour)
	for range 2 {
		check(t, l.db.Tick(t.Context(), l.scope))
	}
	l.count("timers WHERE ns=$1 AND cancelled AND fired_at IS NULL", 2)
	l.count("human_task WHERE ns=$1 AND status='INCIDENT' AND revision=2", 1)
	l.count("history WHERE ns=$1 AND payload->>'code'='PINNED_PLAN_UNAVAILABLE'", 1)
}

func TestPinnedChildrenIsolation(t *testing.T) {
	l := accessLab(t)
	const graph = `- {id: first, kind: map, uses: lab.echo@1.0.0, bind: {items: $input.bids}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {list: $nodes.first.output.results}}
`
	r := l.startFlow(graph, obj{"bids": []any{obj{"vendor": "A"}, obj{"vendor": "B"}}})
	l.exec("UPDATE wf.releases SET graph='{}' WHERE ns=$1 AND id=(SELECT release_id FROM wf.runs WHERE ns=$1 AND id=$2)", r.ID)
	l.exec("UPDATE wf.timers SET due_at=now()-interval '1 minute' WHERE ns=$1")
	l.now = l.now.Add(24 * time.Hour)
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
	l.count("runs WHERE ns=$1 AND state='CANCELLED'", 2)
	l.count("tasks WHERE ns=$1 AND state='CANCELLED'", 2)
}

func TestPinnedSiblingIsolation(t *testing.T) {
	l := accessLab(t)
	const graph = `- {id: first, kind: fork, edges: {left: count, right: echo}, pair: both}
- {id: count, kind: task, uses: text.length@1.0.0, bind: {text: $input.text}, edges: {ok: both}}
- {id: echo, kind: task, uses: text.echo@1.0.0, bind: {text: $input.text}, edges: {ok: both}}
- {id: both, kind: join, edges: {ok: done}, pair: first}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	r := l.startFlow(graph, obj{"text": "hello"})
	l.exec("UPDATE wf.releases SET graph='{}' WHERE ns=$1 AND id=(SELECT release_id FROM wf.runs WHERE ns=$1 AND id=$2)", r.ID)
	l.exec(`UPDATE wf.tasks SET state='RUNNING',epoch=3,due_at=now()+CASE WHEN pool='echo' THEN interval '-1 hour' ELSE interval '1 hour' END WHERE ns=$1`)
	l.exec(`INSERT INTO wf.attempts(tenant,ns,task_id,epoch,id,worker_id,grant_id,expires_at) SELECT tenant,ns,id,epoch,id,'fixture','test',due_at FROM wf.tasks WHERE ns=$1`)
	check(t, l.db.Expire(t.Context(), l.scope))
	l.count("attempts WHERE ns=$1 AND disposition='CANCELLED'", 1)
	l.count("attempts WHERE ns=$1 AND disposition='EXPIRED'", 1)
	l.count("tasks WHERE ns=$1 AND state='CANCELLED'", 1)
	l.count("tasks WHERE ns=$1 AND state='FAILED'", 1)
}

// A scheduler without the application's compiler is not evidence that the
// stored plan is corrupt. A compatible process must still be able to resume.
func TestPinnedReaderHandoff(t *testing.T) {
	l := evidenceLab(t)
	l.startFlow(waiting, l.caseInput())
	l.now = l.now.Add(time.Second)
	// Use a core call. A vendor map also depends on the procurement pack.
	const graph = `- {id: first, kind: call, uses: lab.echo@1.0.0, deadline: P46D, bind: {text: abc}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}}
`
	l.startFlow(graph, obj{})
	l.now = l.now.Add(47 * 24 * time.Hour)
	bare := l.db
	bare.Pack = nil
	check(t, bare.Tick(t.Context(), l.scope))
	l.count("runs WHERE ns=$1 AND state='WAITING'", 2)
	l.count("timers WHERE ns=$1 AND correlation IS NOT NULL AND fired_at IS NULL AND NOT cancelled", 1)
	check(t, bare.Tick(t.Context(), l.scope))
	l.count("timers WHERE ns=$1 AND kind='children' AND fired_at IS NOT NULL", 1)
	l.now = l.now.Add(time.Minute)
	check(t, bare.Tick(t.Context(), l.scope))
	for range 5 {
		l.now = l.now.Add(time.Hour)
		check(t, bare.Tick(t.Context(), l.scope))
	}
	l.count("history WHERE ns=$1 AND event_type='PINNED_READER_REQUIRED'", 1)
	l.count("outbox WHERE ns=$1 AND envelope->>'kind'='reader_required'", 1)
	l.count("timers WHERE ns=$1 AND correlation IS NOT NULL AND fired_at IS NULL AND NOT cancelled", 1)
	check(t, l.db.Tick(t.Context(), l.scope))
	l.count("runs WHERE ns=$1 AND state='REJECTED'", 1)
	l.count("timers WHERE ns=$1 AND correlation IS NOT NULL AND fired_at IS NOT NULL", 1)
}
