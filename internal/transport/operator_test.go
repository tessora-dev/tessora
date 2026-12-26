package transport

import (
	"crypto/rand"
	"fmt"
	"strings"
	"testing"
	"time"

	"example.com/tessora/internal/store"
)

func operatorLab(t *testing.T) *lab {
	l := accessLab(t)
	l.exec("INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES('acme',$1,'ops','https://test.invalid','ops','workflow-operator','sales')")
	s, e := l.db.NewSession(t.Context(), l.scope, "https://test.invalid", "ops", l.now.Add(4*time.Hour))
	check(t, e)
	l.sessions["ops"] = s
	l.db.WorkflowRecovery = true
	l.api = AccessHandler(l.db, l.scope, nil)
	return l
}

func TestRecoveryRestart(t *testing.T) {
	for _, mode := range []string{"success", "unknown", "exhaust", "deadline", "cancel", "race", "inconsistent"} {
		t.Run(mode, func(t *testing.T) {
			l := operatorLab(t)
			ctx := t.Context()
			leaf, e := l.publishChild(undoChild)
			check(t, e)
			flow := strings.Replace(windowFlow(leaf.Digest), "limit: 128, window: 8", "limit: 3, window: 2, restarts: 1", 1)
			root := l.startFlow(flow, obj{"items": []any{obj{"text": "one"}, obj{"text": "two"}, obj{"text": "three"}}})
			p, first := l.claimEcho("one")
			check(t, l.db.Apply(ctx, p, rand.Text(), first))
			p, bad := l.claimEcho("two")
			bad.Status = "failure"
			bad.Payload = obj{}
			if mode == "unknown" {
				bad.Status = "unknown"
			}
			check(t, l.db.Apply(ctx, p, rand.Text(), bad))
			tick := func() { check(t, l.db.Tick(ctx, l.scope)) }
			tick()
			path := "registry/runs/" + root.ID + "/recovery"
			status := obj{"action": "status"}
			l.call("john", path, status, 403)
			if mode == "success" {
				other := operatorLab(t)
				other.call("ops", path, status, 404)
				creds := store.Credentials{Token: l.sessions["ops"].Token}
				wrong := l.scope
				wrong.Tenant = "other"
				if _, e = l.db.RecoverWorkflow(ctx, wrong, creds, root.ID, rand.Text(), store.RecoveryCommand{Action: "status"}); e != store.ErrUnauthenticated {
					t.Fatal("cross-tenant session", e)
				}
			}
			l.call("ops", path, obj{"action": "status", "actor": "ops"}, 422)
			l.call("ops", "registry/runs/"+bad.Run+"/recovery", status, 403)
			got := l.call("ops", path, status, 200)
			if mode == "unknown" {
				if got["status"] != "INCIDENT" || got["restartTargets"] != nil {
					t.Fatal(got)
				}
				l.count("children WHERE ns=$1", 2)
				return
			}
			if got["status"] != "WAITING" || fmt.Sprint(got["restartTargets"]) != "["+bad.Run+"]" {
				t.Fatal(got)
			}
			l.count("history WHERE ns=$1 AND event_type='CHILD_RESTART_REQUIRED'", 1)
			tick()
			l.count("history WHERE ns=$1 AND event_type='CHILD_RESTART_REQUIRED'", 1)
			rev := int(got["revision"].(float64))
			body := obj{"action": "restart", "revision": rev, "target": first.Run, "reason": "transient_failure", "reference": "OPS-17"}
			l.call("ops", path, body, 409)
			body["target"] = bad.Run
			if mode == "deadline" {
				l.now = l.now.Add(2 * time.Hour)
				l.sessions["ops"], e = l.db.NewSession(ctx, l.scope, "https://test.invalid", "ops", l.now.Add(time.Hour))
				check(t, e)
				l.call("ops", path, body, 409)
				tick()
				l.count("children WHERE ns=$1", 2)
				l.count("timers WHERE ns=$1 AND fired_at IS NULL AND NOT cancelled", 0)
				return
			}
			if mode == "cancel" {
				_, e = l.db.Action(ctx, l.scope, rand.Text(), root.ID, "cancel", "test", rev)
				check(t, e)
				l.call("ops", path, body, 409)
				l.count("children WHERE ns=$1", 2)
				return
			}
			if mode == "inconsistent" {
				l.exec("UPDATE wf.attempts SET disposition='unknown' WHERE ns=$1 AND id=$2", bad.Attempt)
				l.call("ops", path, body, 409)
				l.count("children WHERE ns=$1", 2)
				return
			}
			var deadline time.Time
			check(t, l.admin.QueryRow(ctx, "SELECT due_at FROM wf.timers WHERE ns=$1 AND run_id=$2", l.scope.Namespace, root.ID).Scan(&deadline))
			l.now = l.now.Add(5 * time.Minute)
			creds := store.Credentials{Token: l.sessions["ops"].Token}
			key := rand.Text()
			req := store.RecoveryCommand{Action: "restart", Target: bad.Run, Revision: rev, Reason: "transient_failure", Reference: "OPS-17"}
			issue := func(key string) error { _, e := l.db.RecoverWorkflow(ctx, l.scope, creds, root.ID, key, req); return e }
			if mode == "race" {
				results := make(chan error, 2)
				for range 2 {
					go func() { results <- issue(key) }()
				}
				for range 2 {
					check(t, <-results)
				}
			} else {
				out, e := l.db.RecoverWorkflow(ctx, l.scope, creds, root.ID, key, req)
				check(t, e)
				if id, _ := out.(obj)["child"].(string); id == "" || id == bad.Run {
					t.Fatal(out)
				}
			}
			check(t, issue(key))
			req.Reference = "OPS-18"
			if issue(key) != store.ErrReused {
				t.Fatal("changed receipt")
			}
			l.call("ops", path, body, 409)
			l.count("children WHERE ns=$1 AND ordinal=1 AND generation=1", 1)
			l.count("children WHERE ns=$1 AND ordinal=0", 1)
			l.count("timers WHERE ns=$1 AND NOT restart_pending AND fired_at IS NULL AND NOT cancelled", 1)
			l.count("history WHERE ns=$1 AND event_type='CHILD_RESTART_AUTHORIZED' AND actor='ops' AND payload->>'reference'='OPS-17'", 1)
			var after time.Time
			check(t, l.admin.QueryRow(ctx, "SELECT due_at FROM wf.timers WHERE ns=$1 AND run_id=$2", l.scope.Namespace, root.ID).Scan(&after))
			if !after.Equal(deadline) {
				t.Fatal("extended restart deadline")
			}
			if e = l.db.Apply(ctx, p, rand.Text(), bad); e != store.ErrStale {
				t.Fatal(e)
			}
			p, replacement := l.claimEcho("two")
			if replacement.Run == bad.Run {
				t.Fatal("overwrote failed run")
			}
			if mode == "exhaust" {
				replacement.Status = "failure"
				replacement.Payload = obj{}
			}
			check(t, l.db.Apply(ctx, p, rand.Text(), replacement))
			tick()
			if mode == "exhaust" {
				l.count("runs WHERE ns=$1 AND state='INCIDENT'", 3)
				l.count("children WHERE ns=$1", 3)
				return
			}
			p, last := l.claimEcho("three")
			check(t, l.db.Apply(ctx, p, rand.Text(), last))
			tick()
			final, e := l.db.Get(ctx, l.scope, root.ID)
			check(t, e)
			if final.Status != "COMPLETED" {
				t.Fatal(final)
			}
			l.count("children WHERE ns=$1", 4)
			l.count("runs WHERE ns=$1 AND state='INCIDENT'", 1)
			l.count("outputs WHERE ns=$1", 3)
		})
	}
}

