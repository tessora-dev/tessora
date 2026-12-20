package m2

import (
	"encoding/json"
	"time"
)

func (l *lab) human() {
	t := l.t
	var rules []rule
	check(t, json.Unmarshal(l.f["contracts/authority.json"], &rules))
	now := time.Date(2026, 12, 19, 0, 0, 21, 0, time.UTC)
	a := authority{Issuer: "issuer", Subject: "subject", Actor: "john", Principal: "human", Tenant: "company", Namespace: "demo", Member: true, Directory: 7, Scope: 1, Policy: 1, MFAActor: "john", MFAAction: "vote", MFAAt: now.Add(-300 * time.Second)}
	b := humanBoundary{tenant: a.Tenant, ns: a.Namespace, resolve: func(g gate) (authority, bool) { return a, true }, clock: func() time.Time { return now }, receiptSchema: l.f["contracts/signed-vote-receipt.schema.json"], formSchema: l.f["fixtures/form-data-shape.json"]}
	if len(rules) != 30 {
		t.Fatal("authority surface")
	}
	for _, r := range rules {
		if r.Operation == "task_command" {
			b.command = r
		}
		for _, kind := range []string{"human", "service", "worker"} {
			who := a
			who.Principal = kind
			who.Bound = true
			who.Permissions = map[string]bool{r.Permission: true}
			allowed := kind != "worker" && (r.Principal == "both" || r.Principal == kind)
			test := func(visible, want bool) {
				t.Helper()
				if r.permits(l.clients["case"], who, func() bool { return visible }) != want {
					t.Fatal(r.Operation, kind)
				}
			}
			test(true, allowed)
			test(false, false)
			who.Namespace = "foreign"
			test(true, false)
			who.Namespace = a.Namespace
			if kind == "service" {
				who.Bound = false
				test(true, false)
			}
			who.Permissions = nil
			test(true, false)
		}
	}
	a.Permissions = map[string]bool{"m2.task_command": true}
	var keys []obj
	check(t, json.Unmarshal(l.f["fixtures/public-keys.json"], &keys))
	for _, k := range keys {
		if k["kid"] == "demo-vote-receipt" {
			k["alg"] = "EdDSA"
			b.key, _ = json.Marshal(k)
		}
	}
	var task struct {
		ID, CaseID, Node, Target, Policy        string
		Revision, Generation, DirectoryRevision int64
		Due                                     time.Time
	}
	check(t, json.Unmarshal(l.f["fixtures/task.json"], &task))
	g := gate{task.CaseID, task.ID, "seat1", task.Target, task.Policy, task.Revision, task.Generation, task.DirectoryRevision}
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,1,true,'owner','initial')`, g.Policy))
	check(t, l.sql("case", `insert into cases values('company','demo',$1::text,$1::text,null,'bob',$2,1,1,'OPEN',0,null,'{}')`, g.Case, h("host")))
	check(t, l.sql("case", `insert into tasks values('company','demo',$1,$2,$3,1,1,1,$4,$5,'OPEN',$6,$7)`, g.Task, g.Case, task.Node, g.Target, g.Policy, []seat{{"john", "", g.Seat, 7}}, task.Due))
	receipt := l.f["fixtures/signed-vote-receipt.json"]
	form := l.f["fixtures/form-data.json"]
	run := func(action string, v int64) error {
		return l.run("case", func(tx *transaction) error {
			if action == "claim" {
				return tx.human(b, g, action, v, nil, nil)
			}
			return tx.human(b, g, action, v, form, receipt)
		})
	}
	refuse := func(e error) {
		t.Helper()
		if e != denied {
			t.Fatalf("expected denied, got %v", e)
		}
	}
	a.Principal = "worker"
	refuse(run("claim", 1))
	g.Task = "missing"
	refuse(run("claim", 1))
	g.Task = task.ID
	a.Principal = "human"
	check(t, run("claim", 1))
	check(t, run("claim", 1))
	a.Directory++
	refuse(run("vote", 2))
	a.Directory--
	a.MFAAt = a.MFAAt.Add(-time.Second)
	refuse(run("vote", 2))
	a.MFAAt = a.MFAAt.Add(time.Second)
	form = []byte(`{"reason":"changed","document":"` + g.Target + `"}`)
	refuse(run("vote", 2))
	form = l.f["fixtures/form-data.json"]
	var count int
	votes := func(want int) {
		check(t, l.run("case", func(tx *transaction) error {
			return tx.row("select count(*) from votes where task=$1", g.Task).Scan(&count)
		}))
		if count != want {
			t.Fatal("votes", count)
		}
	}
	receipt = nil
	refuse(run("vote", 2))
	receipt = []byte(`{"payload":{}}`)
	refuse(run("vote", 2))
	receipt = l.f["fixtures/signed-vote-receipt.json"]
	votes(0)
	check(t, run("vote", 2))
	check(t, run("vote", 2))
	votes(1)
	check(t, run("effect", 3))
	receipt = nil
	refuse(run("vote", 2))
	receipt = l.f["fixtures/signed-vote-receipt.json"]
	l.inconclusiveEffect(b, g, form)
	check(t, l.sql("registry", `insert into policy_heads values('company','demo',$1,2,false,'owner','revoked')`, g.Policy))
	refuse(run("effect", 3))
	refuse(run("vote", 2))
	votes(1)
	t.Log("C426–427 30 authority rows, worker concealment, directory rotation, MFA expiry, substituted form, signed vote replay, effect revocation")
}
