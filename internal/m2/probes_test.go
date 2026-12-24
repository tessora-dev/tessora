package m2

import (
	"encoding/json"
	"strings"
)

// These direct writes deliberately bypass service validation. Only trusted
// test literals use the shorthand % for the fixture scope and # for a digest.
func (l *lab) probes() {
	l.liabilityTransitions()
	t := l.t
	var cases []struct{ Role, Table, Mutation, SQLState string }
	check(t, json.Unmarshal(l.f["acceptance/storage-probes.json"], &cases))
	expand := strings.NewReplacer("%", "'company','demo'", "#", "'"+h("sample")+"'", "@", "'"+h("host")+"'", "~", "'"+h("profilenamespace")+"'")
	seed := func(role, q string) { t.Helper(); check(t, l.sql(role, expand.Replace(q))) }
	seen := map[int]bool{}
	probe := func(n int, q string) {
		t.Helper()
		c := cases[n-1]
		if seen[n] || !strings.Contains(q, c.Table) {
			t.Fatal("probe mapping", n)
		}
		seen[n] = true
		expect(t, l.sql(strings.TrimPrefix(c.Role, "m2_"), expand.Replace(q)), c.SQLState)
		t.Logf("storage %02d %s %s %s %s", n, c.Role, c.Table, c.Mutation, c.SQLState)
	}
	seed("registry", `insert into releases values(% ,#,'other','author','publisher','{}','PUBLISHED');update releases set state='REVOKED' where id=#`)
	probe(1, `update releases set state='PUBLISHED' where id=#`)
	probe(2, `insert into deployments values(%,'test',7,@,'owner','activate')`)
	seed("case", `insert into journal values(%,'root',1,'CaseStarted',now(),'bob','root','{}',null,#)`)
	probe(3, `insert into journal values(%,'root',5,'CaseCompleted',now(),'bob','root','{}',#,@)`)
	probe(4, `insert into journal values(%,'root',2,'CaseCompleted',now(),'bob','root','{}',@,@)`)
	probe(15, `insert into journal values(%,'root',2,'TaskApproved',now(),'john','root','{}',#,@)`)
	seed("case", `insert into journal values(%,'root',2,'TaskOpened',now(),'bob','root','{}',#,@);
 insert into cases values(%,'done','done',null,'bob',@,1,1,'OPEN',0,null,'{}');
 update cases set state='COMPLETED',version=2 where id='done'`)
	probe(5, `update cases set state='OPEN',version=1 where id='done'`)
	seed("case", `insert into tasks values(%,'review','root','node',1,1,1,#,#,'OPEN','{}',now()+interval '1 day');
 update tasks set version=2,state='CLAIMED' where id='review'`)
	probe(6, `insert into votes values(%,'review','seat','john','john',@,'{}')`)
	probe(29, `insert into delegations values(%,'review','seat',2,'john','john',now(),now()+interval '1 hour',#)`)
	seed("case", `update tasks set state='APPROVED',version=3 where id='review'`)
	probe(7, `update tasks set state='OPEN',version=4 where id='review'`)
	seed("case", `insert into inputs values(%,'root','wait',1,'source','nonce','signal','name','key',#,now()+interval '1 hour',now(),null);
 update inputs set consumed=now();
 insert into timers values(%,'root','timer',1,'wake',now(),null);update timers set fired=now();
 insert into case_links values(%,'root','service','core',#,#);
 insert into bridges values(%,'root','node',1,'item',#,null,#,null);update bridges set core_run='one';
 insert into outbox values(%,#,'root',1,'notice','{}',null);update outbox set sent_at=now()`)
	probe(8, "update inputs set consumed=null")
	probe(9, "update timers set fired=null")
	probe(10, "update bridges set core_run='two'")
	seed("agent", `insert into sessions values(%,'session','root','node',1,#,'root',1,1,1,null,'READY');
 insert into turns values(%,'session',1,#,1,'{}','HELD',null,null,null);
 update turns set state='SENT';update turns set state='OBSERVED',observation=#`)
	probe(11, `insert into turns values(%,'session',41,@,1,'{}','HELD',null,null,null)`)
	probe(12, `update turns set state='HELD',observation=null`)
	probe(13, `insert into checkpoints values(%,'session',1,#,jsonb_build_object('through',1,'next',2,'observation',#,'previous',@))`)
	for i := 0; i < 4; i++ {
		seed("agent", "update sessions set version=version+1,epoch=epoch+1")
	}
	probe(14, "update sessions set epoch=1,version=version+1")
	probe(16, "update outbox set sent_at=null")
	probe(17, `insert into budgets values(%,'mint',null,1,9999999,9999999,9999999,0,0,0,0,0,0,#,null,'namespace','demo',null,'period',now(),now()+interval '1 hour')`)
	probe(18, `insert into budgets values(%,'large','namespace',1,10001,100,1,0,0,0,0,0,0,#,~,'case','done','done','period',now(),now()+interval '1 hour')`)
	probe(19, "update budgets set used_tokens=0,version=version+1 where id='left'")
	probe(20, "update budgets set used_tokens=0 where id='left'")
	probe(21, "update budgets set parent='root' where id='left'")
	probe(22, "insert into scope_directory values(%,2,'DISABLED',0)")
	probe(23, "insert into scope_directory values(%,3,'DRAINING',0)")
	probe(24, "insert into scope_directory values('foreign','demo',1,'ACTIVE',0)")
	probe(25, "select * from cases")
	probe(26, "update scope_directory set shard=1")
	probe(27, "insert into watermarks values(%,'root',2)")
	probe(28, `insert into inputs values(%,'root','wait',2,'source','other','signal','name','key',#,now(),now(),null)`)
	seed("metering", `insert into postings select tenant,ns,id,#,'reserve',version+1,100,145,1,# from budgets where id='namespace'`)
	liability := `insert into budget_liabilities values(%,#,'namespace',#,'reserve','route',200,120,145,100,#,'reporter')`
	probe(30, liability)
	seed("metering", liability)
	settle := `insert into postings select tenant,ns,id,#,'settle',version+1,100,145,1,# from budgets where id='namespace'`
	probe(31, settle)
	probe(32, "insert into liability_events values(%,#,1,'UNDER_REVIEW','reviewer',#)")
	seed("metering", `insert into liability_events values(%,#,1,'QUARANTINED','reporter',#);
 insert into liability_events values(%,#,2,'UNDER_REVIEW','reviewer',#)`)
	probe(33, "insert into liability_events values(%,#,3,'ACCEPTED','reporter',#)")
	// Preserve the historical self-acceptance input as a rejection.
	expect(t, l.sql("metering", expand.Replace("insert into liability_events values(%,#,3,'ACCEPTED','reviewer',#)")), "23514")
	seed("metering", "insert into liability_events values(%,#,3,'ACCEPTED','judge',#)")
	terminal := "insert into liability_events values(%,#,4,'SETTLED','reviewer',#)"
	probe(34, terminal)
	seed("metering", settle+";"+terminal)
	probe(35, "insert into liability_events values(%,#,5,'UNDER_REVIEW','reviewer',#)")
	if len(seen) != len(cases) {
		t.Fatal("missing storage probes")
	}
}
