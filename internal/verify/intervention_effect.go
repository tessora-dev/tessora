package verify

import "time"

// These are simulated provider and audit counters. They supply no external
// attestations and never dispatch a real operation.
func (d *intervention) effect(state string) {
	d.states = append(d.states, state)
	b := object{"tenant": "company", "namespace": "demo", "run": d.run, "task": "publish", "effect": "eff1", "epoch": 1, "version": len(d.states), "operationKey": d.operation["operationKey"], "intentDigest": d.operation["intentDigest"], "state": state, "recordedAt": d.now}
	if state == "CONFIRMED" {
		b["receipt"] = d.receipt
	}
	d.emit("EffectObserved", b)
}

func (d *intervention) protected(action string, p object) {
	const task = "publish"
	switch action {
	case "revokeApprovalKey":
		d.denied = "permission_revoked"
	case "replaceResource":
		d.denied = "policy_denied"
	case "begin":
		rpc := d.inputs.obj(p["source"].(string))
		require(d.epoch[task] == 1 && detached(rpc, d.keys["test-runtime-rpc"], d.now) && pointer(rpc, "/payload/body/task") == task && pointer(rpc, "/payload/body/epoch") == float64(1), "begin_binding")
		if d.denied != "" {
			d.block(task, d.denied, "")
			return
		}
		d.operation = d.inputs.obj("examples/operation.json")
		require(hash(pointer(rpc, "/payload/body/intent")) == hash(d.operation["intent"]) && d.attempts == 0, "intent_mismatch")
		d.effect("PENDING")
		d.effect("EXECUTING")
		d.attempts++
	case "commitReply", "commitDropReply":
		require(d.attempts == 1 && d.commits == 0 && hash(d.inputs.get(p["source"].(string))) == hash(d.operation), "unexpected_write")
		d.commits++
		d.receipt = p["receipt"].(string)
		d.providerOutput = hash(d.inputs.get(p["output"].(string)))
		if action == "commitReply" {
			d.effect("CONFIRMED")
			return
		}
		d.effect("UNKNOWN")
		d.incident, d.reason = "inc1", "ambiguous_effect"
		d.incidentEvent(task, "IncidentOpened", "OPEN", 1, nil)
	case "killRuntime":
		d.killed = true
	case "restart":
		require(d.killed && d.expired && p["session"] != p["prior"], "session_inheritance")
	case "fireDue":
		switch p["cause"] {
		case "lookup":
			require(d.commits == 1 && d.lookups == 0 && d.states[len(d.states)-1] == "UNKNOWN", "unexpected_lookup")
			d.lookups++
			d.effect("RECONCILING")
		case "session_expired", "deadline":
			require(d.now.Equal(d.deadline) || d.killed && d.now.Equal(d.sessionUntil), "early_fence")
			d.expired = true
			reason := "ambiguous_effect"
			if d.resolved {
				reason = "execution_lost"
			}
			d.block(task, reason, p["cause"].(string))
		default:
			require(false, "unexpected_timer")
		}
	case "lookupReply":
		receipt := d.inputs.obj(p["source"].(string))
		require(d.lookups == 1 && receipt["operationKey"] == d.operation["operationKey"] && receipt["receipt"] == d.receipt && receipt["intentDigest"] == d.operation["intentDigest"], "unknown_receipt")
		d.effect("CONFIRMED")
		if d.policy["mode"] == "confirmed_lookup" {
			evidence := d.inputs.obj("examples/recovery-evidence.json")
			require(evidence["confirmation"] == hash(receipt) && evidence["policy"] == hash(d.policy) && d.owner == "", "recovery_evidence")
			d.automatic++
			d.owner = "system_reconciler"
			d.incidentEvent(task, "IncidentClaimed", "CLAIMED", 2, nil)
			d.incidentEvent(task, "IncidentResolved", "RESOLVED", 3, hash(evidence))
		}
	case "claimIncident":
		require(!d.resolved && d.owner == "" && p["incident"] == d.incident && p["expectedVersion"] == float64(1), "incident_not_open")
		d.owner = p["actor"].(string)
		d.human++
		d.incidentEvent(task, "IncidentClaimed", "CLAIMED", 2, nil)
	case "resolve", "adopt":
		require(!d.resolved && p["incident"] == d.incident && p["actor"] == d.owner && p["expectedVersion"] == float64(2) && d.states[len(d.states)-1] == "CONFIRMED", "incident_not_confirmed")
		receipt := hash(d.inputs.obj("examples/publish-recovered-confirmation.json"))
		if action == "resolve" {
			require(!d.expired && p["evidence"] == receipt, "resolution_proof")
		} else {
			require(d.expired && d.now.Before(d.deadline.Add(20*time.Minute)), "invalid_adoption")
			command := d.inputs.obj(p["source"].(string))
			name := "examples/adoption-evidence.json"
			if d.automatic > 0 {
				name = "examples/post-auto-evidence.json"
			}
			ev := d.inputs.obj(name)
			require(p["evidence"] == hash(ev) && ev["confirmation"] == receipt && command["evidence"] == p["evidence"] && command["output"] == d.providerOutput, "adoption_proof")
		}
		d.human++
		d.incidentEvent(task, "IncidentResolved", "RESOLVED", 3, p["evidence"])
		if action == "adopt" {
			d.adoptions++
			d.emit("RunAwakened", object{"reason": "incident"})
			d.emit("RecoveryAccepted", object{"task": task, "epoch": 1, "incident": d.incident, "evidence": p["evidence"], "output": d.providerOutput})
			d.succeed(task, d.providerOutput)
		}
	default:
		require(false, "unsupported_intervention")
	}
}
