package verify

import (
	"maps"
	"os"
	"testing"
)

// Archived observations are evidence of earlier simulations only.
func TestHistoryOrderArchives(t *testing.T) {
	read := func(path string) object {
		b, err := os.ReadFile("../../design/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return parse(b).(object)
	}
	profile := read("stabilization/evidence/profile.json")
	ev := profile["evidence"].(object)
	control := ev["strictControl"].(object)
	replay := ev["profileInterventions"].(object)[lostHistory].(object)
	for _, dir := range []string{"stabilization/evidence/", "release-gates/evidence/"} {
		summary := read(dir + "histories.json")
		ref := summary["evidence"].([]any)[0].(string)
		if len(ref) != 71 || !safe(ref[7:]) {
			t.Fatal("invalid evidence ref")
		}
		raw, err := os.ReadFile("../../design/" + dir + ref[len("sha256:"):] + ".json")
		if err != nil || "sha256:"+digest(raw) != ref || summary["status"] != "FAIL" || summary["exit"] != float64(1) {
			t.Fatal("lost strict failure or evidence", dir, err)
		}
		data := parse(raw).(object)
		if hash(data["frozenSimulations"].(object)[lostHistory]) != hash(control) {
			t.Fatal("strict drift", dir)
		}
		if dir == "release-gates/evidence/" && hash(data["scheduleCorrection"].(object)["observation"]) != hash(replay) {
			t.Fatal("diagnostic drift")
		}
	}
	ruling := parse(correctionDocument).(object)
	checkHistoryObservations(control, replay, ruling)
	for _, key := range []string{"writes", "commits", "human", "lookups", "exits", "digest", "match", "countersMatch",
		"tail", "states", "rows", "automatic", "adoptions"} {
		bad := maps.Clone(replay)
		bad[key] = nil
		fails(t, "history_order_replay", func() { checkHistoryObservations(control, bad, ruling) })
	}
	if profile["releaseEligible"] != false || control["firstSequence"] != float64(11) ||
		control["observedKind"] != "IncidentClaimed" || control["expectedKind"] != "EffectObserved" ||
		control["match"] != false || control["digest"] != ruling["originalReplay"] ||
		control["expectedDigest"] != ruling["expectedReplay"] || replay["digest"] != ruling["expectedReplay"] || replay["match"] != true {
		t.Fatal("lost event 11 discrepancy or corrected digest")
	}
	for _, observation := range []object{control, replay} {
		for key, want := range (object{"rows": 17, "writes": 1, "commits": 1, "lookups": 1, "human": 2, "exits": 1, "automatic": 0, "adoptions": 0, "countersMatch": true}) {
			if hash(observation[key]) != hash(want) {
				t.Fatal(key, observation[key])
			}
		}
	}
}

func TestHistoryOrderSteps(t *testing.T) {
	after := readTree("../../profiles/history-v1").obj(lostSchedule)
	before := parse(canon(after)).(object)
	a := before["steps"].([]any)
	a[5], a[6] = a[6], a[5]
	a[5].(object)["order"], a[6].(object)["order"] = float64(6), float64(7)
	ruling := parse(correctionDocument).(object)
	historySteps(before, after, ruling)
	if hash(before) != ruling["originalSchedule"] || hash(after) != ruling["correctedSchedule"] {
		t.Fatal("schedule drift")
	}
	for _, key := range []string{"actor", "payloadRef", "action", "order", "atMs"} {
		bad := parse(canon(after)).(object)
		bad["steps"].([]any)[5].(object)[key] = nil
		fails(t, "history_order_steps", func() { historySteps(before, bad, ruling) })
	}
	bad := maps.Clone(ruling)
	bad["steps"] = a[5:7]
	fails(t, "history_order_steps", func() { historySteps(before, after, bad) })
	after["eventIds"].([]any)[0] = "extra change"
	fails(t, "history_order_steps", func() { historySteps(before, after, ruling) })
	a[5].(object)["atMs"] = float64(3999)
	fails(t, "history_order_tie", func() { historySteps(before, after, ruling) })
}

func TestHistoryOrderEvents(t *testing.T) {
	// Synthetic envelopes exercise the comparator without a spec archive.
	strict, corrected := make([]object, 17), make([]object, 17)
	for i := range strict {
		kind := "other"
		if i == 10 {
			kind = "EffectObserved"
		}
		if i == 11 {
			kind = "IncidentClaimed"
		}
		corrected[i] = object{"eventId": i, "event": object{"kind": kind}}
		strict[i] = maps.Clone(corrected[i])
	}
	strict[10]["event"], strict[11]["event"] = strict[11]["event"], strict[10]["event"]
	golden := parse(canon(corrected)).([]any)
	delta := historyEvents(strict, corrected, golden)
	if len(delta) != 2 || delta[0]["sequence"] != 11 || delta[1]["sequence"] != 12 || delta[1]["correctedKind"] != "IncidentClaimed" {
		t.Fatal(delta)
	}
	for _, i := range []int{0, 10, 11, 16} {
		strict[i]["eventId"] = -1
		fails(t, "history_order_envelope", func() { historyEvents(strict, corrected, golden) })
		strict[i]["eventId"] = i
	}
	strict[11]["event"] = object{"kind": "other"}
	fails(t, "history_order_kind", func() { historyEvents(strict, corrected, golden) })
	golden[0].(object)["seq"] = 99
	fails(t, "history_order_rows", func() { historyEvents(strict, corrected, golden) })
}
