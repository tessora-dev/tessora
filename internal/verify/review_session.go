package verify

type sessionReview struct {
	epoch, through, otherSpend int
	pending, reviewer          string
	manual, crashed            bool
}

func (d *reviewDriver) turn() object {
	require(d.through < len(d.turns), "turn_limit")
	t := d.turns[d.through].(object)
	r, o, check := t["reservation"].(object), t["observation"].(object), t["checkpoint"].(object)
	require(r["key"] == o["key"] && r["context"] == hash(t["context"]) && hash(t["proposal"]) == o["proposal"] && check["observation"] == hash(o) && check["through"] == float64(d.through+1), "turn_chain")
	if d.through > 0 {
		require(check["previous"] == hash(d.turns[d.through-1].(object)["checkpoint"]), "checkpoint_link")
	}
	return t
}

func (d *reviewDriver) charge(tokens, cost int) {
	require(tokens <= d.counts["heldTokens"] && cost <= d.counts["heldMicroUSD"], "unfunded_charge")
	d.counts["charges"]++
	d.counts["tokens"] += tokens
	d.counts["microUSD"] += cost
	d.counts["heldTokens"], d.counts["heldMicroUSD"] = 0, 0
	d.through++
}

func (d *reviewDriver) sessionCommand(action string) string {
	a := d.args
	switch action {
	case "open_session":
		require(hash(d.fixture("agent")) == a["agent"] && a["epoch"] == float64(1) && d.epoch == 0, "session_reset")
		d.epoch = 1
		d.counts["toolCalls"], d.counts["charges"], d.counts["providerWrites"] = 0, 0, 0
		d.add("SessionOpened", a)
	case "reserve":
		require(d.pending == "" && d.counts["heldTokens"] == 0 && !d.crashed, "outstanding_hold")
		t := d.turn()
		r := t["reservation"].(object)
		cap := int(r["inputCap"].(float64) + r["outputCap"].(float64))
		if d.counts["tokens"]+d.otherSpend+cap > int(pointer(d.fixture("root-budget"), "/limits/tokens").(float64)) {
			d.add("SessionBlocked", object{"turn": d.through + 1, "reason": "ancestor_cap"})
			d.state = "BLOCKED"
			break
		}
		require(a["key"] == r["key"], "reservation_key")
		d.manual = a["quote"] != nil
		if d.manual {
			require(a["quote"] == r["microUSD"], "manual_price")
			d.counts["toolCalls"] = 0
			d.add("ManualReserved", a)
		} else {
			require(a["epoch"] == float64(d.epoch) && hash(r) == a["reservation"] && a["turn"] == r["turn"], "reservation")
			d.add("TurnReserved", a)
		}
		d.pending = r["key"].(string)
		d.counts["heldTokens"], d.counts["heldMicroUSD"] = cap, int(r["microUSD"].(float64))
		d.counts["modelCalls"]++
	case "model_reply":
		o := d.turn()["observation"].(object)
		require(o["key"] == d.pending && o["modelResponse"] == a["response"] && o["proposal"] == a["proposal"], "model_binding")
		d.add("ModelRecorded", a)
		d.state = "TOOL"
	case "tool_reply":
		t := d.turn()
		o := t["observation"].(object)
		require(d.state == "TOOL" && o["key"] == d.pending && a["output"] == o["toolOutput"] && a["receipt"] == o["receipt"], "tool_binding")
		d.counts["toolCalls"]++
		d.add("ToolObserved", a)
		tokens := int(o["inputTokens"].(float64) + o["outputTokens"].(float64))
		d.charge(tokens, int(o["cost"].(float64)))
		d.add("TurnCommitted", object{"turn": d.through, "checkpoint": hash(t["checkpoint"]), "observation": hash(o), "tokens": tokens, "microUSD": o["cost"]})
		d.pending = ""
		d.state = "READY"
	case "crash":
		d.crashed = true
	case "replace":
		require(d.crashed && a["epoch"] == float64(d.epoch+1) && a["through"] == float64(d.through) && a["checkpoint"] == hash(d.turns[d.through-1].(object)["checkpoint"]), "replacement_prefix")
		d.crashed = false
		d.epoch++
		d.add("EpochFenced", a)
	case "stale_result":
		require(a["epoch"].(float64) < float64(d.epoch), "epoch_current")
		return "fenced"
	case "other_spend":
		d.otherSpend += int(a["tokens"].(float64))
	case "stop":
		require(d.state == "READY" && d.pending == "", "pending_turn")
		d.add("SessionCompleted", a)
		d.state = "COMPLETED"
	case "propose":
		require(d.fixture("agent")["tools"].(object)[a["tool"].(string)] == nil, "permitted_tool")
		d.record("gateway", d.subject, "PolicyDenied", object{"reason": "tool_denied"})
		d.state = "BLOCKED"
		return "tool_denied"
	case "lose_model_reply":
		require(a["key"] == d.pending, "model_key")
		d.state = "WAITING"
		if d.manual {
			d.add("ManualUnknown", a)
		} else {
			d.add("UsageUnknown", a)
		}
	case "retry":
		require(d.state == "WAITING" && a["key"] == d.pending, "usage_resolved")
		return "unresolved_usage"
	case "cancel":
		require(d.state == "WAITING" && a["epoch"] == float64(d.epoch+1), "cancel_epoch")
		d.epoch++
		d.state = "CANCELLING"
		d.add("CancelPending", a)
	case "lookup_usage":
		require(d.state == "CANCELLING" && a["key"] == d.pending, "usage_lookup")
		d.charge(int(a["tokens"].(float64)), int(a["microUSD"].(float64)))
		d.add("UsageSettled", a)
		d.pending = ""
		d.record("coordinator", d.subject, "SessionCancelled", object{"through": 0})
		d.state = "CANCELLED"
	case "request_evidence":
		require(d.manual && d.state == "WAITING" && a["held"] == float64(d.counts["heldMicroUSD"]), "review_hold")
		d.reviewer = d.actor
		d.add("UsageReviewOpened", a)
	case "approve_evidence":
		require(d.reviewer != "" && d.actor != d.reviewer && a["evidence"] != nil, "review_separation")
		d.state = "REVIEWED"
		d.add("UsageReviewApproved", a)
	case "settle":
		require(d.state == "REVIEWED", "missing_review")
		d.charge(int(a["tokens"].(float64)), int(a["microUSD"].(float64)))
		d.pending = ""
		d.add("ManualSettled", a)
	case "resume_reviewed":
		require(d.pending == "" && d.actor == d.reviewer && a["next"] == float64(d.through+1), "review_pending")
		d.add("ReviewClosed", a)
		d.state = "READY"
	}
	return "ok"
}
