package transport

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/bpm"
	"example.com/tessora/internal/kernel"
	"example.com/tessora/internal/store"
)

const reviews = "registry/incidents"

func incidentLab(t *testing.T) (*lab, ed25519.PrivateKey) {
	l := operatorLab(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	l.db.ReconciliationKey = hex.EncodeToString(pub)
	l.exec("INSERT INTO wf.incident_policy(tenant,ns,public_key) VALUES('acme',$1,$2)", l.db.ReconciliationKey)
	l.api = AccessHandler(l.db, l.scope, nil)
	check(t, l.db.CheckReviewPolicy(t.Context(), l.scope))
	disabled := l.db
	disabled.ReconciliationKey = ""
	if disabled.CheckReviewPolicy(t.Context(), l.scope) != store.ErrDenied {
		t.Fatal("missing deployment key accepted")
	}
	for _, actor := range []string{"john", "may", "bob"} {
		l.exec("UPDATE wf.member SET role='workflow-operator' WHERE ns=$1 AND actor=$2", actor)
		s, e := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", actor, l.now.Add(time.Hour))
		check(t, e)
		l.sessions[actor] = s
	}
	return l, priv
}

func (l *lab) failedRun(outcome string) (store.Principal, store.Result) {
	l.t.Helper()
	l.startFlow(undoChild, obj{"text": "do not expose"})
	p, f := l.claimEcho("do not expose")
	f.Status = outcome
	f.Payload = obj{}
	check(l.t, l.db.Apply(l.t.Context(), p, rand.Text(), f))
	return p, f
}

func (l *lab) prepareProof(priv ed25519.PrivateKey, run string) (obj, string) {
	l.t.Helper()
	return l.proofWithReference(priv, run, "OPS-130")
}
func (l *lab) proofWithReference(priv ed25519.PrivateKey, run, ref string) (obj, string) {
	l.t.Helper()
	status := l.call("ops", reviews, obj{"action": "inspect", "run": run}, 200)
	cmd := obj{"action": "prepare", "revision": status["revision"], "run": run, "reference": ref, "evidence": fmt.Sprintf("%x", sha256.Sum256([]byte("fixture independent evidence"))), "expires": l.now.Add(5 * time.Minute).Unix()}
	l.exec("INSERT INTO wf.reconciliation_record(tenant,ns,run_id,reference,evidence_sha256) VALUES('acme',$1,$2,$3,$4) ON CONFLICT DO NOTHING", run, cmd["reference"], cmd["evidence"])
	prepared := l.call("ops", reviews, cmd, 200)
	statement := prepared["statement"].(string)
	if strings.Contains(statement, "do not expose") || fmt.Sprintf("%x", sha256.Sum256([]byte(statement))) != prepared["proposal"] {
		l.t.Fatal("unsafe proof")
	}
	cmd["action"] = "propose"
	cmd["signature"] = hex.EncodeToString(ed25519.Sign(priv, []byte(statement)))
	return cmd, prepared["proposal"].(string)
}
func (l *lab) propose(priv ed25519.PrivateKey, run string) obj {
	l.t.Helper()
	cmd, digest := l.prepareProof(priv, run)
	out := l.call("ops", reviews, cmd, 200)
	if out["proposal"] != digest || out["status"] != "INCIDENT" {
		l.t.Fatal(out)
	}
	return obj{"action": "approve", "run": run, "proposal": digest, "revision": out["revision"]}
}

func TestIncidentReview(t *testing.T) {
	l, key := incidentLab(t)
	p, f := l.failedRun("unknown")
	list := obj{"action": "list"}
	l.call("peter", reviews, list, 403)
	if len(l.call("bob", reviews, list, 200)["items"].([]any)) != 0 {
		t.Fatal("initiator could read")
	}
	if len(l.call("ops", reviews, list, 200)["items"].([]any)) != 1 {
		t.Fatal("missing root")
	}
	inspect := obj{"action": "inspect", "run": f.Run}
	l.call("bob", reviews, inspect, 403)
	if l.call("ops", reviews, inspect, 200)["code"] != "UNKNOWN_OUTCOME" {
		t.Fatal("original outcome")
	}
	other, _ := incidentLab(t)
	other.call("ops", reviews, inspect, 404)
	cmd, digest := l.prepareProof(key, f.Run)
	for field, value := range (obj{"actor": "bob", "receipt": "fake", "reference": "OPS-99", "evidence": strings.Repeat("0", 64), "signature": strings.Repeat("a", 128), "revision": 99}) {
		bad := maps.Clone(cmd)
		bad[field] = value
		want := 403
		if field == "actor" || field == "receipt" {
			want = 422
		}
		if field == "revision" {
			want = 409
		}
		l.call("ops", reviews, bad, want)
	}
	l.call("john", reviews, cmd, 403)
	out := l.call("ops", reviews, cmd, 200)
	l.call("ops", reviews, cmd, 409)
	approve := obj{"action": "approve", "run": f.Run, "revision": out["revision"], "proposal": digest}
	l.call("ops", reviews, approve, 403)
	l.call("bob", reviews, approve, 403)
	changed := maps.Clone(approve)
	changed["proposal"] = strings.Repeat("0", 64)
	l.call("john", reviews, changed, 409)
	if got := l.call("john", reviews, inspect, 200); got["proposal"] != digest || got["signature"] != nil {
		t.Fatal(got)
	}
	if got := l.call("john", reviews, approve, 200); got["status"] != "FAILED" {
		t.Fatal(got)
	}
	if len(l.call("ops", reviews, list, 200)["items"].([]any)) != 0 {
		t.Fatal("closed item still listed")
	}
	if got := l.call("ops", reviews, inspect, 200); got["code"] != "UNKNOWN_OUTCOME" || got["closedByProposal"] != digest {
		t.Fatal(got)
	}
	check(t, l.db.Rebuild(t.Context(), l.scope))
	check(t, l.db.Tick(t.Context(), l.scope))
	if e := l.db.Apply(t.Context(), p, rand.Text(), f); e != store.ErrStale {
		t.Fatal(e)
	}
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED' AND actor='john'", 1)
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_REVIEW_PROPOSED' AND actor='ops'", 1)
	l.count("history WHERE ns=$1 AND event_type IN ('TASK_SUCCEEDED','RUN_COMPLETED','COMPENSATION_COMPLETED')", 0)
	l.count("attempts WHERE ns=$1 AND disposition='unknown'", 1)
	l.count("outbox WHERE ns=$1 AND subject LIKE 'cmd.%'", 1)
	l.count("outputs WHERE ns=$1", 0)
}

func TestIncidentRace(t *testing.T) {
	for _, same := range []bool{true, false} {
		t.Run(fmt.Sprint(same), func(t *testing.T) {
			l, key := incidentLab(t)
			_, f := l.failedRun("failure")
			proof := l.propose(key, f.Run)
			raw, _ := json.Marshal(proof)
			var cmd bpm.IncidentCommand
			check(t, json.Unmarshal(raw, &cmd))
			ctx := t.Context()
			id := rand.Text()
			apply := func(user string, c bpm.IncidentCommand) error {
				_, e := bpm.ReviewIncidents(ctx, l.db, l.scope, store.Credentials{Token: l.sessions[user].Token}, id, c)
				return e
			}
			done := make(chan error, 2)
			go func() { done <- apply("john", cmd) }()
			go func() {
				c := cmd
				if !same {
					c.Action = "reject"
					done <- apply("may", c)
					return
				}
				done <- apply("john", c)
			}()
			a, b := <-done, <-done
			if a != nil {
				a, b = b, a
			}
			if a != nil || same && b != nil || !same && b != kernel.ErrConflict {
				t.Fatal(a, b)
			}
			l.count("history WHERE ns=$1 AND event_type IN ('INCIDENT_CLOSED_FAILED','INCIDENT_REVIEW_REJECTED')", 1)
			if same {
				c := cmd
				c.Action = "reject"
				if err := apply("john", c); err != store.ErrReused {
					t.Fatal(err)
				}
				l.count("audit WHERE ns=$1 AND action='reviewIncidents' AND outcome='deny'", 1)
				l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='john'")
				if err := apply("john", cmd); err != store.ErrUnauthenticated {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestIncidentRecheck(t *testing.T) {
	for _, mode := range []string{"expired", "revoked", "rotated", "changed", "history", "effect", "attempt", "record", "timer", "human"} {
		t.Run(mode, func(t *testing.T) {
			l, key := incidentLab(t)
			_, f := l.failedRun("failure")
			c := l.propose(key, f.Run)
			want := 403
			switch mode {
			case "expired":
				l.now = l.now.Add(5 * time.Minute)
				want = 409
			case "revoked":
				l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='ops'")
			case "rotated":
				pub, _, e := ed25519.GenerateKey(rand.Reader)
				check(t, e)
				l.db.ReconciliationKey = hex.EncodeToString(pub)
				l.api = AccessHandler(l.db, l.scope, nil)
			case "changed":
				l.exec("UPDATE wf.runs SET snapshot=jsonb_set(snapshot,'{Input,text}','\"changed\"') WHERE ns=$1")
			case "record":
				l.exec("UPDATE wf.reconciliation_record SET revoked_at=now() WHERE ns=$1")
			case "timer":
				l.exec("INSERT INTO wf.timers(tenant,ns,id,run_id,visit_id,kind,generation,due_at) SELECT tenant,ns,'late',run_id,id,'timeout',1,now() FROM wf.visits WHERE ns=$1 AND run_id=$2 LIMIT 1", f.Run)
				l.count("timers WHERE ns=$1 AND id='late'", 1)
				want = 409
			case "human":
				l.exec("INSERT INTO wf.human_task(tenant,ns,id,run_id,visit_id,candidate_group,assignment_reason,revision,digest,due_at,status,evidence,source_revision) VALUES('acme',$1,'late',$2,'v','ops','group',1,'x',now(),'PENDING','{}',1)", f.Run)
				want = 409
			case "attempt":
				l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1")
				want = 409
			case "history":
				l.exec("UPDATE wf.history SET payload='{}' WHERE ns=$1 AND event_type='INCIDENT_OPENED'")
				want = 409
			case "effect":
				l.exec("INSERT INTO wf.effects(tenant,ns,operation_key,task_id,digest,state,provider) VALUES('acme',$1,'key',$2,'d','UNKNOWN_OUTCOME','fixture')", f.Task)
				want = 409
			}
			l.call("john", reviews, c, want)
			l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
			l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED'", 0)
			if mode == "rotated" {
				l.exec("UPDATE wf.incident_policy SET public_key=$2 WHERE ns=$1", l.db.ReconciliationKey)
				l.call("john", reviews, c, 403)
			}
			c["action"] = "reject"
			l.call("john", reviews, c, 200)
			l.count("history WHERE ns=$1 AND event_type='INCIDENT_REVIEW_REJECTED'", 1)
		})
	}
}

func TestIncidentStack(t *testing.T) {
	l, key := incidentLab(t)
	ctx := t.Context()
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	undo, e := l.publishChild(undoChild)
	check(t, e)
	flow := fmt.Sprintf(`- {id: first, kind: call, deadline: 1h, uses: "release:%s", bind: {input: {text: one}, compensate: "release:%s"}, edges: {ok: done}}
- {id: done, kind: end, outcome: REJECTED, edges: {}}
`, leaf.Digest, undo.Digest)
	r := l.startFlow(flow, obj{})
	check(t, l.db.Tick(ctx, l.scope))
	check(t, l.db.Tick(ctx, l.scope))
	p, f := l.claimEcho("one")
	f.Status = "unknown"
	f.Payload = obj{}
	check(t, l.db.Apply(ctx, p, rand.Text(), f))
	check(t, l.db.Tick(ctx, l.scope))
	l.call("ops", reviews, obj{"action": "inspect", "run": f.Run}, 403)
	if len(l.call("ops", reviews, obj{"action": "list"}, 200)["items"].([]any)) != 1 {
		t.Fatal("child visible")
	}
	view := l.call("ops", reviews, obj{"action": "inspect", "run": r.ID}, 200)
	if view["remaining"] != float64(1) {
		t.Fatal(view)
	}
	legacy := "registry/runs/" + r.ID + "/recovery"
	l.call("ops", legacy, obj{"action": "waive", "revision": view["revision"], "reference": "REF-1", "reason": "manual_reconciliation", "target": "unused"}, 403)
	unkeyed := l.db
	unkeyed.ReconciliationKey = ""
	_, err := unkeyed.RecoverWorkflow(ctx, l.scope, store.Credentials{Token: l.sessions["ops"].Token}, r.ID, rand.Text(), store.RecoveryCommand{Action: "waive", Revision: int(view["revision"].(float64)), Target: "x", Reason: "manual_reconciliation", Reference: "REF-1"})
	if err != store.ErrDenied {
		t.Fatal("unkeyed waiver", err)
	}
	cmd := l.propose(key, r.ID)
	l.exec("UPDATE wf.history SET event_type='CORRUPT' WHERE ns=$1 AND run_id=$2 AND event_type='INCIDENT_OPENED'", f.Run)
	l.call("john", reviews, cmd, 409)
	l.exec("UPDATE wf.history SET event_type='INCIDENT_OPENED' WHERE ns=$1 AND run_id=$2 AND event_type='CORRUPT'", f.Run)
	l.exec("UPDATE wf.attempts SET disposition='failure' WHERE ns=$1")
	l.call("john", reviews, cmd, 403)
	l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1")
	got := l.call("john", reviews, cmd, 200)
	if got["remaining"] != float64(0) || got["status"] != "INCIDENT" {
		t.Fatal(got)
	}
	l.call("john", reviews, cmd, 409)
	check(t, l.db.Tick(ctx, l.scope))
	l.call("john", reviews, l.propose(key, r.ID), 200)
	l.count("history WHERE ns=$1 AND event_type='COMPENSATION_WAIVED'", 1)
	l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 0)
	l.count("history WHERE ns=$1 AND event_type='INCIDENT_CLOSED_FAILED'", 1)
	l.count("attempts WHERE ns=$1 AND disposition='unknown'", 1)
	l.count("outbox WHERE ns=$1 AND subject LIKE 'cmd.%'", 1)
}

func TestIncidentPages(t *testing.T) {
	l, _ := incidentLab(t)
	_, f := l.failedRun("failure")
	l.exec(`INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot)
 SELECT r.tenant,r.ns,'row-'||n,r.release_id,'b-'||n,r.input,r.state,r.snapshot
 FROM wf.runs r CROSS JOIN generate_series(1,50) n WHERE ns=$1 AND id=$2`, f.Run)
	l.exec(`INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload)
 SELECT tenant,ns,id,1,id,'RUN_STARTED','bob','{}' FROM wf.runs WHERE ns=$1 AND id LIKE 'row-%'`)
	page := l.call("ops", reviews, obj{"action": "list"}, 200)
	if len(page["items"].([]any)) != 50 || page["after"] == nil {
		t.Fatal("first page")
	}
	next := l.call("ops", reviews, obj{"action": "list", "after": page["after"]}, 200)
	if len(next["items"].([]any)) != 1 || next["after"] != nil {
		t.Fatal("last page")
	}
	l.call("ops", reviews, obj{"action": "list", "run": f.Run}, 422)
}
