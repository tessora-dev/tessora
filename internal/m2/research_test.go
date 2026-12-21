package m2

import (
	"encoding/json"
	"os"
	"time"

	"example.com/tessora/examples/research"
	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
)

// Seed the independently signed admissions into the existing five-file
// profile. Each scenario uses a fresh database so the original identities,
// effect keys, ledger links and signatures stay unchanged.
func (l *lab) stage(v research.Admission, a preparation, branch *research.Branch, ordinal int) preparation {
	t := l.t
	s := v.Payload
	a.Case = s["caseId"].(string)
	a.Budget = s["budget"].(string)
	i := &a.intent
	i.Run = s["run"].(string)
	i.Activation = s["activation"].(string)
	i.Plan = s["plan"].(string)
	i.Boundary = s["boundary"].(string)
	if i.Profile != s["budgetProfile"] || i.Host != s["host"] || i.Owner != s["owner"] {
		t.Fatal("admission scope")
	}
	check(t, l.sql("planner", `insert into tessora_dynamic.records values('company','demo',$1,'plan',$1)`, i.Plan))
	check(t, l.sql("planner", `insert into tessora_dynamic.plans values('company','demo',$1,$2,$3,$4,$5,$6)`, v.Plan["id"], int(v.Plan["version"].(float64)), i.Plan, v.Plan["parent"], v.Plan["author"], i.Owner))
	var delegation, parent, activation any
	if branch != nil {
		link := s["delegated"].(obj)
		delegation = branch.Delegation
		parent = link["parent"]
		activation = branch.ParentActivation
		check(t, l.sql("planner", `insert into tessora_dynamic.allocations values('company','demo',$1,$2,$3,$4,$5,$6,$7,$8)`, s["rootRun"], activation, ordinal, parent, i.Boundary, branch.Acceptance, delegation, i.Plan))
		check(t, l.sql("planner", `insert into tessora_dynamic.accepted_edges values('company','demo',$1,$2,$3,'demo',$4,$5)`, parent, activation, delegation, branch.Acceptance, i.Plan))
	}
	port := hostCases{l.clients["case"], l.clients["funding"]}
	check(t, port.ensure(l.ctx, a))
	check(t, l.sql("planner", `insert into tessora_dynamic.preparations values('company','demo',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, a.Budget, a.Case, i.Owner, i.Boundary, i.Profile, i.Upstream, delegation, a.Limit.Tokens, a.Limit.MicroUSD, a.Limit.Calls, native.Digest(a)))
	if branch == nil {
		check(t, port.fund(l.ctx, a))
	} else {
		check(t, l.sql("funding", `insert into budgets select tenant,ns,$1,id,1,$2,$3,$4,0,0,0,0,0,0,$5,profile,'case',$6,$6,period,valid_from,valid_to from budgets where id=$7 and profile=$8`, a.Budget, a.Limit.Tokens, a.Limit.MicroUSD, a.Limit.Calls, a.Profile, a.Case, i.Upstream, i.ParentProfile))
	}
	stream := native.Digest([]string{"company", "demo", i.Run})
	check(t, l.run("planner", func(tx *transaction) error {
		if e := tx.exec(`insert into tessora_dynamic.records values('company','demo',$1,'run',$2)`, stream, native.Digest(v.Signed)); e != nil {
			return e
		}
		if e := tx.exec(`insert into tessora_dynamic.runs values('company','demo',$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,1,$15,'restricted')`, i.Run, stream, i.Plan, i.Boundary, native.Digest(s), i.Activation, a.Case, a.Host, a.Budget, a.Profile, parent, delegation, activation, s["rootRun"], i.Owner); e != nil {
			return e
		}
		return tx.advance(stream, i.Owner, "ADMITTED", native.Digest(s), "admitted")
	}))
	return a
}

func (l *lab) research(base intent) {
	t := l.t
	now := time.Date(2026, 12, 19, 0, 0, 20, 0, time.UTC)
	scenario, e := research.OpenTrial(l.f, now)
	check(t, e)
	var pins struct {
		Price   string
		Expires time.Time
	}
	estimate := l.f["engineering/fixtures/estimate.json"]
	check(t, json.Unmarshal(estimate, &pins))
	unit := quote{amount{70, 95, 1}, amount{200, 200, 1}, pins.Price, pins.Expires}
	got, e := unit.estimatePlan(native.Digest(scenario.Parent.Plan), now, 1, int64(len(scenario.Branches)))
	check(t, e)
	if !verify.FixtureShape(got, l.f["engineering/contracts/estimate.schema.json"]) || native.Digest(json.RawMessage(got)) != native.Digest(json.RawMessage(estimate)) {
		t.Fatal("quote")
	}
	root := l.stage(scenario.Parent, preparation{intent: base, Limit: amount{1000, 1000, 5}}, nil, 0)
	var observation research.Observation
	observation.Record("submit", "admitted")
	var children []preparation
	for j, b := range scenario.Branches {
		a := preparation{intent: base, Limit: amount{200, 200, 1}}
		a.Upstream = root.Budget
		a.ParentProfile = root.Profile
		children = append(children, l.stage(b.Admission, a, &b, j+1))
	}
	observation.Record("spawn", "children_ready")
	shape := native.Digest(json.RawMessage(l.f["fixtures/tool-output-shape.json"]))
	objects := vault(t.TempDir())
	var records research.Records
	for _, idx := range []int{2, 0, 1} {
		child, b := children[idx], scenario.Branches[idx]
		c := charge{Actor: base.Owner, Goal: scenario.Parent.Plan["goal"].(string), Run: child.Run, Route: "records", Node: "records", Ordinal: 1, Activation: b.Activation, Phase: "reserve", Evidence: native.Digest(b.Input), Units: child.Limit, Generation: 1, ScopeVersion: 1, PolicyVersion: 1, Deployment: 1, Policy: base.Policy, Environment: base.Environment}
		post := func() error {
			return l.run("metering", func(tx *transaction) error {
				return tx.post(c, func(v charge, path []leg, _ time.Time) bool {
					return v.op() == b.Operation && len(path) == 3 && path[1].Admission == native.Digest(scenario.Parent.Payload) && path[2].Admission == native.Digest(b.Payload) && path[2].Proof == native.Digest(child)
				})
			})
		}
		check(t, post())
		report, e := records.Read(b)
		check(t, e)
		ref, e := objects.put(report)
		check(t, e)
		c.Phase = "settle"
		c.Units = amount{70, 95, 1}
		c.Evidence = ref
		check(t, post())
		check(t, post())
		evidence := native.Digest([]any{b.Operation, ref, native.Digest(b.Payload)})
		check(t, l.sql("planner", `insert into tessora_dynamic.outputs values('company','demo',$1,1,$2,$3,$4,$5)`, child.Run, b.Node, ref, shape, evidence))
	}
	reports := make([]obj, len(children))
	check(t, l.run("planner", func(tx *transaction) error {
		if e := tx.lock(true, "m2.scope.barrier"); e != nil {
			return e
		}
		for i, b := range scenario.Branches {
			var ref, evidence string
			e := tx.row(`select o.artifact,o.evidence from tessora_dynamic.outputs o
 join tessora_dynamic.runs r on (o.tenant,o.ns,o.run)=(r.tenant,r.ns,r.id)
 where o.run=$1 and o.node=$2 and o.generation=1 and o.shape=$3 and r.admission=$4 and r.parent=$5 and r.owner_id=$6
 and not exists(select from tessora_dynamic.revocations where admission in (r.admission,r.parent))`, children[i].Run, b.Node, shape, native.Digest(b.Payload), native.Digest(scenario.Parent.Payload), base.Owner).Scan(&ref, &evidence)
			if e != nil {
				return e
			}
			if evidence != native.Digest([]any{b.Operation, ref, native.Digest(b.Payload)}) {
				return denied
			}
			if e = objects.get(ref, &reports[i]); e != nil {
				return e
			}
		}
		return nil
	}))
	observation.Record("collect", "three_reports")
	if _, _, e := scenario.Combine([]obj{reports[1], reports[0], reports[2]}); e == nil {
		t.Fatal("order substitution")
	}
	mail, target, e := scenario.Combine(reports)
	check(t, e)
	var used, held amount
	check(t, l.run("metering", func(tx *transaction) error {
		return tx.row("select used_tokens,used_cost,used_calls,held_tokens,held_cost,held_calls from budgets where id=$1", root.Budget).Scan(&used.Tokens, &used.MicroUSD, &used.Calls, &held.Tokens, &held.MicroUSD, &held.Calls)
	}))
	if records.Calls != 3 || used != (amount{210, 285, 3}) || held != (amount{}) {
		t.Fatal(used, held)
	}
	check(t, l.run("planner", func(tx *transaction) error {
		if e := tx.lock(false, "m2.scope.barrier"); e != nil {
			return e
		}
		return tx.exec(`insert into tessora_dynamic.revocations(tenant,ns,admission,evidence) values('company','demo',$1,$2)`, native.Digest(scenario.Parent.Payload), target)
	}))
	revision := l.stage(scenario.Revision, preparation{intent: base, Limit: amount{root.Limit.Tokens - used.Tokens, root.Limit.MicroUSD - used.MicroUSD, root.Limit.Calls - used.Calls}}, nil, 0)
	revoked := os.Getenv("TESSORA_RESEARCH") == "revoked"
	observation.Record("merge", "report_ready")
	writes := l.reviewSend(scenario, revision, mail, target, now, revoked, records.Calls, &observation)
	if os.Getenv("TESSORA_RESEARCH") == "recovery" {
		return
	} // Additional fault trial has no golden projection.
	tail, e := observation.Compare(l.f, revoked, records.Calls+writes, used.MicroUSD, held.MicroUSD)
	check(t, e)
	t.Log("scripted reference history", tail)
	t.Logf("research reads=%d settled=%v holds=%v carried limit=%v revoked=%t", records.Calls, used, held, revision.Limit, revoked)
}