func TestRecoveryWaiver(t *testing.T) {
	for _, outcome := range []string{"unknown", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			l := operatorLab(t)
			ctx := t.Context()
			forward, e := l.publishChild(immediateChild)
			check(t, e)
			undo, e := l.publishChild(undoChild)
			check(t, e)
			flow := fmt.Sprintf(`- {id: first, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: one}, compensate: "release:%[2]s"}, edges: {ok: second}}
- {id: second, kind: call, deadline: 1h, uses: "release:%[1]s", bind: {input: {text: two}, compensate: "release:%[2]s"}, edges: {ok: finish}}
- {id: finish, kind: end, outcome: REJECTED, edges: {}}
`, forward.Digest, undo.Digest)
			r := l.startFlow(flow, obj{})
			tick := func() { check(t, l.db.Tick(ctx, l.scope)) }
			tick()
			tick()
			tick()
			p, f := l.claimEcho("two")
			f.Status = outcome
			f.Payload = obj{}
			check(t, l.db.Apply(ctx, p, rand.Text(), f))
			tick()
			path := "registry/runs/" + r.ID + "/recovery"
			status := obj{"action": "status"}
			l.exec("UPDATE wf.member SET role='workflow-operator',revision=revision+1 WHERE ns=$1 AND actor='bob'")
			s, e := l.db.NewSession(ctx, l.scope, "https://test.invalid", "bob", l.now.Add(time.Hour))
			check(t, e)
			l.sessions["bob"] = s
			l.call("bob", path, status, 403)
			var previous any
			for i := 1; i >= 0; i-- {
				got := l.call("ops", path, status, 200)
				if got["waiverTarget"] == nil || got["waiverTarget"] == previous || got["status"] != "INCIDENT" {
					t.Fatal(got)
				}
				previous = got["waiverTarget"]
				body := obj{"action": "waive", "target": "wrong", "revision": got["revision"], "reason": "manual_reconciliation", "reference": "OPS-42"}
				l.call("ops", path, body, 409)
				body["target"] = previous
				receipt := l.call("ops", path, body, 200)
				if receipt["remaining"] != float64(i) || receipt["status"] != "INCIDENT" {
					t.Fatal(receipt)
				}
				l.call("ops", path, body, 409)
				tick()
			}
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_WAIVED' AND actor='ops'", 2)
			l.count("history WHERE ns=$1 AND event_type='COMPENSATION_COMPLETED'", 0)
			l.count("attempts WHERE ns=$1 AND disposition='"+outcome+"'", 1)
			l.count("outbox WHERE ns=$1 AND subject LIKE 'cmd.%'", 1)
			l.exec("UPDATE wf.member SET active=false WHERE ns=$1 AND actor='ops'")
			l.call("ops", path, status, 401)
		})
	}
}

