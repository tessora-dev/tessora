package verify

import (
	"fmt"
	"strings"
	"time"
)

// The compact profile schedules are commands without payloads. Resolve
// their dependencies from authenticated inputs, never projected histories.
type simulation struct {
	state, subject                                     string
	records, calls, used, held, epoch                  int
	hidden, revoked, pending, allocated, accepted, ack bool
}

const registry = "registry/fixtures/"
const dynamic = "dynamic/fixtures/"
const integrity = "integrity/fixtures/"

func (s *simulation) move(state string) string { s.state = strings.ToUpper(state); return state }
func (s *simulation) catalog(f files, action string, at time.Time) string {
	bundle := f.obj(registry + "signed-bundle.json")
	switch action {
	case "validate", "publish", "spoof":
		require(detached(bundle, f.obj(registry+"bundle-key.json"), at), "catalog_signature")
		p := bundle["payload"].(object)
		actor := p["publisher"]
		if action == "spoof" {
			actor = p["author"]
		}
		if actor == p["author"] {
			return "denied"
		}
		if action == "validate" {
			return "valid"
		}
		require(s.records == 0, "republication")
		s.records++
		return s.move("published")
	case "ingest", "drift":
		candidate := f.obj(registry + "import-candidate.json")
		require(candidate["trust"] == "untrusted", "candidate")
		if action == "drift" {
			require(s.records == 1 && candidate["descriptor"] != hash("drift"), "drift")
		}
		s.subject = "candidate"
		s.records++
		return s.move("quarantined")
	case "inspect", "discover":
		if s.hidden || s.state != "PUBLISHED" {
			return "empty"
		}
		return "visible"
	case "foreign", "hidden":
		return "invisible"
	case "lose_access":
		s.hidden = true
		return "changed"
	case "project", "invoke":
		if s.hidden || s.state != "PUBLISHED" {
			return "denied"
		}
		return "visible"
	case "revoke":
		require(s.state == "PUBLISHED", "revoke")
		return s.move("revoked")
	case "retry":
		require(s.records > 0, "retry")
		return "replay"
	}
	require(false, "registry_action")
	return ""
}

func (s *simulation) run(f files, action string, at time.Time) string {
	admission := f.obj(dynamic + "signed-admission.json")
	p := admission["payload"].(object)
	switch action {
	case "admit":
		require(s.records == 0 && detached(admission, f.obj(dynamic+"admission-key.json"), at) && p["boundary"] == hash(f.get(dynamic+"boundary.json")), "dynamic_admission")
		s.records++
		s.epoch = 1
		return s.move("admitted")
	case "start", "resume":
		if s.revoked {
			return "denied"
		}
		require(s.state == "ADMITTED" || s.state == "PAUSED", "run_state")
		return s.move("running")
	case "send":
		require(s.state == "RUNNING" && !s.pending, "send")
		s.pending = true
		s.calls++
		return "sent"
	case "crash":
		require(s.pending, "crash")
		return "lost"
	case "lookup":
		require(s.pending && s.calls == 1, "lookup")
		s.pending = false
		return "found"
	case "finish":
		require(!s.pending && s.state == "RUNNING", "unsettled")
		return s.move("completed")
	case "authorize", "amplify", "overdraw":
		d := f.obj(dynamic + "delegation.json")
		a := f.obj(dynamic + "allocation.json")
		require(s.state == "RUNNING" && a["parent"] == hash(p) && a["delegation"] == hash(d) && a["childBoundary"] == hash(d["child"]), "delegation")
		bound := f.obj(dynamic + "boundary.json")
		ask := pointer(d, "/child/limits/tokens").(float64)
		if action == "overdraw" {
			ask = 1001
		}
		if ask > pointer(bound, "/limits/tokens").(float64) || action == "amplify" {
			return "denied"
		}
		require(!s.allocated, "allocation_reuse")
		s.allocated = true
		return "authorized"
	case "retry":
		require(s.allocated || s.calls > 0, "no_receipt")
		return "replay"
	case "pause":
		require(s.state == "RUNNING", "pause")
		s.epoch++
		return s.move("paused")
	case "revise":
		require(pointer(f.obj(dynamic+"revision.json"), "/plan/parent") == p["plan"], "revision")
		s.epoch++
		return s.move("fenced")
	case "stale":
		require(s.epoch > 1, "stale")
		return "discarded"
	case "cancel":
		s.epoch++
		return s.move("cancelling")
	case "revoke":
		s.revoked = true
		return s.move("revoked")
	case "fence":
		require(s.revoked, "fence")
		s.epoch++
		return s.move("fenced")
	case "close":
		require(!s.pending && (s.state == "FENCED" || s.state == "CANCELLING"), "unsafe_close")
		return s.move("cancelled")
	}
	require(false, "dynamic_action")
	return ""
}

