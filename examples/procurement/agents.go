package procurement

import "strconv"

type Object = map[string]any

const Review = "procurement.review@1.0.0"
const Compare = "procurement.compare@1.0.0"

type AgentEvidence struct {
	Intake, Comparison, ReportDigest, SealedDigest, NotesDigest string
}

func Intake(namespace string) Object {
	return Object{"apiVersion": "wf/v1", "kind": "Workflow", "namespace": namespace, "name": "intake", "version": "1.0.0", "start": "manager", "nodes": []Object{
		{"id": "manager", "kind": "human", "assign": "managerOfRequester", "edges": Object{"approve": "buyer", "reject": "rejected"}, "bind": Object{"amount": "3000000", "currency": "TWD"}},
		{"id": "buyer", "kind": "human", "assign": "procurementGroup", "edges": Object{"approve": "done", "reject": "rejected"}, "bind": Object{"amount": "3000000", "currency": "TWD"}},
		{"id": "done", "kind": "end", "edges": Object{}, "outcome": "COMPLETED"},
		{"id": "rejected", "kind": "end", "edges": Object{}, "outcome": "REJECTED"},
	}}
}

// A comparison can only refer to a compliant member of the sealed set.
// The buyer still chooses the award independently.
func ValidResult(cap string, input, response Object) bool {
	if cap == Review {
		return input["warranty"] == true && response["result"] == "ok" || input["warranty"] == false && response["result"] == "incomplete"
	}
	if cap != Compare {
		return false
	}
	bids, _ := input["bids"].([]any)
	for _, v := range bids {
		bid, _ := v.(Object)
		amount, _ := bid["amount"].(string)
		if _, err := strconv.ParseUint(amount, 10, 63); err != nil {
			return false
		}
		if bid["vendor"] == response["result"] && bid["compliant"] == true {
			return true
		}
	}
	return false
}
