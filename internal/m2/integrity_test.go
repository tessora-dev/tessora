package m2

import (
	"context"
	"encoding/json"
	"time"

	"example.com/tessora/internal/native"
)

func h(s string) string { return native.Digest(s) }

// SQL fixtures identify synthetic rows only. No runtime signing or provider calls.
func (l *lab) seed() {
	t := l.t
	check(t, l.sql("registry", `insert into releases values('company','demo',$1,'host','author','publisher','{}','PUBLISHED')`, h("host")))
	check(t, l.sql("planner", `insert into tessora_dynamic.records values('company','demo',$1,'plan',$1)`, h("plan")))
	check(t, l.sql("planner", `insert into tessora_dynamic.plans values('company','demo','plan',1,$1,null,'author','bob')`, h("plan")))
	var cap struct{ Profile, Boundary, Upstream, Effective amount }
	check(t, json.Unmarshal(l.f["engineering/fixtures/ceiling.json"], &cap))
	root := minimum(cap.Profile, cap.Boundary, cap.Upstream)
	if root != cap.Effective {
		t.Fatal(root)
	}
	for i, id := range []string{"namespace", "root", "left", "right"} {
		kind := "case"
		var parent, parentProfile, caseID, delegation, admission, activation any
		a := root
		if i == 0 {
			kind = "namespace"
			a = cap.Upstream
		} else {
			caseID = id
			check(t, l.sql("case", `insert into cases values('company','demo',$1::text,$1::text,null,'bob',$2,1,1,'OPEN',0,null,'{}')`, id, h("host")))
			check(t, l.sql("planner", `insert into tessora_dynamic.records values('company','demo',$1,'run',$1)`, h(id)))
			parent = "namespace"
			if i > 1 {
				parent = "root"
				delegation = h("delegation" + id)
				admission = h("admitroot")
				activation = h("allocation" + id)
				a = minimum(a, amount{200, 400, 4})
				edge := `insert into tessora_dynamic.accepted_edges values('company','demo',$1,$2,$3,'demo',$4,$5)`
				args := []any{admission, activation, delegation, h("attestation" + id), h("plan")}
				expect(t, l.sql("planner", edge, args...), "23503")
				check(t, l.sql("planner", `insert into tessora_dynamic.allocations values('company','demo','root',$1,$2,$3,$4,$5,$6,$7)`, activation, i-1, admission, h("bound"+id), h("receipt"+id), delegation, h("plan")))
				check(t, l.sql("planner", edge, args...))
			}
			parentProfile = h("profile" + parent.(string))
			check(t, l.sql("planner", `insert into tessora_dynamic.preparations values('company','demo',$1,$1,'bob',$2,$3,$4,$5,$6,$7,$8,$9)`, id, h("bound"+id), h("profile"+id), parent, delegation, a.Tokens, a.MicroUSD, a.Calls, h("proof"+id)))
		}
		check(t, l.sql("funding", `insert into budgets values('company','demo',$1,$2,1,$3,$4,$5,0,0,0,0,0,0,$6,$7,$8,$1,$9,'period',date_trunc('day',now())-interval '1 day',date_trunc('day',now())+interval '2 days')`, id, parent, a.Tokens, a.MicroUSD, a.Calls, h("profile"+id), parentProfile, kind, caseID))
		if i == 0 {
			check(t, l.sql("funding", `insert into funding_entries values('company','demo','namespace','fund','owner',$1,$2,$3,$4)`, h("funding"), a.Tokens, a.MicroUSD, a.Calls))
			continue
		}
		run := func(gen int) error {
			return l.sql("planner", `insert into tessora_dynamic.runs values('company','demo',$1,$2,$3,$4,$5,$6,$1,$7,$1,$8,$9,$10,$11,'root',$12,'bob','personal')`, id, h(id), h("plan"), h("bound"+id), h("admit"+id), h("act"+id), h("host"), h("profile"+id), admission, delegation, activation, gen)
		}
		expect(t, run(7), "23514")
		check(t, run(1))
		expect(t, run(1), "23505")
	}
	t.Log("C401–403 matching allocation only, generation 7 refused, orphan edge refused")
}

// Observe the actual waiter and blocker before deciding the first transaction.
func (l *lab) contend(role string, rollback bool, first, second func(*transaction) error) error {
	t := l.t
	ctx, cancel := context.WithTimeout(l.ctx, 6*time.Second)
	defer cancel()
	a, b := l.clients[role], l.client(role)
	tx, e := a.begin(ctx)
	check(t, e)
	defer tx.Rollback(context.Background())
	check(t, first(tx))
	done := make(chan error, 1)
	go func() { done <- b.with(ctx, second) }()
	winner, waiter := int32(a.db.PgConn().PID()), int32(b.db.PgConn().PID())
	for {
		var blocked bool
		check(t, l.admin.QueryRow(ctx, `select $1::integer=any(pg_blocking_pids($2))`, winner, waiter).Scan(&blocked))
		if blocked {
			break
		}
		select {
		case e := <-done:
			t.Fatalf("unblocked contender %v", e)
		case <-time.After(time.Millisecond * 5):
		}
	}
	t.Logf("%s pg_blocking_pids(%d) includes %d rollback=%t", role, waiter, winner, rollback)
	if rollback {
		check(t, tx.Rollback(ctx))
	} else {
		check(t, tx.Commit(ctx))
	}
	return <-done
}
func (l *lab) integrity() {
	t := l.t
	schedule := `insert into tessora_dynamic.schedules values('company','demo','timer',$1,$2,'svc',$3,3600,now()-interval '61 min',now()+interval '2 hours',3)`
	expect(t, l.sql("scheduler", schedule, h("plan"), "alice", h("mandate")), "23503")
	check(t, l.sql("scheduler", schedule, h("plan"), "bob", h("mandate")))
	event := `insert into tessora_dynamic.schedule_events values('company','demo','timer',$1,$2,$3)`
	check(t, l.sql("scheduler", event, 1, "ACTIVE", h("start")))
	tick := `insert into tessora_dynamic.ticks select tenant,ns,id,1,starts+$1*interval '1 hour',$2 from tessora_dynamic.schedules where id='timer'`
	expect(t, l.sql("scheduler", tick, 0, h("stale")), "23514")
	current := func(tx *transaction) error { return tx.exec(tick, 1, h("current")) }
	expect(t, l.contend("scheduler", false, current, current), "23505")
	check(t, l.sql("scheduler", event, 2, "SUSPENDED", h("stop")))
	expect(t, l.sql("scheduler", event, 3, "PAUSED", h("pause")), "23514")
	check(t, l.sql("catalog", `insert into tessora_registry.records values('company','demo',$1,'bundle',$1)`, h("bundle")))
	expect(t, l.sql("catalog", `insert into tessora_registry.triage values('company','demo',$1,'REVIEWED',$2)`, h("bundle"), h("review")), "23514")
	e := l.run("metering", func(tx *transaction) error {
		for _, id := range []string{"namespace", "root"} {
			check(t, tx.exec(`insert into postings values('company','demo',$1,$2,'reserve',2,100,145,1,$3)`, id, h("unlinked"), h("estimate")))
		}
		return nil
	})
	expect(t, e, "23514")
	t.Log("C404–409 stale tick, suspended pause, foreign owner, triage, unlinked commit refused, one current tick")
}