func (s *simulation) control(f files, action string, at time.Time) string {
	switch action {
	case "prepare":
		return s.move("host_ready")
	case "delegate":
		a := f.obj(dynamic + "allocation.json")
		require(a["state"] == "AUTHORIZED" && a["delegation"] == hash(f.get(dynamic+"delegation.json")), "allocation")
		s.allocated = true
		return "authorized"
	case "accept":
		require(s.allocated, "acceptance")
		s.accepted = true
		return "edge_stored"
	case "admit":
		require(s.accepted || s.state == "HOST_READY", "admission")
		s.records++
		return s.move("admitted")
	case "dispatch":
		if s.state == "ADMITTED" {
			return s.move("bridge_bound")
		}
		nodes := f.obj(integrity + "two-node.json")["nodes"].([]any)
		require(pointer(nodes, "/1/needs/0") == pointer(nodes, "/0/id"), "dependency")
		return s.move("first_started")
	case "fail":
		require(s.state == "FIRST_STARTED", "first")
		return s.move("first_failed")
	case "first", "second":
		if s.state == "FIRST_FAILED" {
			return s.move("blocked")
		}
		if s.held+600 > 1000 {
			return "denied"
		}
		s.held += 600
		return "reserved"
	case "close":
		require(s.state == "BLOCKED" && s.calls == 0, "dependent")
		return s.move("failed")
	case "wait":
		require(s.held > 0, "wait")
		return s.move("waiting")
	case "hold":
		require(s.state == "BRIDGE_BOUND", "bridge")
		reserve := f.obj(integrity + "reserve.json")
		trace := f.obj(integrity + "lookup-trace.json")
		require(pointer(reserve, "/attribution/op") == trace["op"] && pointer(reserve, "/attribution/caseId") == trace["caseId"], "operation_link")
		s.held = int(reserve["microUSD"].(float64))
		return "reserved"
	case "send":
		if s.revoked {
			return "denied"
		}
		require(s.held > 0 && !s.pending, "send")
		s.pending = true
		s.calls++
		return "sent"
	case "lose":
		require(s.pending, "unknown")
		return "unknown"
	case "lookup":
		require(s.pending && s.calls == 1, "lookup")
		s.pending = false
		return "confirmed"
	case "settle":
		trace := f.obj(integrity + "lookup-trace.json")
		amount := f.obj(integrity + "settle.json")
		require(!s.pending && s.calls == 1 && amount["op"] == trace["op"] && amount["evidence"] == trace["providerReceipt"], "settlement")
		s.used = int(amount["microUSD"].(float64))
		require(s.used <= s.held, "overage")
		s.held = 0
		return s.move("settled")
	case "retry", "duplicate":
		require(s.records > 0, "retry")
		return "replay"
	case "complete":
		require(s.state == "SETTLED", "completion")
		return s.move("completed")
	case "revoke":
		s.revoked = true
		if s.accepted {
			return "ancestor_revoked"
		}
		return "owner_disabled"
	case "fence":
		require(s.revoked && s.calls == 0, "ancestor")
		return s.move("fenced")
	case "tick":
		if s.revoked {
			return s.move("suspended")
		}
		mandate := f.obj(integrity + "schedule-create.json")
		period := time.Duration(mandate["periodSeconds"].(float64)) * time.Second
		require(at.Equal(timestamp(mandate["starts"]).Add(time.Duration(s.records)*period)) && s.state != "ADMITTED", "schedule")
		s.records++
		signed := f.obj(fmt.Sprintf("%stick-%d.json", integrity, s.records))
		require(detached(signed, f.obj(integrity+"tick-key.json"), at) && pointer(signed, "/payload/plan") == mandate["plan"], "tick_signature")
		return s.move("admitted")
	case "finish":
		require(s.state == "ADMITTED", "finish")
		return s.move("completed")
	case "open":
		s.pending = true
		return "uncommitted"
	case "high":
		s.records++
		return "committed"
	case "low":
		require(s.pending, "low")
		s.pending = false
		s.records++
		return "committed"
	case "restart":
		require(s.records == 1 && !s.pending, "late_commit")
		return "pending"
	case "relay":
		require(s.records == 1, "relay")
		s.ack = true
		return "delivered"
	case "ack":
		require(s.records > 0, "ack")
		s.records--
		if s.records == 0 && s.ack {
			s.move("drained")
		}
		return "removed"
	}
	require(false, "integrity_action")
	return ""
}

func replayProfiles(f files, ev object) {
	results := object{}
	for _, profile := range []string{"registry/", "dynamic/", "integrity/"} {
		for _, entry := range f.list(profile + "acceptance/golden-matrix.json") {
			g := entry.(object)
			id := g["id"].(string)
			if profile == "integrity/" && (id == "vendors" || id == "blockedmail") {
				continue
			} // exercised by the isolated example service
			fixture := f.obj(profile + g["path"].(string))
			s := simulation{subject: "bundle"}
			driver := s.catalog
			switch profile {
			case "dynamic/":
				driver = s.run
				s.subject = "run"
			case "integrity/":
				driver = s.control
				s.subject = map[string]string{"lookup": "run1", "child": "run2", "sibling": "root", "dependent": "dependent", "hourly": "hourly", "latequeue": "relay"}[id]
			}
			var rows []object
			var prev any
			for i, v := range fixture["schedule"].([]any) {
				step := v.(object)
				require(step["order"] == float64(i+1), "step_order")
				result := driver(f, step["action"].(string), timestamp(step["at"]))
				require(result == step["expected"], "unexpected_outcome")
				switch result {
				case "lost", "replay", "visible", "valid", "invisible", "empty", "changed":
					continue
				}
				row := object{"seq": len(rows) + 1, "subject": s.subject, "kind": result, "previous": prev, "at": step["at"]}
				rows = append(rows, row)
				prev = hash(row)
			}
			require(hash(rows) == hash(fixture["history"]) && prev == g["tail"] && s.state == fixture["state"], "profile_replay")
			if profile == "integrity/" {
				require(fixture["heldMicroUSD"] == float64(s.held) && fixture["usedMicroUSD"] == float64(s.used) && fixture["providerCalls"] == float64(s.calls), "profile_usage")
			} else {
				require(fixture["recordCount"] == float64(s.records) && fixture["externalCalls"] == float64(s.calls), "profile_calls")
			}
			results[profile+id] = object{"tail": prev, "rows": len(rows), "state": s.state, "providerCalls": s.calls, "held": s.held, "used": s.used}
		}
	}
	require(len(results) == 15, "replay_coverage")
	ev["profileSimulations"] = results
}
