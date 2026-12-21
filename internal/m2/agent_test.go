package m2

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"example.com/tessora/internal/native"
)

type localModel struct {
	sends, lookups   int
	result           modelReply
	ready, malicious bool
}

func (m *localModel) infer(_ context.Context, r modelRequest) (modelReply, error) {
	m.sends++
	answer := obj{"status": "complete"}
	if m.malicious {
		answer = obj{"permissions": []string{"mail.send"}, "publish": true, "tool": "mail"}
	}
	m.result = modelReply{r.Operation, r.Build, native.Digest(r), h(r.Operation), amount{70, 95, 1}, answer}
	if !m.ready {
		return modelReply{}, context.DeadlineExceeded
	}
	return m.result, nil
}
func (m *localModel) lookup(_ context.Context, op string) (modelReply, error) {
	m.lookups++
	if op != m.result.Operation || !m.ready {
		return modelReply{}, unknownUsage
	}
	return m.result, nil
}
func TestQuotes(t *testing.T) {
	at := time.Unix(1, 0)
	q := quote{amount{70, 95, 1}, amount{200, 200, 1}, h("price"), at.Add(time.Minute)}
	low, high, e := q.estimate(at, 1, 3)
	check(t, e)
	if low != (amount{210, 285, 3}) || high != (amount{600, 600, 3}) {
		t.Fatal(low, high)
	}
	for _, n := range []int64{0, -1, 1 << 60} {
		if _, _, e = q.estimate(at, 1, n); e == nil {
			t.Fatal("unsafe estimate")
		}
	}
	if _, _, e = q.estimate(q.Expires, 1, 1); e == nil {
		t.Fatal("expired price")
	}
}
func (l *lab) modelSession(a, limits preparation, p planner) {
	t, ctx := l.t, l.ctx
	var shape obj
	check(t, json.Unmarshal(l.f["fixtures/tool-output-shape.json"], &shape))
	agent := h("agent")
	session := "model" + a.Run
	check(t, l.sql("agent", `insert into sessions values('company','demo',$1,$2,'inference',1,$3,$4,1,1,1,null,'READY')`, session, a.Case, agent, a.Budget))
	var now time.Time
	check(t, l.admin.QueryRow(ctx, "select clock_timestamp()").Scan(&now))
	q := quote{amount{70, 95, 1}, amount{100, 145, 1}, h("price"), now.UTC().Add(time.Minute)}
	req := modelRequest{"", h("build"), h("prompt"), h("reviewed"), []string{h("selected")}, q}
	c := charge{Actor: a.Owner, Goal: h("goal"), Run: a.Run, Route: "model", Node: "inference", Ordinal: 1, Generation: 1, ScopeVersion: 1, PolicyVersion: 1, Deployment: 1, Policy: a.Policy, Environment: a.Environment}
	u := turn{a.Case, session, agent, a.Budget, 1, req, c}
	model := &localModel{}
	ctl := controller{l.client("agent"), l.client("metering"), model,
		func(v turn, _ time.Time) bool {
			return v.Request.Closure == req.Closure && v.Request.Build == req.Build && native.Digest(v.Request.Context) == native.Digest(req.Context) && v.Request.Quote.Price == q.Price
		},
		func(_ modelRequest, r modelReply) bool { return r.Receipt == h(r.Operation) },
		func(b charge, path []leg, _ time.Time) bool {
			return b.Model && b.Actor == a.Owner && path[len(path)-1].Proof == native.Digest(a)
		}, func(b charge, path []leg, head accountingHead, at time.Time) bool {
			return head == (accountingHead{1, 1, "ACTIVE", true}) && !at.IsZero() && b.Actor == a.Owner && path[len(path)-1].ID == a.Budget &&
				((b.Phase == "settle" && b.Evidence == h(b.op())) || (b.Phase == "release" && b.Node == "expiry"))
		}, shape}
	l.modelLimits(limits, ctl, u)
	l.heldAuthority(p, a.intent, ctl, u)
	checkResult := func(held, used int64, state string) {
		t.Helper()
		var tokens, spent int64
		check(t, l.run("metering", func(tx *transaction) error {
			return tx.row("select held_tokens,used_tokens from budgets where id=$1", a.Budget).Scan(&tokens, &spent)
		}))
		var current string
		check(t, l.run("agent", func(tx *transaction) error {
			return tx.row("select state from sessions where id=$1", session).Scan(&current)
		}))
		if held != tokens || used != spent || current != state {
			t.Fatal("session balances", tokens, spent, current)
		}
	}
	if e := ctl.run(ctx, u); e != unknownUsage {
		t.Fatal("unknown", e)
	}
	checkResult(100, 0, "WAITING")
	ctl.agent = l.client("agent")
	ctl.meter = l.client("metering")
	changed := u
	changed.Request.Closure = h("substitution")
	if e := ctl.run(ctx, changed); e != conflict {
		t.Fatal(e)
	}
	if e := ctl.run(ctx, u); e != unknownUsage {
		t.Fatal(e)
	}
	checkResult(100, 0, "WAITING")
	expected := native.Digest([]string{native.Digest([]any{"company", "demo", a.Case, session, 1, agent}), "model"})
	if model.sends != 1 || model.lookups != 1 || model.result.Operation != expected {
		t.Fatal("reissued call")
	}
	model.ready = true
	check(t, ctl.run(ctx, u))
	checkResult(0, 70, "COMPLETED")
	if model.sends != 1 || model.lookups != 2 {
		t.Fatal("blind retry")
	}
	t.Log("C432 unknown retained 100 tokens, original operation", expected, "one send and two lookups, checkpoint settled once")
	// A new isolated session has no publisher or tool port.
	session = "other" + a.Run
	check(t, l.sql("agent", `insert into sessions values('company','demo',$1,$2,'other',1,$3,$4,1,1,1,null,'READY')`, session, a.Case, agent, a.Budget))
	u.Session = session
	changed = u
	changed.Request.Context = []string{h("private")}
	if e := ctl.run(ctx, changed); e != denied {
		t.Fatal("context widened", e)
	}
	model.malicious = true
	if e := ctl.run(ctx, u); e != blockedProposal {
		t.Fatal("model authority", e)
	}
	if e := ctl.run(ctx, u); e != denied {
		t.Fatal("blocked replay", e)
	}
	checkResult(0, 140, "BLOCKED")
	if model.sends != 2 {
		t.Fatal("unexpected extra call")
	}
	t.Log("C433 substituted context refused, model permission and publication proposal blocked, no tool call")

	start := func(node string) {
		session = node + a.Run
		check(t, l.sql("agent", `insert into sessions values('company','demo',$1,$2,$3,1,$4,$5,1,1,1,null,'READY')`, session, a.Case, node, agent, a.Budget))
		u.Session, u.Charge.Node = session, node
		model = &localModel{}
		ctl.model = model
	}
	// Hold the dispatch recheck until the database clock crosses expiry.
	start("expiry")
	u.Request.Quote.Estimated = amount{10, 10, 1}
	u.Request.Quote.Maximum = u.Request.Quote.Estimated
	check(t, l.admin.QueryRow(ctx, "select clock_timestamp()+interval '1 second'").Scan(&u.Request.Quote.Expires))
	original := ctl.authorize
	checks := 0
	ctl.authorize = func(b charge, path []leg, at time.Time) bool {
		if b.Phase == "reserve" {
			checks++
			if checks == 2 {
				_, e := l.admin.Exec(ctx, "select pg_sleep(greatest(0,extract(epoch from $1::timestamptz-clock_timestamp())))", u.Request.Quote.Expires)
				check(t, e)
			}
		}
		return original(b, path, at)
	}
	if e := ctl.run(ctx, u); e != denied || model.sends != 0 || checks != 2 {
		t.Fatalf("expired after reservation: %v sends=%d checks=%d", e, model.sends, checks)
	}
	checkResult(0, 140, "BLOCKED")
	check(t, l.run("agent", func(tx *transaction) error {
		var status string
		if e := tx.row("select state from turns where session_id=$1", session).Scan(&status); e != nil {
			return e
		}
		if status != "RELEASED" {
			t.Fatal(status)
		}
		return nil
	}))
	if e := ctl.run(ctx, u); e != denied || model.sends != 0 {
		t.Fatal("expired replay", e)
	}
	ctl.authorize = original
	u.Request.Quote = q
	u.Request.Quote.Maximum.Tokens = 75
	for index, node := range []string{"rotate", "drain"} {
		start(node)
		var reserved charge
		ctl.authorize = func(b charge, path []leg, at time.Time) bool {
			reserved = b
			return original(b, path, at)
		}
		if e := ctl.run(ctx, u); e != unknownUsage {
			t.Fatal(node, "first send", e)
		}
		if node == "rotate" {
			check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,2,false,'owner','revoked')`, a.Policy))
		} else {
			check(t, l.sql("registry", `insert into scope_directory values('company','demo',2,'DRAINING',0)`))
		}
		model.ready = true
		ctl.agent, ctl.meter = l.client("agent"), l.client("metering")
		ctl.reconcile = nil
		if e := ctl.run(ctx, u); e != denied {
			t.Fatal(node, "unauthorized disposition", e)
		}
		checkResult(75, 140+int64(index)*70, "WAITING")
		want := []accountingHead{{1, 2, "ACTIVE", false}, {2, 3, "DRAINING", true}}[index]
		ctl.reconcile = func(b charge, path []leg, head accountingHead, at time.Time) bool {
			return original(b, path, at) && head == want && b.Phase == "settle" && b.Evidence == model.result.Receipt && b.Units == model.result.Actual
		}
		if e := ctl.run(ctx, u); e != blockedProposal {
			t.Fatalf("%s verified disposition: %v", node, e)
		}
		if e := ctl.run(ctx, u); e != denied {
			t.Fatal("terminal replay", e)
		}
		if model.sends != 1 || model.lookups != 2 {
			t.Fatal("dispatch count", node, model.sends, model.lookups)
		}
		check(t, l.run("metering", func(tx *transaction) error {
			// Simulate a lost accounting reply. Replay requires current
			// disposition authority even after the debit has committed.
			settled := reserved
			settled.Phase, settled.Evidence, settled.Units = "settle", model.result.Receipt, model.result.Actual
			if e := tx.postAuthorized(settled, nil, reserved, nil); e != denied {
				t.Fatal("unauthorized accounting replay", e)
			}
			forged := reserved
			forged.Evidence = h("substitution")
			if e := tx.postAuthorized(settled, nil, forged, ctl.reconcile); e != denied {
				t.Fatal("changed reservation", e)
			}
			if e := tx.postAuthorized(settled, nil, reserved, ctl.reconcile); e != nil {
				return e
			}
			var legs int
			if e := tx.row(`select count(*) from postings where op=$1 and phase='settle' and tokens=70 and cost=95 and calls=1 and evidence=$2`, model.result.Operation, model.result.Receipt).Scan(&legs); e != nil {
				return e
			}
			if legs != 2 {
				t.Fatal(node, "settled legs", legs)
			}
			return nil
		}))
		checkResult(0, 210+int64(index)*70, "BLOCKED")
		start(node + "stopped")
		if e := ctl.run(ctx, u); e != denied || model.sends != 0 {
			t.Fatal("revoked admission", node, e)
		}
		if node == "rotate" {
			check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,3,true,'owner','renewed')`, a.Policy))
			u.Charge.PolicyVersion = 3
		}
	}
	t.Log("expired hold released without dispatch, revoked and draining turns settled once on both legs with output blocked")
}

