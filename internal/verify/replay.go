package verify

import (
	"strings"
	"time"
)

// Replay inputs are strictly smaller than the test fixture. No expected
// field, prior observed row or golden matrix entry is visible to step.
type machine struct {
	reference                                object
	plan, proof, command, session, admission string
	expires, clock                           time.Time
	generation, period, slot                 float64
	revoked, settled                         bool
	held                                     map[string]float64
	seen                                     map[float64]bool
	limit                                    float64
	sends                                    int
	report                                   object
}

func timestamp(x any) time.Time {
	at, e := time.Parse(time.RFC3339, x.(string))
	require(e == nil, "clock")
	return at
}
func ceiling(i object) object {
	out := object{}
	for _, k := range []string{"tokens", "microUSD", "calls"} {
		out[k] = min(i["profile"].(object)[k].(float64), i["boundary"].(object)[k].(float64), i["upstream"].(object)[k].(float64))
	}
	return out
}
func (m *machine) step(action string, i object) string {
	switch action {
	case "compile":
		require(i["language"] == "dataflow-1", "language")
		m.plan = hash(i)
		m.reference = pointer(i, "/edges/0/reference").(object)
		return "compiled"
	case "commit", "substitute":
		if i["plan"] != m.plan || i["generation"] != float64(1) || hash(m.report) != i["artifact"] || m.proof != "" && m.proof != hash(i) {
			return "denied"
		}
		m.proof = hash(i)
		return "recorded"
	case "dispatch":
		require(m.proof != "" && hash(i["proofs"]) == hash([]string{m.proof}) && i["plan"] == m.plan && i["input"] == hash(object{m.reference["field"].(string): pointer(m.report, m.reference["pointer"].(string))}), "resolution")
		m.command = hash(i)
		return "resolved"
	case "open":
		c := ceiling(i)
		require(hash(c) == hash(i["effective"]), "limit")
		m.limit = c["tokens"].(float64)
		m.held = map[string]float64{}
		m.seen = map[float64]bool{}
		return "funded"
	case "reserve":
		leaf := i["leaf"].(string)
		op := i["op"].(float64)
		units := i["tokens"].(float64)
		require(!m.seen[op] && units > 0 && (leaf == "parent" || leaf == "left" || leaf == "right"), "reserve")
		m.seen[op] = true
		if m.held["parent"]+units > m.limit || leaf != "parent" && m.held[leaf]+units > 200 {
			return "denied"
		}
		m.held["parent"] += units
		if leaf != "parent" {
			m.held[leaf] += units
		}
		return "reserved"
	case "prepare":
		m.expires = timestamp(i["expires"])
		m.clock = timestamp(i["created"])
		require(m.clock.Before(m.expires), "expiry")
		return "prepared"
	case "advance":
		m.clock = timestamp(i["now"])
		require(!m.clock.Before(m.expires), "expiry")
		return "expired"
	case "admit":
		if !m.expires.IsZero() && !m.clock.Before(m.expires) {
			return "denied"
		}
		m.admission = hash(i["payload"])
		return "admitted"
	case "revoke":
		require(i["admission"] == m.admission, "admission")
		m.revoked = true
		return "revoked"
	case "attempt", "send":
		require(i["admission"] == m.admission, "admission")
		if m.revoked {
			return "denied"
		}
		require(m.command == "", "duplicate")
		m.command = hash(i)
		m.session = i["op"].(string)
		m.sends++
		return "sent"
	case "reply":
		require(m.sends == 1 && m.command == hash(i), "reply")
		return "lost"
	case "retry":
		require(m.command == hash(i), "receipt")
		return "replay"
	case "lookup":
		require(m.sends == 1 && i["op"] == m.session && i["provider"] == "confirmed", "lookup")
		m.settled = true
		return "settled"
	case "lease", "replace", "late":
		generation := i["generation"].(float64)
		session := i["session"].(string)
		if generation < m.generation && session != m.session {
			return "discarded"
		}
		require(generation > m.generation, "lease")
		initial := m.generation == 0
		m.generation, m.session = generation, session
		if initial {
			return "leased"
		}
		return "fenced"
	case "start":
		m.period = i["period"].(float64)
		require(m.period > 0, "period")
		return "active"
	case "wake", "tick":
		slot := i["slot"].(float64)
		require(slot == m.slot+1, "slot")
		m.slot = slot
		elapsed := i["elapsed"].(float64)
		if elapsed >= (slot+1)*m.period {
			return "skipped"
		}
		require(elapsed >= slot*m.period, "future")
		return "admitted"
	}
	require(false, "unsupported_replay")
	return ""
}
func replayEngineering(f files, ev object) {
	observations := object{}
	for _, entry := range f.list("engineering/acceptance/golden-matrix.json") {
		g := entry.(object)
		id := g["id"].(string)
		fixture := f.obj("engineering/" + g["path"].(string))
		m := machine{}
		switch id {
		case "typed", "artifact-drift":
			m.report = pointer(f.obj(eng+"research.json"), "/branches/0/report").(object)
			if id == "artifact-drift" {
				m.plan = hash(f.get(eng + "flow.json"))
			}
		case "redelivery":
			m.admission = hash(pointer(f.obj(eng+"research.json"), "/revisedAdmission/payload"))
		}
		var actual []object
		var prev any
		for _, item := range fixture["schedule"].([]any) {
			step := item.(object)
			input := step["input"].(object)
			outcome := m.step(step["action"].(string), input)
			require(outcome == step["expected"], "replay_outcome")
			if outcome == "lost" || outcome == "replay" {
				continue
			}
			row := object{"kind": outcome, "seq": len(actual) + 1, "previous": prev, "at": step["at"], "input": hash(input)}
			actual = append(actual, row)
			prev = hash(row)
		}
		require(hash(actual) == hash(fixture["history"]) && prev == g["tail"] && float64(len(actual)) == g["rows"], "replay_history")
		if id == "redelivery" {
			require(m.sends == 1 && m.settled, "provider_count")
		}
		if id == "revoked" {
			require(m.revoked && m.sends == 0, "provider_count")
		}
		if id == "ceiling" {
			require(m.held["parent"] == 300 && m.held["left"] == 100 && m.held["right"] == 100, "meter_count")
		}
		observations[id] = object{"tail": prev, "rows": len(actual), "sends": m.sends, "holds": m.held}
	}
	require(len(observations) == 8, "replay_coverage")
	ev["engineeringReplay"] = observations
}

