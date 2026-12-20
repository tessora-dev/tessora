package m2

import (
	"time"

	"github.com/jackc/pgx/v5"
)

func request(id string, n int64) charge {
	return charge{Actor: "bob", Route: "route", Goal: "goal", Run: id, Node: "compute", Activation: h("act" + id), Ordinal: n, Phase: "reserve", Evidence: h("estimate"), Units: amount{100, 145, 1}, Generation: 1, ScopeVersion: 1, PolicyVersion: 1, Deployment: 1, Policy: h("policy"), Environment: "test"}
}
func decision(c charge) func(*transaction) error {
	return func(tx *transaction) error {
		return tx.post(c, func(v charge, path []leg, now time.Time) bool {
			leaf := path[len(path)-1]
			return leaf.Proof == h("proof"+v.Run) && v.Activation == h("act"+v.Run) && !now.IsZero() &&
				((v.Phase == "reserve" && v.Evidence == h("estimate")) || (v.Phase == "release" && v.Evidence == h("no-send")) || (v.Phase == "settle" && v.Evidence == h("actual")))
		})
	}
}
func release(c charge) charge {
	c.Phase = "release"
	c.Units = amount{}
	c.Evidence = h("no-send")
	return c
}
func (l *lab) budget() {
	t := l.t
	check(t, l.sql("registry", `insert into scope_directory values('company','demo',1,'ACTIVE',0)`))
	check(t, l.sql("registry", `insert into deployments values('company','demo','test',1,$1,'owner','activate')`, h("host")))
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,1,true,'owner','initial')`, h("policy")))
	post := func(c charge) error { return l.run("metering", decision(c)) }
	verify := func(root, left, right int64, settled bool) {
		check(t, l.run("metering", func(tx *transaction) error {
			for id, want := range map[string]int64{"namespace": root, "root": root, "left": left, "right": right} {
				var held, used, expected amount
				check(t, tx.row("select held_tokens,held_cost,held_calls,used_tokens,used_cost,used_calls from budgets where id=$1", id).Scan(&held.Tokens, &held.MicroUSD, &held.Calls, &used.Tokens, &used.MicroUSD, &used.Calls))
				if settled && id != "right" {
					expected = amount{65, 85, 1}
				}
				if held != (amount{want, want / 100 * 145, want / 100}) || used != expected {
					t.Fatalf("%s held %+v used %+v", id, held, used)
				}
			}
			return nil
		}))
	}
	for i := int64(1); i <= 3; i++ {
		check(t, post(request("root", i)))
	}
	expect(t, post(request("root", 4)), "23514")
	verify(300, 0, 0, false)
	for i := int64(1); i <= 3; i++ {
		check(t, post(release(request("root", i))))
	}
	verify(0, 0, 0, false)
	for _, rollback := range []bool{false, true} {
		n := int64(5)
		if rollback {
			n = 8
		}
		parent, left, right, other := request("root", n), request("left", n), request("right", n), request("left", n+1)
		check(t, post(parent))
		check(t, post(left))
		err := l.contend("metering", rollback, decision(right), decision(other))
		if !rollback {
			expect(t, err, "23514")
			verify(300, 100, 100, false)
			check(t, post(release(right)))
		} else {
			check(t, err)
			verify(300, 200, 0, false)
			check(t, post(release(other)))
		}
		check(t, post(release(parent)))
		if !rollback {
			check(t, post(release(left)))
			continue
		}
		if e := post(charge{}); e != denied {
			t.Fatal(e)
		}
		bad := release(left)
		bad.Evidence = h("unknown")
		if e := post(bad); e != denied {
			t.Fatal(e)
		}
		verify(100, 100, 0, false)
		left.Phase = "settle"
		left.Units = amount{65, 85, 1}
		left.Evidence = h("actual")
		check(t, post(left))
		check(t, post(left))
		left.Units.Tokens++
		if e := post(left); e != denied {
			t.Fatal(e)
		}
		verify(0, 0, 0, true)
	}
	t.Log("C398–400 sequential 3/4, commit 300/100/100, rollback 300/200/0, settled 65/85/1 once per ancestor")
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,2,false,'owner','revoked')`, h("policy")))
	if e := post(request("right", 10)); e != pgx.ErrNoRows {
		t.Fatal(e)
	}
	verify(0, 0, 0, true)
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,3,true,'owner','renewed')`, h("policy")))
	l.overage()
}

// Bypass the service locks to isolate the database guarantee. Each writer
// obtains the current row version after the predecessor releases its lock.
func rawPosting(c charge) func(*transaction) error {
	return func(tx *transaction) error {
		if c.Phase == "reserve" {
			if err := tx.exec(`insert into tessora_dynamic.operation_links values('company','demo',$1,$2,$2,'compute',$3,$4,'reserve',$5)`, c.op(), c.Run, c.Activation, c.Ordinal, h("raw")); err != nil {
				return err
			}
		}
		path := []string{"namespace", "root"}
		if c.Run != "root" {
			path = append(path, c.Run)
		}
		for _, id := range path {
			var v int64
			if err := tx.row("select version from budgets where id=$1 for update", id).Scan(&v); err != nil {
				return err
			}
			if err := tx.exec(`insert into postings values('company','demo',$1,$2,$3,$4,$5,$6,$7,$8)`, id, c.op(), c.Phase, v+1, c.Units.Tokens, c.Units.MicroUSD, c.Units.Calls, c.Evidence); err != nil {
				return err
			}
		}
		return tx.exec("set constraints all immediate")
	}
}
func (l *lab) directRace() {
	t := l.t
	for i, rollback := range []bool{false, true} {
		n := int64(100 + i*5)
		root, left, right, other := request("root", n), request("left", n), request("right", n), request("left", n+1)
		for _, c := range []charge{root, left} {
			check(t, l.run("metering", rawPosting(c)))
		}
		err := l.contend("metering", rollback, rawPosting(right), rawPosting(other))
		winner, want := right, "300/100/100"
		if rollback {
			check(t, err)
			winner, want = other, "300/200/0"
		} else {
			expect(t, err, "23514")
		}
		check(t, l.run("metering", func(tx *transaction) error {
			var got string
			if e := tx.row(`select string_agg(held_tokens::text,'/' order by case id when 'root' then 0 when 'left' then 1 else 2 end) from budgets where scope_kind='case'`).Scan(&got); e != nil {
				return e
			}
			if got != want {
				t.Fatalf("row lock race %s expected %s", got, want)
			}
			t.Log("raw metering row locks", got)
			return nil
		}))
		for _, c := range []charge{root, left, winner} {
			check(t, l.run("metering", rawPosting(release(c))))
		}
	}
}

func (l *lab) overage() {
	t := l.t
	c := request("right", 20)
	c.PolicyVersion = 3
	check(t, l.run("metering", decision(c)))
	r := review{c.op(), c.Route, "reporter", "QUARANTINED", h("measurement"), 0, amount{70, 175, 1}}
	apply := func() error {
		return l.run("metering", func(tx *transaction) error {
			return tx.liability(r, func(v review, at time.Time) bool {
				return !at.IsZero() && v.Evidence != h("unknown")
			})
		})
	}
	check(t, apply())
	check(t, apply())
	c.Ordinal++
	if err := l.run("metering", decision(c)); err != denied {
		t.Fatal("quarantined route", err)
	}
	r.Expected++
	r.Stage = "UNDER_REVIEW"
	r.Actor = "reviewer"
	r.Evidence = h("review")
	check(t, apply())
	r.Expected++
	r.Stage = "ACCEPTED"
	r.Evidence = h("accept")
	if err := apply(); err != denied {
		t.Fatal("self adjudication", err)
	}
	r.Actor = "adjudicator"
	check(t, apply())
	r.Expected++
	r.Stage = "SETTLED"
	r.Evidence = h("accounting")
	if err := apply(); err != denied {
		t.Fatal("self settlement", err)
	}
	r.Actor = "officer"
	r.Evidence = h("unknown")
	if err := apply(); err != denied {
		t.Fatal("unknown settlement", err)
	}
	r.Evidence = h("accounting")
	check(t, apply())
	check(t, apply())
	check(t, l.run("metering", func(tx *transaction) error {
		var legs int
		check(t, tx.row(`select count(*) from postings where op=$1 and phase='settle' and tokens=70 and cost=145 and calls=1`, r.Op).Scan(&legs))
		if legs != 3 {
			t.Fatal("overage postings", legs)
		}
		return nil
	}))
	t.Log("D52 overage 70/175 against 100/145, three 70/145 legs, independent adjudication and closure, duplicate replay")
}
