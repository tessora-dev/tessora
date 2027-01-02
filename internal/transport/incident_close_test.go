package transport

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"example.com/tessora/internal/store"
)

// closeLab serves the core alone: no module is installed on its store, so
// the incident policy is the core's own.
func closeLab(t *testing.T) *lab {
	l := operatorLab(t)
	l.alone()
	return l
}

// alone takes the modules off the lab's store and makes the initiator of the
// lab's runs an operator too.
func (l *lab) alone() {
	l.t.Helper()
	l.db.Operations, l.db.Waits, l.db.Cases, l.db.Incidents = nil, nil, nil, nil
	l.db.ReconciliationKey = ""
	l.api = AccessHandler(l.db, l.scope, nil)
	l.exec("UPDATE wf.member SET role='workflow-operator',revision=revision+1 WHERE ns=$1 AND actor='bob'")
	s, e := l.db.NewSession(l.t.Context(), l.scope, "https://test.invalid", "bob", l.now.Add(time.Hour))
	check(l.t, e)
	l.sessions["bob"] = s
}

// recover sends one recovery command under a key that the caller chooses.
func (l *lab) recover(user, run, key string, body obj, status int) obj {
	l.t.Helper()
	b, _ := json.Marshal(body)
	r := httptest.NewRequest("POST", "/v1/namespaces/"+l.scope.Namespace+"/registry/runs/"+run+"/recovery", bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+l.sessions[user].Token)
	r.Header.Set("Idempotency-Key", key)
	w := httptest.NewRecorder()
	l.api.ServeHTTP(w, r)
	if w.Code != status {
		l.t.Fatalf("%s %v got %d want %d %s", user, body, w.Code, status, w.Body)
	}
	var out obj
	check(l.t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}

// closing is the close command for a run as its status stands.
func (l *lab) closing(run string) obj {
	l.t.Helper()
	status := l.recover("ops", run, rand.Text(), obj{"action": "status"}, 200)
	var incident string
	check(l.t, l.admin.QueryRow(l.t.Context(), "SELECT id FROM wf.history WHERE ns=$1 AND run_id=$2 AND event_type='INCIDENT_OPENED' ORDER BY sequence DESC LIMIT 1", l.scope.Namespace, run).Scan(&incident))
	return obj{"action": "close", "target": incident, "revision": status["revision"], "reason": "unrecoverable", "reference": "OPS-7"}
}

func (l *lab) closed(want int) {
	l.t.Helper()
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED'", want)
	l.count("runs WHERE ns=$1 AND state='FAILED'", want)
}

// The operators' surface of a deployed cell offers the close, and on the
// core alone one operator closes there. This is the handler that cmd/control
// mounts. The other tests of this file use the lab's.
func TestDeployedClose(t *testing.T) {
	l := closeLab(t)
	l.api = OperatorHandler(l.db, l.scope, nil, nil)
	_, f := l.failedRun("failure")
	body := l.closing(f.Run)
	l.recover("peter", f.Run, rand.Text(), body, 403)
	if got := l.recover("ops", f.Run, rand.Text(), body, 200); got["status"] != "FAILED" || got["remaining"] != float64(0) {
		t.Fatal(got)
	}
	l.closed(1)
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED' AND actor='ops' AND payload->>'reason'='unrecoverable'", 1)
}

// With the core alone, one operator closes an incident as failed. The
// command names the revision it was decided on and is idempotent, and the
// event records who closed and why.
func TestIncidentClose(t *testing.T) {
	l := closeLab(t)
	_, f := l.failedRun("failure")
	status := l.recover("ops", f.Run, rand.Text(), obj{"action": "status"}, 200)
	body := l.closing(f.Run)
	if status["status"] != "INCIDENT" || status["closeTarget"] != body["target"] || status["waiverTarget"] != nil {
		t.Fatal(status)
	}
	// The person who started the run is an operator here and still cannot close it.
	l.recover("bob", f.Run, rand.Text(), body, 403)
	l.recover("peter", f.Run, rand.Text(), body, 403)
	for field, value := range (obj{"target": "wrong", "revision": int(status["revision"].(float64)) + 1}) {
		bad := obj{}
		for k, v := range body {
			bad[k] = v
		}
		bad[field] = value
		l.recover("ops", f.Run, rand.Text(), bad, 409)
	}
	for field, value := range (obj{"reason": "manual_reconciliation", "reference": "no ticket", "actor": "john"}) {
		bad := obj{}
		for k, v := range body {
			bad[k] = v
		}
		bad[field] = value
		l.recover("ops", f.Run, rand.Text(), bad, 422)
	}
	l.closed(0)
	key := rand.Text()
	receipt := l.recover("ops", f.Run, key, body, 200)
	if receipt["status"] != "FAILED" || receipt["action"] != "close" || receipt["remaining"] != float64(0) {
		t.Fatal(receipt)
	}
	// The same key answers with the same receipt and writes nothing more.
	if again := l.recover("ops", f.Run, key, body, 200); !reflect.DeepEqual(again, receipt) {
		t.Fatal(again)
	}
	other := obj{}
	for k, v := range body {
		other[k] = v
	}
	other["reference"] = "OPS-8"
	l.recover("ops", f.Run, key, other, 409)
	l.recover("ops", f.Run, rand.Text(), body, 409)
	l.closed(1)
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED' AND actor='ops' AND payload->>'actor'='ops' AND payload->>'reason'='unrecoverable' AND payload->>'reference'='OPS-7' AND payload->>'target'='"+body["target"].(string)+"' AND NOT payload ? 'proposal'", 1)
	if got := l.recover("ops", f.Run, rand.Text(), obj{"action": "status"}, 200); got["status"] != "FAILED" || got["closeTarget"] != nil {
		t.Fatal(got)
	}
}

// One operator cannot close while a compensation is outstanding, and what is
// outstanding is read from the history and not from the snapshot.
func TestIncidentCloseOutstanding(t *testing.T) {
	for _, mode := range []string{"waived", "snapshot"} {
		t.Run(mode, func(t *testing.T) {
			l := closeLab(t)
			ctx := t.Context()
			forward, e := l.publishChild(immediateChild)
			check(t, e)
			undo, e := l.publishChild(undoChild)
			check(t, e)
			r := l.startFlow(fmt.Sprintf(`- {id: first, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: one}, compensate: "release:%[2]s"}, edges: {ok: second}}
- {id: second, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: two}, compensate: "release:%[2]s"}, edges: {ok: finish}}
- {id: finish, kind: end, outcome: REJECTED, edges: {}}
`, forward.Digest, undo.Digest), obj{})
			tick := func() { check(t, l.db.Tick(ctx, l.scope)) }
			tick()
			tick()
			tick()
			p, f := l.claimEcho("two")
			f.Status = "failure"
			f.Payload = obj{}
			check(t, l.db.Apply(ctx, p, rand.Text(), f))
			tick()
			waive := func() {
				status := l.recover("ops", r.ID, rand.Text(), obj{"action": "status"}, 200)
				if status["closeTarget"] != nil {
					t.Fatal(status)
				}
				l.recover("ops", r.ID, rand.Text(), l.closing(r.ID), 409)
				l.recover("ops", r.ID, rand.Text(), obj{"action": "waive", "target": status["waiverTarget"], "revision": status["revision"], "reason": "manual_reconciliation", "reference": "OPS-42"}, 200)
				tick()
			}
			waive()
			if mode == "snapshot" {
				// A snapshot that lost its list still has one compensation in the history.
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Undo}','null') WHERE ns=$1 AND id=$2", r.ID)
				l.recover("ops", r.ID, rand.Text(), l.closing(r.ID), 409)
				l.closed(0)
				return
			}
			waive()
			l.closed(0)
			if got := l.recover("ops", r.ID, rand.Text(), l.closing(r.ID), 200); got["status"] != "FAILED" {
				t.Fatal(got)
			}
			l.closed(1)
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_WAIVED' AND actor='ops'", 2)
		})
	}
}

