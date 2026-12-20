package research

import (
	"encoding/json"
	"errors"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify"
)

type object = map[string]any
type Admission struct {
	Plan, Payload object
	Signed        json.RawMessage
}
type Branch struct {
	Admission
	Node, Activation, Operation, Delegation, Acceptance, ParentActivation string
	Input, Report                                                         object
}
type Trial struct {
	Parent, Revision                                        Admission
	Branches                                                []Branch
	Publisher, Reviewer, Policy, Release, Operation, Target string
	delivery                                                object
}

var rejected = errors.New("research evidence mismatch")

// OpenTrial only accepts material from the authenticated edition snapshot.
// The example consumes the signed inputs, never the expected approval or
// the historical provider counts.
func OpenTrial(f map[string][]byte, at time.Time) (trial Trial, err error) {
	defer func() {
		if recover() != nil {
			trial = Trial{}
			err = rejected
		}
	}()
	const root = "engineering/fixtures/"
	raw := f[root+"research.json"]
	if !verify.FixtureShape(raw, f["engineering/contracts/research.schema.json"]) {
		return Trial{}, rejected
	}
	var d object
	if json.Unmarshal(raw, &d) != nil {
		return Trial{}, rejected
	}
	verifyPin := func(name, typ string) object {
		p, ok := verify.SignedFixture(f[root+"signed-"+name+".json"], f[root+name+"-key.json"], "tessora-"+typ+"-v1", at)
		if !ok || native.Digest(p) != native.Digest(json.RawMessage(f[root+name+".json"])) || p["author"] == p["publisher"] {
			panic(rejected)
		}
		return p
	}
	host := verifyPin("host", "host")
	release := verifyPin("release", "release")
	bundle := verifyPin("bundle", "bundle")
	locks := d["locks"].(object)
	if native.Digest(locks) != release["coreCatalog"] || native.Digest(release) != d["workflowRelease"] ||
		native.Digest(json.RawMessage(f[root+"workflow.json"])) != release["source"] || native.Digest(json.RawMessage(f[root+"case-ir.json"])) != release["ir"] {
		return Trial{}, rejected
	}
	for k, v := range locks {
		if native.Digest(v) != release["pins"].(object)[k] {
			return Trial{}, rejected
		}
	}
	admission := func(s, plan, bound any) Admission {
		b, _ := json.Marshal(s)
		p, ok := verify.SignedFixture(b, f[root+"admissions-key.json"], "tessora-admission-v1", at)
		if !ok || p["tenant"] != host["tenant"] || p["namespace"] != host["namespace"] || p["host"] != native.Digest(host) || p["plan"] != native.Digest(plan) || p["boundary"] != native.Digest(bound) || p["owner"] != plan.(object)["owner"] {
			panic(rejected)
		}
		scope := bound.(object)
		expires, e := time.Parse(time.RFC3339, scope["expires"].(string))
		if e != nil || !at.Before(expires) || scope["policy"] != host["policy"] || plan.(object)["requestedBoundary"] != p["boundary"] || p["budgetProfile"] != host["budgetProfile"] {
			panic(rejected)
		}
		for _, key := range []string{"owner", "tenant", "namespace", "principal", "actor"} {
			if scope[key] != p[key] {
				panic(rejected)
			}
		}
		return Admission{plan.(object), p, b}
	}
	trial.Parent = admission(d["admission"], d["parent"], d["boundary"])
	trial.Revision = admission(d["revisedAdmission"], d["revision"], d["revisedBoundary"])
	checkScope := func(b object, permission, effect, destination string, tokens, cost, calls float64) bool {
		limits := b["limits"].(object)
		return native.Digest(b["permissions"]) == native.Digest([]string{permission}) && native.Digest(b["effects"]) == native.Digest([]string{effect}) && native.Digest(b["destinations"]) == native.Digest([]string{destination}) && limits["tokens"] == tokens && limits["microUSD"] == cost && limits["calls"] == calls
	}
	if !checkScope(d["boundary"].(object), "records.read", "read", "records", 1000, 1000, 5) || !checkScope(d["revisedBoundary"].(object), "mail.send", "protected", "mail", 790, 715, 2) || trial.Parent.Plan["goal"] != trial.Revision.Plan["goal"] {
		return Trial{}, rejected
	}
	trial.Publisher = release["publisher"].(string)
	trial.Reviewer = locks["reviewers"].(object)["seat"].(string)
	trial.Release = native.Digest(release)
	trial.Policy = host["policy"].(string)
	node := trial.Revision.Plan["nodes"].([]any)[0].(object)
	if trial.Reviewer == trial.Publisher || trial.Reviewer == trial.Revision.Payload["actor"] || trial.Revision.Plan["parent"] != native.Digest(trial.Parent.Plan) ||
		locks["reviewers"].(object)["mfa"] != true || node["input"] != native.Digest(d["mergeInput"]) || node["bundle"] != native.Digest(bundle) || node["effect"] != "protected" {
		return Trial{}, rejected
	}
	allowed := false
	for _, v := range host["allowed"].([]any) {
		m := v.(object)
		if m["entry"] == trial.Release && m["binding"] == node["binding"] && m["kind"] == "workflow" && m["target"] == native.Digest(json.RawMessage(f[root+"target.json"])) {
			allowed = true
		}
	}
	if !allowed {
		return Trial{}, rejected
	}
	parent := native.Digest(trial.Parent.Payload)
	for n, item := range d["branches"].([]any) {
		v := item.(object)
		delegation := v["delegation"].(object)
		allocation := v["allocation"].(object)
		child := admission(v["admission"], v["plan"], delegation["child"])
		id := trial.Parent.Plan["nodes"].([]any)[n].(object)["id"].(string)
		start := native.Digest([]any{"parent", 1, id})
		act := native.Digest([]any{child.Payload["run"], 1, id})
		op := native.Digest([]any{act, 1, "records"})
		link := child.Payload["delegated"].(object)
		nodes := child.Plan["nodes"].([]any)
		if len(nodes) != 1 || native.Digest(nodes[0]) != native.Digest(trial.Parent.Plan["nodes"].([]any)[n]) || nodes[0].(object)["input"] != native.Digest(v["input"]) ||
			!checkScope(delegation["child"].(object), "records.read", "read", "records", 200, 200, 1) || child.Plan["goal"] != trial.Parent.Plan["goal"] ||
			allocation["delegation"] != native.Digest(delegation) || allocation["childBoundary"] != child.Payload["boundary"] || allocation["parent"] != parent ||
			link["sourceNamespace"] != host["namespace"] || link["activation"] != start || link["parent"] != parent || delegation["ordinal"] != float64(n+1) || delegation["activation"] != start || delegation["parent"] != parent || delegation["childPlan"] != native.Digest(child.Plan) ||
			link["acceptance"] != native.Digest(allocation) || link["delegation"] != native.Digest(delegation) || allocation["state"] != "AUTHORIZED" ||
			child.Payload["activation"] != native.Digest([]string{parent, start}) || v["activation"] != act || v["op"] != op || native.Digest(v["report"]) != d["mergeInput"].(object)["reports"].([]any)[n] {
			return Trial{}, rejected
		}
		input, _ := json.Marshal(v["input"])
		output, _ := json.Marshal(v["report"])
		if !verify.FixtureShape(input, f["fixtures/tool-input-shape.json"]) || !verify.FixtureShape(output, f["fixtures/tool-output-shape.json"]) {
			return Trial{}, rejected
		}
		trial.Branches = append(trial.Branches, Branch{child, id, act, op, native.Digest(delegation), native.Digest(allocation), start, v["input"].(object), v["report"].(object)})
	}
	send := d["send"].(object)
	if len(trial.Branches) != 3 || send["admission"] != native.Digest(trial.Revision.Payload) {
		return Trial{}, rejected
	}
	trial.Operation = send["op"].(string)
	trial.delivery = send["request"].(object)
	trial.Target = native.Digest(locks["deliver"])
	return trial, nil
}