// Service-level rejection follows successful validation against the same
// structural schema as the positive control.
func semantic(f files, kind string, i object) string {
	switch kind {
	case "resolution":
		if hash(i["proofs"]) != hash([]string{hash(f.get(eng + "provenance.json"))}) {
			return "/proofs"
		}
	case "provenance":
		if i["generation"] != f.obj(eng + "resolution.json")["generation"] {
			return "/generation"
		}
	case "estimate":
		m := i["maximum"].(object)
		n := float64(len(f.obj(eng + "research.json")["branches"].([]any)))
		if m["microUSD"] != 200*n || m["tokens"] != 200*n || m["calls"] != n {
			return "/maximum"
		}
	case "ceiling":
		if hash(ceiling(i)) != hash(i["effective"]) {
			return "/effective"
		}
	case "layout":
		if i["plan"] != hash(f.get(eng+"flow.json")) {
			return "/plan"
		}
	case "reference":
		s := f.obj("fixtures/tool-output-shape.json")
		for _, k := range strings.Split(strings.TrimPrefix(i["pointer"].(string), "/"), "/") {
			next, ok := s["properties"].(object)[k].(object)
			if !ok {
				return "/pointer"
			}
			s = next
		}
	case "research":
		if i["workflowRelease"] != hash(f.get(eng+"release.json")) {
			return "/workflowRelease"
		}
	}
	return ""
}
