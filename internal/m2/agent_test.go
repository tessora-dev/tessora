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
func (l *lab) modelSession(a preparation) {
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
		}, shape}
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
}