// Combine verifies branch order again at use. The release and admission
// bind the review to the entire payload including the recipient order.
func (t Trial) Combine(reports []object) (object, string, error) {
	if len(reports) != len(t.Branches) {
		return nil, "", rejected
	}
	for i, r := range reports {
		if native.Digest(r) != native.Digest(t.Branches[i].Report) {
			return nil, "", rejected
		}
	}
	mail := object{"report": native.Digest(object{"reports": reports}), "revision": 2, "recipients": []string{t.Reviewer}}
	if native.Digest(mail) != native.Digest(t.delivery) {
		return nil, "", rejected
	}
	target := native.Digest([]any{t.Release, t.Revision.Payload, t.Target, t.Policy, t.Operation, t.EffectKey(), mail})
	return mail, target, nil
}

// The isolated authority owns the signed plan ID in this namespace. A
// content change cannot mint a new operation under the same delivery unit.
func (t Trial) EffectKey() string {
	return native.Digest([]any{t.Revision.Payload["tenant"], "research", t.Parent.Plan["id"], "mail.send", "delivery"})
}

// Records is the isolated read provider. The expected reports in the
// edition are assertions against this result, never inputs to the provider.
type Records struct{ Calls int }

func (r *Records) Read(b Branch) (object, error) {
	if b.Operation != native.Digest([]any{b.Activation, 1, "records"}) || b.Input["record"] != b.Node {
		return nil, rejected
	}
	status, ok := map[string]string{"vendora": "ratinga", "vendorb": "ratingb", "vendorc": "ratingc"}[b.Node]
	if !ok {
		return nil, rejected
	}
	r.Calls++
	return object{"status": status}, nil
}
