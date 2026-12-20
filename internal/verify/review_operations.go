package verify

type operationsReview struct {
	owners                        map[any]bool
	sender, timer                 string
	generation, reported, applied int
}

func (d *reviewDriver) operationCommand(action string) string {
	a := d.args
	switch action {
	case "instantiate":
		if d.owners == nil {
			d.owners = map[any]bool{}
		}
		_, exists := d.owners[a["owner"]]
		require(!exists && a["profile"] == hash(d.fixture("budget-profile")), "allocation")
		d.owners[a["owner"]] = true
		d.add("BudgetOpened", a)
	case "post":
		require(d.owners[a["owner"]], "unknown_allocation")
		d.owners[a["owner"]] = false
		d.counts["tokens"] += int(a["tokens"].(float64))
		d.counts["microUSD"] += int(a["microUSD"].(float64))
		d.counts["charges"]++
		d.add("BudgetSettled", a)
		d.state = "FUNDED"
	case "allocate", "topup":
		d.counts["fundedTokens"] += int(a["tokens"].(float64))
		require(float64(d.counts["fundedTokens"]) <= pointer(d.fixture("root-budget"), "/limits/tokens").(float64), "parent_limit")
		d.add("FundingRecorded", a)
		d.state = "FUNDED"
	case "drain", "disable":
		if d.generation == 0 {
			d.generation = 1
		}
		require(a["expectedGeneration"] == float64(d.generation), "generation")
		d.generation++
		if action == "drain" {
			d.state = "DRAINING"
			d.add("ScopeDraining", object{"generation": d.generation})
		} else {
			d.state = "DISABLED"
			d.add("ScopeDisabled", object{"generation": d.generation})
		}
	case "tick":
		if a["generation"] != float64(d.generation) {
			return "stale"
		}
		if d.timer == a["timer"] {
			return "replay"
		}
		require(d.state == "DRAINING", "disabled_tick")
		d.timer = a["timer"].(string)
		d.counts["timerEffects"]++
		d.add("RecoveryFired", a)
	case "report":
		if d.reported != 0 {
			require(a["cost"] == float64(d.reported) && a["tokens"] == float64(d.counts["tokens"]), "liability_conflict")
			return "replay"
		}
		hold := int(d.fixture("reservation")["microUSD"].(float64))
		d.reported = int(a["cost"].(float64))
		require(d.reported > hold, "no_excess")
		d.counts["excess"] = d.reported - hold
		d.counts["tokens"] = int(a["tokens"].(float64))
		d.sender = d.actor
		d.version = 1
		d.add("LiabilityQuarantined", object{"held": hold, "actual": d.reported, "excess": d.counts["excess"]})
	case "review":
		require(d.actor != d.sender && a["version"] == float64(d.version), "self_review")
		d.reviewer = d.actor
		d.version++
		d.add("LiabilityReview", object{"version": d.version})
	case "accept":
		if d.actor == d.sender || d.actor == d.reviewer {
			return "denied"
		}
		require(d.reviewer != "" && a["version"] == float64(d.version), "missing_review")
		d.version++
		d.state = "ACCEPTED"
		d.add("LiabilityAccepted", object{"version": d.version})
	case "close":
		if d.state == "SETTLED" {
			return "replay"
		}
		require(d.state == "ACCEPTED" && a["version"] == float64(d.version), "unaccepted_liability")
		d.version++
		d.state = "SETTLED"
		d.counts["microUSD"] = d.reported - d.counts["excess"]
		d.counts["charges"]++
		d.add("LiabilitySettled", object{"version": d.version, "posted": d.counts["microUSD"], "tokens": d.counts["tokens"], "external": d.counts["excess"]})
	case "request":
		d.applied = 1
		d.add("SessionRequested", object{"session": "s1", "generation": a["generation"]})
	case "finish":
		d.add("SessionCompleted", object{"session": "s1", "epoch": a["epoch"]})
	case "observe":
		d.add("LagObserved", object{"lastSeq": len(d.rows), "appliedSeq": d.applied})
	case "reduce":
		n := int(a["seq"].(float64))
		if n <= d.applied {
			return "replay"
		}
		require(n == d.applied+1, "missing_handoff")
		d.applied = n + 1
		d.counts["applied"] = d.applied
		d.add("AgentResult", object{"session": "s1", "appliedSeq": d.applied})
	case "revoke":
		d.version = int(a["version"].(float64)) + 1
		d.counts["dispatches"] = 0
		d.state = "DISABLED"
		d.add("PolicyRevoked", object{"version": d.version})
	case "dispatch":
		require(a["version"].(float64) < float64(d.version) && d.state == "DISABLED", "live_dispatch")
		d.add("AdmissionDenied", object{"reason": "revoked"})
		return "denied"
	default:
		require(false, "unknown_review_command")
	}
	return "ok"
}