func (l *lab) trialTurn(a preparation, ctl controller, u turn, node string) (controller, turn, *localModel) {
	t := l.t
	u.Session, u.Case, u.Budget = node+a.Run, a.Case, a.Budget
	u.Charge.Run, u.Charge.Node, u.Charge.Route = a.Run, node, node
	u.Request.Quote.Estimated = amount{5, 5, 1}
	u.Request.Quote.Maximum = amount{10, 20, 1}
	check(t, l.sql("agent", `insert into sessions values('company','demo',$1,$2,$3,1,$4,$5,1,1,1,null,'READY')`, u.Session, a.Case, node, u.Agent, a.Budget))
	m := &localModel{}
	ctl.model = m
	ctl.authorize = func(b charge, path []leg, _ time.Time) bool {
		return b.Model && b.Actor == a.Owner && path[len(path)-1].Proof == native.Digest(a)
	}
	ctl.reconcile = func(b charge, path []leg, head accountingHead, at time.Time) bool {
		return ctl.authorize(b, path, at) && head.Enabled && (((b.Phase == "settle" || b.Phase == "quarantine") && b.Evidence == h(b.op()) && b.Units == m.result.Actual) || b.Phase == "release")
	}
	return ctl, u, m
}

func (l *lab) modelLimits(a preparation, base controller, trial turn) {
	t, ctx := l.t, l.ctx
	for _, tc := range []struct {
		name  string
		units amount
		over  bool
	}{
		{"tokmax", amount{10, 15, 1}, false}, {"costmax", amount{7, 20, 1}, false},
		{"tokover", amount{11, 15, 1}, true}, {"costover", amount{7, 21, 1}, true},
	} {
		ctl, u, m := l.trialTurn(a, base, trial, tc.name)
		if e := ctl.run(ctx, u); e != unknownUsage {
			t.Fatal(tc.name, e)
		}
		m.result.Actual, m.ready = tc.units, true
		if tc.over {
			// Check the installed projection trigger before the separate
			// liability fence can also reject an ordinary settlement.
			expect(t, l.sql("metering", `insert into postings
			 select tenant,ns,id,$2,'settle',version+1,$3,$4,1,$5 from budgets where id=$1`,
				a.Budget, m.result.Operation, tc.units.Tokens, tc.units.MicroUSD, m.result.Receipt), "23514")
			grant := ctl.reconcile
			ctl.reconcile = nil
			if err := ctl.run(ctx, u); err != denied {
				t.Fatal("missing quarantine authority", err)
			}
			ctl.reconcile = grant
		}
		err := ctl.run(ctx, u)
		ctl.agent, ctl.meter = l.client("agent"), l.client("metering")
		retry := ctl.run(ctx, u)
		var reserved, posted, quarantined, events int
		check(t, l.run("metering", func(tx *transaction) error {
			return tx.row(`select
			 (select count(*) from postings where op=$1 and phase='reserve'),
			 (select count(*) from postings where op=$1 and phase<>'reserve'),
			 (select count(*) from budget_liabilities where op=$1 and actual_tokens=$2 and actual_cost=$3 and held_tokens=10 and held_cost=20 and evidence=$4),
			 (select count(*) from liability_events e join budget_liabilities b using(tenant,ns,id) where b.op=$1 and e.state='QUARANTINED')`, m.result.Operation, tc.units.Tokens, tc.units.MicroUSD, m.result.Receipt).Scan(&reserved, &posted, &quarantined, &events)
		}))
		var state string
		var checkpoint bool
		check(t, l.run("agent", func(tx *transaction) error {
			return tx.row("select state,checkpoint is not null from sessions where id=$1", u.Session).Scan(&state, &checkpoint)
		}))
		t.Logf("F2 %s first=%v retry=%v sends=%d lookups=%d reserved=%d posted=%d liabilities=%d events=%d state=%s checkpoint=%t", tc.name, err, retry, m.sends, m.lookups, reserved, posted, quarantined, events, state, checkpoint)
		wantLookups := 1
		if tc.over {
			wantLookups++
		}
		if reserved != 2 || retry != denied || m.sends != 1 || m.lookups != wantLookups {
			t.Error(tc.name, "duplicate or missing action")
		}
		if tc.over {
			if err != usageQuarantined || posted != 0 || quarantined != 1 || events != 1 || state != "BLOCKED" || checkpoint {
				t.Error(tc.name, "unsafe disposition")
			}
		} else if err != nil || posted != 2 || quarantined+events != 0 || state != "COMPLETED" || !checkpoint {
			t.Error(tc.name, "exact maximum refused")
		}
	}
}

