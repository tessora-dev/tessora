package verify

import (
	"slices"
	"time"
)

type accessReview struct {
	integrated, activated, attested      bool
	current, principal, delegate, choice string
	until, due                           time.Time
	version                              int
	seats, veto                          []any
	signal                               object
}

func (d *reviewDriver) accessCommand(action string) string {
	a := d.args
	task := d.fixture("task")
	switch action {
	case "start":
		require(a["release"] == hash(d.fixture("signed-release")["payload"]) && a["input"] == hash("document-1"), "case_binding")
		d.integrated = true
		d.add("CaseStarted", object{"release": a["release"], "input": a["input"]})
	case "run_agent":
		turn := d.turn()
		require(a["turn"] == float64(1) && a["session"] == pointer(turn, "/reservation/session"), "agent_session")
		d.counts["modelCalls"]++
		d.counts["toolCalls"]++
		d.add("AgentResult", object{"output": pointer(turn, "/observation/toolOutput"), "checkpoint": hash(turn["checkpoint"])})
	case "assign":
		if to, ok := a["to"].(string); ok {
			if to == d.actor || d.delegate != "" {
				return "denied"
			}
			d.delegate = to
			d.counts["delegations"]++
			d.add("AuthorityDelegated", object{"principal": d.actor, "delegate": to})
			break
		}
		d.counts["votes"], d.counts["grants"] = 0, 0
		d.version = 1
		if seats, ok := a["seats"].([]any); ok {
			d.seats, d.veto = seats, a["veto"].([]any)
			d.add("QuorumOpened", a)
			break
		}
		d.current = pointer(task, "/seats/0/principal").(string)
		d.principal = d.current
		require(a["policy"] == task["policy"], "seat_policy")
		d.add("TaskOpened", object{"version": d.version, "target": task["target"], "principal": d.current, "policy": task["policy"]})
	case "claim":
		require(d.actor == d.principal && d.current == d.actor, "seat_claim")
		d.version++
		d.add("TaskClaimed", object{"version": d.version})
	case "change_manager":
		d.current = a["manager"].(string)
	case "reassign":
		require(a["principal"] == d.current && a["version"] == float64(d.version+1), "directory_version")
		d.principal = d.current
		d.version++
		d.add("TaskReassigned", a)
	case "delegate":
		require(d.actor == d.current && a["delegate"] != d.actor, "invalid_delegate")
		d.delegate = a["delegate"].(string)
		d.until = timestamp(a["until"])
		d.version++
		d.add("TaskDelegated", a)
	case "vote":
		if d.delegate == d.actor && !d.at.Before(d.until) {
			return "expired"
		}
		if d.actor != d.current && !slices.Contains(d.seats, any(d.actor)) {
			return "denied"
		}
		if v, ok := a["expectedVersion"]; ok && v != float64(d.version) {
			return "stale_version"
		}
		require(a["target"] == task["target"], "vote_target")
		if d.integrated {
			signed := d.fixture("signed-vote-receipt")
			v := signed["payload"].(object)
			require(detached(signed, d.keys["demo-vote-receipt"], d.at) && v["actor"] == d.actor && v["formDigest"] == hash(a["form"]) && v["target"] == a["target"] && v["decision"] == a["decision"] && timestamp(v["at"]).Equal(d.at), "vote_proof")
		}
		d.version++
		d.counts["votes"]++
		d.add("VoteRecorded", object{"version": d.version, "target": a["target"], "decision": a["decision"]})
		if slices.Contains(d.veto, any(d.actor)) && a["decision"] == "reject" {
			d.record("coordinator", d.subject, "TaskRejected", object{"reason": "veto"})
			d.state = "REJECTED"
		} else if d.seats == nil && a["decision"] == "approve" {
			actor := "coordinator"
			if d.integrated {
				actor = d.actor
			}
			d.record(actor, d.subject, "TaskApproved", object{"version": d.version})
			d.state = "APPROVED"
			d.counts["grants"]++
		}
	case "remind":
		d.add("ReminderSent", object{"version": d.version})
	case "escalate":
		if d.counts["escalations"] > 0 {
			return "duplicate"
		}
		require(!d.at.Before(timestamp(task["due"])), "early_escalation")
		d.counts["escalations"]++
		d.version++
		d.add("TaskEscalated", object{"version": d.version})
		d.state = "BLOCKED"
	case "notify":
		if d.subject != "wait" {
			return "invalid_binding"
		}
		if d.signal != nil {
			if hash(d.signal) == hash(a) {
				return "replay"
			}
			return "key_reuse"
		}
		d.signal = a
		d.counts["grants"] = 0
		d.add("SignalBuffered", object{"id": a["id"], "payload": a["payload"], "generation": a["generation"]})
	case "activate":
		require(!d.activated && a["generation"] == d.signal["generation"] && (!d.integrated || d.state == "APPROVED"), "signal_precondition")
		d.activated = true
		d.counts["consumptions"]++
		d.add("SignalConsumed", object{"id": d.signal["id"], "generation": a["generation"]})
		d.state = "WAITING"
	case "attest":
		s := d.fixture("signed-assertion")
		payload := s["payload"].(object)
		require(d.activated && a["envelope"] == hash(s) && detached(s, d.keys["demo-assertion"], d.at) && payload["issuer"] == d.actor && payload["fact"] == hash(d.fixture("score")), "assertion_binding")
		d.attested = true
		d.counts["consumptions"]++
		d.add("AssertionConsumed", object{"fact": payload["fact"], "generation": payload["generation"]})
	case "evaluate":
		input, table := d.fixture("decision-input"), d.fixture("decision-table")
		require(a["table"] == hash(table) && (!d.integrated || d.attested && hash(a) == hash(input) && a["value"] == d.fixture("score")["score"]), "decision_input")
		value := input["value"].(float64)
		for _, row := range table["rules"].([]any) {
			r := row.(object)
			if value < r["lower"].(float64) || r["upper"] != nil && value >= r["upper"].(float64) {
				continue
			}
			require(d.choice == "", "ambiguous_choice")
			d.add("DecisionEvaluated", object{"table": hash(table), "input": hash(input), "matches": []any{r["id"]}, "outputs": []any{r["output"]}, "engine": "interval-1"})
			for _, raw := range d.fixture("workflow")["nodes"].([]any) {
				n := raw.(object)
				if n["decision"] == d.subject {
					d.choice = n["routes"].(object)[r["output"].(string)].(string)
				}
			}
		}
	case "choose":
		require(a["target"] == d.choice && d.choice != "", "route_mismatch")
		d.add("RouteSelected", a)
		d.counts["routes"]++
		for _, raw := range d.fixture("workflow")["nodes"].([]any) {
			n := raw.(object)
			if n["id"] == d.choice {
				d.due = d.at.Add(time.Duration(n["seconds"].(float64)) * time.Second)
			}
		}
	case "fire":
		require(d.subject == d.choice && d.at.Equal(d.due), "timer_boundary")
		d.add("TimerFired", a)
		if !d.integrated {
			d.record("coordinator", "merge", "MergeCommitted", object{"selected": d.choice})
			d.counts["merges"]++
			d.state = "COMPLETED"
		} else {
			d.state = "FIRED"
		}
	case "merge":
		require(d.state == "FIRED" && a["selected"] == d.choice, "merge_before_fire")
		d.counts["merges"]++
		d.add("MergeCommitted", a)
		d.add("CaseCompleted", object{"outcome": "completed"})
		d.state = "COMPLETED"
	}
	return "ok"
}