func TestRecoveryCall(t *testing.T) {
	l := operatorLab(t)
	ctx := t.Context()
	leaf, e := l.publishChild(undoChild)
	check(t, e)
	flow := strings.Replace(callRelease(leaf.Digest), "input: $input", "input: $input, restarts: 2", 1)
	root := l.startFlow(flow, obj{"text": "sample"})
	path := "registry/runs/" + root.ID + "/recovery"
	for gen := 1; gen <= 2; gen++ {
		p, bad := l.claimEcho("sample")
		bad.Status = "failure"
		bad.Payload = obj{}
		check(t, l.db.Apply(ctx, p, rand.Text(), bad))
		check(t, l.db.Tick(ctx, l.scope))
		status := l.call("ops", path, obj{"action": "status"}, 200)
		body := obj{"action": "restart", "revision": status["revision"], "target": bad.Run, "reference": "OPS-10", "reason": "transient_failure"}
		result := l.call("ops", path, body, 200)
		if result["child"] == bad.Run || result["child"] == nil {
			t.Fatal("old child returned")
		}
	}
	p, last := l.claimEcho("sample")
	check(t, l.db.Apply(ctx, p, rand.Text(), last))
	check(t, l.db.Tick(ctx, l.scope))
	got, e := l.db.Get(ctx, l.scope, root.ID)
	check(t, e)
	if got.Status != "COMPLETED" {
		t.Fatal(got)
	}
	l.count("children WHERE ns=$1 AND ordinal=0", 3)
	l.count("children WHERE ns=$1 AND ordinal=0 AND generation=2", 1)
	l.count("history WHERE ns=$1 AND event_type='CHILD_RESTARTED'", 2)
}