// A scope with a policy row requires two people. A process with no key and
// no module refuses the close there, and so does the database.
func TestIncidentCloseProtected(t *testing.T) {
	l := closeLab(t)
	ctx := t.Context()
	_, f := l.failedRun("failure")
	body := l.closing(f.Run)
	insert := func() error {
		tx, e := l.db.Pool.Begin(ctx)
		check(t, e)
		defer tx.Rollback(ctx)
		_, e = tx.Exec(ctx, "SELECT set_config('wf.tenant','acme',true),set_config('wf.ns',$1,true)", l.scope.Namespace)
		check(t, e)
		_, e = tx.Exec(ctx, `INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload)
 SELECT tenant,ns,run_id,max(sequence)+1,$3,'INCIDENT_CLOSED_FAILED','ops',$4 FROM wf.history WHERE tenant='acme' AND ns=$1 AND run_id=$2 GROUP BY tenant,ns,run_id`,
			l.scope.Namespace, f.Run, rand.Text(), obj{"target": body["target"], "reason": "unrecoverable", "reference": "OPS-7", "revision": body["revision"]})
		return e
	}
	check(t, insert())
	pub, _, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	l.exec("INSERT INTO wf.incident_policy(tenant,ns,public_key) VALUES('acme',$1,$2)", hex.EncodeToString(pub))
	l.recover("ops", f.Run, rand.Text(), body, 403)
	l.closed(0)
	var refused *pgconn.PgError
	if e := insert(); !errors.As(e, &refused) || refused.Code != "42501" || !strings.Contains(refused.Message, "reviewed_close") {
		t.Fatal("the database accepted a close by one operator in a protected scope: ", e)
	}
	// Without the row the same command closes.
	l.exec("DELETE FROM wf.incident_policy WHERE ns=$1")
	l.recover("ops", f.Run, rand.Text(), body, 200)
	l.closed(1)
}