func (l *lab) heldAuthority(p planner, initial intent, base controller, trial turn) {
	t, ctx := l.t, l.ctx
	for _, name := range []string{"revokedrun", "closedperiod", "orphan"} {
		i := initial
		i.Run, i.Activation = name, h(name)
		if name == "closedperiod" {
			i.Upstream = "shortwindow"
			check(t, l.admin.QueryRow(ctx, "select clock_timestamp()+interval '3 seconds'").Scan(&i.PeriodEnd))
			i.PeriodEnd = i.PeriodEnd.UTC()
			check(t, l.sql("funding", `insert into budgets values('company','demo',$1,null,1,10000,24000,100,0,0,0,0,0,0,$2,null,'namespace','demo',null,'short',now()-interval '1 minute',$3)`, i.Upstream, i.ParentProfile, i.PeriodEnd))
			check(t, l.sql("funding", `insert into funding_entries values('company','demo',$1,'fund','owner',$2,10000,24000,100)`, i.Upstream, h("shortfund")))
		}
		a, e := p.prepare(ctx, i)
		check(t, e)
		proof := native.Digest(a)
		check(t, p.admit(ctx, i, func(preparation, time.Time) (string, error) { return proof, nil }))
		ctl, u, m := l.trialTurn(a, base, trial, name)
		ctl.meter = l.client("metering")
		if name == "orphan" {
			ctl.agent = l.client("agent")
		}
		var op string
		ctl.authorize = func(b charge, path []leg, at time.Time) bool {
			op = b.op()
			if name == "orphan" && b.Phase == "reserve" {
				// Lose the outer transaction while metering still commits.
				check(t, ctl.agent.db.Close(ctx))
			}
			return b.Actor == a.Owner && path[len(path)-1].Proof == proof
		}
		n := 0
		ctl.live = func(v turn, at time.Time) bool {
			n++
			// A real connection loss after TurnReserved must remain retryable.
			if n == 2 {
				check(t, ctl.meter.db.Close(ctx))
			}
			return base.live(v, at)
		}
		if err := ctl.run(ctx, u); err == nil || err == denied || (name != "orphan" && n != 2) || m.sends != 0 {
			t.Fatal(name, "meter outage", err, n)
		}
		verify := func(want string, legs, held, dispositions int) {
			var status string
			check(t, l.run("agent", func(tx *transaction) error {
				return tx.row("select coalesce((select state from turns where session_id=$1),'ABSENT')", u.Session).Scan(&status)
			}))
			var releases, holds, receipts int
			check(t, l.run("metering", func(tx *transaction) error {
				return tx.row(`select (select count(*) from postings where op=$1 and phase='release'),
				 (select held_tokens from budgets where id=$2),
				 (select count(*) from receipts where target=$1 and operation='release')`, op, a.Budget).Scan(&releases, &holds, &receipts)
			}))
			t.Logf("F1 %s turn=%s releases=%d held=%d receipts=%d sends=%d", name, status, releases, holds, receipts, m.sends)
			if status != want || releases != legs || receipts != dispositions || holds != held || m.sends+m.lookups != 0 {
				t.Error(name, "unexpected disposition")
			}
		}
		if name == "orphan" {
			verify("ABSENT", 0, 10, 0)
			ctl.agent = l.client("agent")
			ctl.live = func(turn, time.Time) bool { return false }
			reconcile := ctl.reconcile
			ctl.reconcile = func(charge, []leg, accountingHead, time.Time) bool { return false }
			if err := ctl.run(ctx, u); err != releaseDenied {
				t.Fatal("expected refused release", err)
			}
			verify("ABSENT", 0, 10, 0)
			ctl.reconcile = reconcile
			for range 2 {
				if err := ctl.run(ctx, u); err != denied {
					t.Fatal("orphan retry", err)
				}
				verify("ABSENT", 2, 0, 1)
			}
			continue
		}
		verify("HELD", 0, 10, 0)
		if name == "revokedrun" {
			check(t, l.run("planner", func(tx *transaction) error {
				if e := tx.lock(false, "m2.scope.barrier"); e != nil {
					return e
				}
				return tx.exec(`insert into tessora_dynamic.revocations(tenant,ns,admission,evidence) values('company','demo',$1,$2)`, proof, h(name))
			}))
		} else {
			_, e = l.admin.Exec(ctx, "select pg_sleep(greatest(0,extract(epoch from $1::timestamptz-clock_timestamp())))", i.PeriodEnd)
			check(t, e)
		}
		for range 2 {
			ctl.meter, ctl.agent = l.client("metering"), l.client("agent")
			if err := ctl.run(ctx, u); err != denied {
				t.Errorf("F1 %s dispatch after restart %v", name, err)
			}
			verify("RELEASED", 2, 0, 1)
		}
	}
}