func TestRecoveryAdmission(t *testing.T) {
	l := accessLab(t)
	leaf, e := l.publishChild(undoChild)
	check(t, e)
	call := strings.Replace(callRelease(leaf.Digest), "input: $input", "input: $input, restarts: 1", 1)
	for _, value := range []string{"0", "4", "1.5", "false"} {
		if _, e = l.publishChild(strings.Replace(call, "restarts: 1", "restarts: "+value, 1)); e == nil {
			t.Fatal(value)
		}
	}
	l.db.WorkflowRecovery = false
	if _, e = l.publishChild(call); e != store.ErrDenied {
		t.Fatal("published without a recovery operator", e)
	}
	l.db.WorkflowRecovery = true
	child, e := l.publishChild(call)
	check(t, e)
	l.db.WorkflowRecovery = false
	if _, e = l.db.Start(t.Context(), l.scope, rand.Text(), child.ID, rand.Text(), obj{"text": "no"}); e != store.ErrDenied {
		t.Fatal("started without a recovery operator", e)
	}
	l.db.WorkflowRecovery = true
	for _, invalid := range []string{callRelease(child.Digest), strings.Replace(call, leaf.Digest, child.Digest, 1), strings.Replace(windowFlow(leaf.Digest), "limit: 128", "limit: 256, restarts: 2", 1)} {
		if _, e = l.publishChild(invalid); e == nil {
			t.Fatal(invalid)
		}
	}
}

func TestRecoveryBackoff(t *testing.T) {
	l := accessLab(t)
	ctx := t.Context()
	leaf, e := l.publishChild(immediateChild)
	check(t, e)
	flow := windowFlow(leaf.Digest)
	input := obj{"items": []any{obj{"text": "ok"}}}
	for range 32 {
		l.startFlow(flow, input)
	}
	l.exec("UPDATE wf.runs SET snapshot='false' WHERE ns=$1 AND state='WAITING'")
	l.now = l.now.Add(time.Minute)
	good := l.startFlow(flow, input)
	stats, e := l.db.Drain(ctx, l.scope, 32)
	if e == nil || stats.Timers != 0 {
		t.Fatal(stats, e)
	}
	l.count("sweep_retry WHERE ns=$1 AND lane='timer' AND failures=1", 32)
	l.restartScheduler()
	final, e := l.db.Get(ctx, l.scope, good.ID)
	check(t, e)
	if final.Status != "COMPLETED" {
		t.Fatal(final)
	}
	l.now = l.now.Add(time.Second)
	if e = l.db.Tick(ctx, l.scope); e == nil {
		t.Fatal("missing retry")
	}
	l.count("sweep_retry WHERE ns=$1 AND failures=2 AND lane='timer'", 1)
}

func TestRecoveryLeaseLane(t *testing.T) {
	l := accessLab(t)
	for _, name := range []string{"bad", "ok"} {
		r := l.startFlow(undoChild, obj{"text": name})
		_, f := l.claimEcho(name)
		l.exec("UPDATE wf.attempts SET expires_at=clock_timestamp()-interval '1 minute' WHERE ns=$1 AND id=$2", f.Attempt)
		if name == "bad" {
			l.exec("UPDATE wf.runs SET snapshot='false' WHERE ns=$1 AND id=$2", r.ID)
			l.exec("UPDATE wf.tasks SET due_at=clock_timestamp()-interval '2 minutes' WHERE ns=$1 AND id=$2", f.Task)
		} else {
			l.exec("UPDATE wf.tasks SET due_at=clock_timestamp()-interval '1 minute' WHERE ns=$1 AND id=$2", f.Task)
		}
	}
	stats, e := l.db.Drain(t.Context(), l.scope, 3)
	if e == nil || stats.Expired != 1 {
		t.Fatal(stats, e)
	}
	l.count("sweep_retry WHERE ns=$1 AND lane='lease' AND failures=1", 1)
	l.count("attempts WHERE ns=$1 AND disposition='EXPIRED'", 1)
	check(t, l.db.Expire(t.Context(), l.scope))
}