// No close beside a proposal, even after the scope stops requiring two people.
func TestIncidentCloseProposed(t *testing.T) {
	l, key := incidentLab(t)
	_, f := l.failedRun("failure")
	l.propose(key, f.Run)
	l.exec("DELETE FROM wf.reconciliation_record WHERE ns=$1")
	l.exec("DELETE FROM wf.incident_policy WHERE ns=$1")
	l.alone()
	l.recover("ops", f.Run, rand.Text(), l.closing(f.Run), 403)
	l.closed(0)
}

// With the process management module installed, closing takes two people.
func TestIncidentCloseModule(t *testing.T) {
	l := operatorLab(t)
	_, f := l.failedRun("failure")
	if status := l.recover("ops", f.Run, rand.Text(), obj{"action": "status"}, 200); status["closeTarget"] != nil {
		t.Fatal(status)
	}
	l.recover("ops", f.Run, rand.Text(), l.closing(f.Run), 403)
	l.closed(0)
}

// Who recovers a run is the policy's answer: the role, and whether the
// person who started the run may.
func TestIncidentRoles(t *testing.T) {
	l := closeLab(t)
	_, f := l.failedRun("failure")
	status := obj{"action": "status"}
	l.recover("bob", f.Run, rand.Text(), status, 403)
	l.db.Incidents = store.Operators{Initiator: true}
	l.api = AccessHandler(l.db, l.scope, nil)
	l.recover("bob", f.Run, rand.Text(), status, 200)
	l.db.Incidents = store.Operators{Role: "run-recoverer"}
	l.api = AccessHandler(l.db, l.scope, nil)
	l.recover("ops", f.Run, rand.Text(), status, 403)
	l.exec("UPDATE wf.member SET role='run-recoverer',revision=revision+1 WHERE ns=$1 AND actor='ops'")
	s, e := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "ops", l.now.Add(time.Hour))
	check(t, e)
	l.sessions["ops"] = s
	if got := l.recover("ops", f.Run, rand.Text(), l.closing(f.Run), 200); got["status"] != "FAILED" {
		t.Fatal(got)
	}
	l.closed(1)
}
