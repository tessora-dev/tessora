package verify

import (
	"strings"
	"time"

	"example.com/tessora/internal/verify/driver"
)

// reviewDriver is a fixture-only projection machine. Counters come from
// simulated operations, never by counting the expected history. This cannot
// establish service ingress or authorize a real decision.
type reviewDriver struct {
	app            driver.Machine
	catalog        string
	deps           files
	keys           map[string]object
	turns          []any
	rows           []object
	counts         map[string]int
	state, caseID  string
	at             time.Time
	actor, subject string
	args           object
	previous       any
	sessionReview
	accessReview
	operationsReview
}

func newReview(f files, keys map[string]object, profile any, apps []driver.Profile) *reviewDriver {
	deps := files{}
	for k, v := range f {
		if strings.HasPrefix(k, "fixtures/") {
			deps[k] = v
		}
	}
	d := &reviewDriver{deps: deps, keys: keys, turns: deps.list("fixtures/turn-chain.json"), counts: map[string]int{}, caseID: "case1", state: "OPEN"}
	d.catalog = "contracts/event-catalog.json"
	switch profile {
	case "core":
	case "operations":
		d.catalog = "contracts/operations-catalog.json"
	default:
		for _, app := range apps {
			if profile == app.Name {
				d.caseID, d.app = app.Reset(driver.Inputs{Counts: d.counts, Emit: d.record,
					Get:    func(name string) any { return f.get(app.Directory + name + ".json") },
					Verify: func(s object, id string, at time.Time) bool { return detached(s, keys[id], at) }})
				d.catalog = app.Directory + "event-catalog.json"
				break
			}
		}
		if d.app == nil {
			blocked("review_driver_unavailable")
		}
	}
	return d
}
func (d *reviewDriver) fixture(name string) object { return d.deps.obj("fixtures/" + name + ".json") }

func (d *reviewDriver) record(actor, subject, kind string, body object) {
	row := object{"tenant": "company", "namespace": "demo", "caseId": d.caseID, "seq": len(d.rows) + 1, "at": d.at, "kind": kind, "actor": actor, "subject": subject, "body": body, "previous": d.previous}
	d.previous = hash(row)
	d.rows = append(d.rows, row)
}
func (d *reviewDriver) add(kind string, body object) { d.record(d.actor, d.subject, kind, body) }
func commandInput(step object) object {
	return object{"at": step["at"], "actor": step["actor"], "subject": step["subject"], "args": step["args"], "action": step["action"]}
}

func (d *reviewDriver) apply(step object) string {
	at := timestamp(step["at"])
	require(!at.Before(d.at), "backwards_clock")
	d.at = at
	d.actor = step["actor"].(string)
	d.subject = step["subject"].(string)
	d.args = step["args"].(object)
	action := step["action"].(string)
	if d.app != nil {
		result := d.app.Apply(d.at, d.actor, d.subject, action, d.args)
		d.state = d.app.Status()
		return result
	}
	switch action {
	case "open_session", "reserve", "model_reply", "tool_reply", "crash", "replace", "stale_result", "other_spend", "stop", "propose", "lose_model_reply", "retry", "cancel", "lookup_usage", "request_evidence", "approve_evidence", "settle", "resume_reviewed":
		return d.sessionCommand(action)
	case "start", "run_agent", "assign", "claim", "delegate", "vote", "remind", "escalate", "change_manager", "reassign", "notify", "activate", "attest", "evaluate", "choose", "fire", "merge":
		return d.accessCommand(action)
	default:
		return d.operationCommand(action)
	}
}

func (d *reviewDriver) matches(g object) bool {
	if g["state"] != d.state || g["rows"] != float64(len(d.rows)) || g["lastHash"] != d.previous || g["historyDigest"] != hash(d.rows) {
		return false
	}
	for name, n := range g["counters"].(object) {
		actual, ok := d.counts[name]
		if !ok || n != float64(actual) {
			return false
		}
	}
	return true
}

func replayReviews(f files, ev object, apps []driver.Profile) {
	keys := fixtureKeys(f)
	results := object{}
	for _, raw := range f.list("acceptance/golden-matrix.json") {
		g := raw.(object)
		ev["case"] = g["id"]
		d := newReview(f, keys, g["profile"], apps)
		for n, cmd := range f.list(g["schedule"].(string)) {
			step := cmd.(object)
			require(step["order"] == float64(n+1), "review_order")
			result := d.apply(commandInput(step))
			require(result == step["expected"], "review_disposition")
		}
		require(d.matches(g), "review_history")
		results[g["id"].(string)] = object{"state": d.state, "rows": len(d.rows), "digest": hash(d.rows), "tail": d.previous, "counters": d.counts, "profile": g["profile"], "catalog": hash(f.get(d.catalog))}
	}
	require(len(results) == 21, "review_coverage")
	ev["reviewSimulations"] = results
}
