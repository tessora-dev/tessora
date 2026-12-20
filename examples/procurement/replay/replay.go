// Package replay simulates the procurement review profile against the
// published example inputs. It has no provider, workflow or SQL privileges.
package replay

import (
	"slices"
	"time"

	"example.com/tessora/internal/native"
	"example.com/tessora/internal/verify/driver"
)

const Profile = "procurement"
const Path = "applications/procurement/"

type obj = map[string]any
type Driver struct {
	Input                                        func(string) any
	Verify                                       func(obj, string, time.Time) bool
	Emit                                         func(string, string, string, obj)
	Counts                                       map[string]int
	State                                        string
	revision                                     int
	request, comparison, matched, settled, route string
	invited                                      []any
	bids, reviews                                []any
	approvals                                    map[string]bool
}

func (d *Driver) Apply(at time.Time, actor, subject, action string, a obj) string {
	emit := func(kind string) { d.Emit(actor, subject, kind, a) }
	digest := native.Digest
	switch action {
	case "submit":
		request := d.Input("request").(obj)
		if d.revision != 0 || request["requester"] != actor || a["input"] != digest(request) || a["revision"] != request["revision"] {
			return "denied"
		}
		d.Counts["orders"] = 0
		d.approvals = map[string]bool{}
		d.revision = 1
		d.request = digest(request)
		emit("RequestSubmitted")
	case "return":
		if actor != "john" || a["revision"] != float64(d.revision) || d.State == "BLOCKED" {
			return "denied"
		}
		if float64(d.Counts["corrections"]) >= d.Input("workflow").(obj)["corrections"].(float64) {
			d.State = "BLOCKED"
			d.Emit(actor, subject, "CaseBlocked", obj{"revision": d.revision, "reason": "correction_limit"})
		} else {
			d.State = "RETURNED"
			d.Emit(actor, subject, "RevisionReturned", obj{"revision": d.revision})
		}
	case "correct":
		if d.State != "RETURNED" || actor != d.Input("request").(obj)["requester"] || a["revision"] != float64(d.revision+1) || a["input"] == d.request {
			return "denied"
		}
		d.Counts["corrections"]++
		d.revision++
		d.request = a["input"].(string)
		d.State = "OPEN"
		emit("RevisionOpened")
	case "report":
		if actor != "inspector" || a["result"] != "complete" {
			return "denied"
		}
		emit("AssessmentRecorded")
	case "recommend", "complete_task":
		principals := map[string]string{"manager": "john", "source": "may", "recommend": "may", "executive": "alex", "finance": "carol"}
		target := d.request
		switch subject {
		case "recommend", "executive":
			target = d.comparison
		case "finance":
			target = d.matched
		}
		if principals[subject] != actor || target == "" || a["target"] != target || a["revision"] != float64(d.revision) || d.approvals[subject] {
			return "denied"
		}
		d.approvals[subject] = true
		if subject == "finance" {
			d.Counts["financeApprovals"]++
		}
		emit("HumanApproved")
	case "rfq_open":
		if !d.approvals["source"] || !d.approvals["manager"] {
			return "denied"
		}
		d.invited = a["invited"].([]any)
		emit("SourcingOpened")
	case "offer":
		if !slices.Contains(d.invited, a["vendor"]) || actor != "vendor-"+a["vendor"].(string) {
			return "denied"
		}
		for _, bid := range d.Input("bids").([]any) {
			if digest(bid) == a["bid"] && bid.(obj)["vendor"] == a["vendor"] {
				d.bids = append(d.bids, bid)
				d.Counts["bids"]++
				emit("BidRecorded")
				return "ok"
			}
		}
		return "invalid_bid"
	case "close":
		if len(d.bids) != len(d.invited) || a["snapshot"] != digest(d.bids) {
			return "invalid_snapshot"
		}
		d.State = "FROZEN"
		emit("BidsFrozen")
	case "assess_bid":
		if d.State != "FROZEN" || a["reviewer"] != actor {
			return "denied"
		}
		d.reviews = append(d.reviews, a)
		d.Counts["reviews"]++
		emit("ReviewRecorded")
	case "rank":
		comparison := d.Input("comparison").(obj)
		if comparison["reviews"] != digest(d.reviews) || comparison["bids"] != digest(d.bids) || a["comparison"] != digest(comparison) {
			return "invalid_comparison"
		}
		d.comparison = digest(comparison)
		emit("ComparisonRecorded")
	case "evaluate":
		table := d.Input("award-routing").(obj)
		amount := d.Input("comparison").(obj)["amount"].(float64)
		if !d.approvals["recommend"] || a["table"] != digest(table) {
			return "denied"
		}
		for _, item := range table["rules"].([]any) {
			rule := item.(obj)
			if amount >= rule["lower"].(float64) && (rule["upper"] == nil || amount < rule["upper"].(float64)) {
				d.route = rule["output"].(string)
				if digest([]any{d.route}) != digest(a["outputs"]) || digest([]any{rule["id"]}) != digest(a["matches"]) {
					return "invalid_route"
				}
			}
		}
		if d.route == "" {
			return "no_route"
		}
		emit("DecisionEvaluated")
	case "order":
		if !d.approvals[d.route] || a["po"] != digest(d.Input("po")) || d.Counts["orders"] != 0 {
			return "denied"
		}
		d.Counts["orders"]++
		emit("OrderConfirmed")
	case "receive":
		if d.Counts["orders"] != 1 || a["delivery"] != digest(d.Input("delivery")) {
			return "denied"
		}
		d.State = "DELIVERED"
		emit("DeliveryRecorded")
	case "dispute":
		if d.State != "DELIVERED" || a["invoice"] != digest(d.Input("disputed")) {
			return "denied"
		}
		d.State = "DISPUTED"
		emit("MatchDisputed")
	case "notify":
		return "denied" // An ordinary signal cannot fulfill an assertion.
	case "verify":
		signed := d.Input("signed-match").(obj)
		fact := signed["payload"].(obj)
		if d.State != "DISPUTED" || !d.Verify(signed, "demo-matcher", at) || actor != fact["issuer"] || a["generation"] != fact["generation"] || a["assertion"] != digest(fact) || a["target"] != fact["fact"] || fact["fact"] != digest(d.Input("match")) {
			return "denied"
		}
		d.matched = fact["fact"].(string)
		emit("MatchAccepted")
	case "commit_drop":
		if d.settled != "" || !d.approvals["finance"] || d.matched == "" || a["intent"] != d.matched {
			return "denied"
		}
		d.settled = d.matched
		d.Counts["settlementWrites"]++
		d.State = "UNKNOWN"
		emit("SettlementUnknown")
	case "lookup":
		if d.State != "UNKNOWN" || a["intent"] != d.settled || a["receipt"] != "paid1" {
			return "denied"
		}
		d.Counts["lookups"]++
		emit("SettlementConfirmed")
		d.State = "COMPLETED"
		d.Emit("coordinator", d.Input("request").(obj)["id"].(string), "CaseClosed", obj{"outcome": "completed"})
	default:
		return "unsupported"
	}
	return "ok"
}

func (d *Driver) Status() string { return d.State }

func Application() driver.Profile {
	return driver.Profile{Name: Profile, Directory: Path, Reset: func(in driver.Inputs) (string, driver.Machine) {
		return in.Get("request").(obj)["id"].(string), &Driver{Input: in.Get, Verify: in.Verify, Emit: in.Emit, Counts: in.Counts, State: "OPEN"}
	}}
}
