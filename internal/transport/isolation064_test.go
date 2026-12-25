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
			start := func(next string) string {
				if mode == "timer" {
					return l.startFlow(strings.ReplaceAll(waiting, " late", " "+next), l.caseInput()).ID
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
			} else {
				l.count("history WHERE ns=$1 AND payload->>'code'='ATTEMPTS_EXHAUSTED'", 1)
				l.count("attempts WHERE ns=$1 AND disposition='EXPIRED'", 2)
				l.count("tasks WHERE ns=$1 AND state='FAILED'", 2)
			}
		})
	}
}
