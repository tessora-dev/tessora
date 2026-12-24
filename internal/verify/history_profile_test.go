package verify

import (
	"bytes"
	"maps"
	"os"
	"testing"
)

func TestHistoryProfileConflict(t *testing.T) {
	fails(t, "profile_conflict", func() {
		histories(files{}, object{}, options{historyProfile: "unused", correction: correctionID})
	})
}

func TestHistoryProfile(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	base := readTree(root)
	profile := readTree("../../profiles/history-v1")
	ev := object{}
	inputs := profileInputs(base, profile, ev)
	strict := ev["strictControl"].(object)
	if strict["match"] != false || strict["human"] != 2 {
		t.Fatal("lost strict control", strict)
	}
	// Prove the only change to the schedule is transposing the two inputs.
	orig := base.obj(frozen + lostSchedule)
	steps := orig["steps"].([]any)
	steps[5], steps[6] = steps[6], steps[5]
	steps[5].(object)["order"] = float64(6)
	steps[6].(object)["order"] = float64(7)
	if !bytes.Equal(canon(orig), canon(inputs.get(frozen+lostSchedule))) {
		t.Fatal("unexpected schedule delta")
	}
	if len(inputs) != len(base) {
		t.Fatal("changed file set")
	}
	for name, raw := range base {
		changed := name == frozen+lostSchedule || name == frozen+historyMatrix
		if changed == bytes.Equal(inputs[name], raw) {
			t.Fatal("unexpected byte delta", name)
		}
	}

	// Reuse the ordinary driver on the published schedule. No correction flag.
	if !replayInterventions(inputs, ev, "") || ev["scheduleCorrection"] != nil {
		t.Fatal("profile required a correction")
	}
	order := ev["historyOrder"].(object)
	diagnostic := object{}
	if !replayInterventions(base, diagnostic, correctionID) {
		t.Fatal("diagnostic correction diverged")
	}
	profileResult := ev["frozenSimulations"].(object)[lostHistory]
	if hash(order["correctedReplay"]) != hash(profileResult) ||
		hash(diagnostic["scheduleCorrection"].(object)["observation"]) != hash(profileResult) {
		t.Fatal("independent corrected observations diverged")
	}
	replay := intervention{inputs: interventionInputs(inputs), keys: fixtureKeys(inputs)}
	replay.drive(inputs.obj(frozen + lostSchedule))
	rows := base.list(frozen + lostHistory)
	if len(replay.rows) != 17 || !bytes.Equal(canon(replay.rows), canon(rows)) ||
		pointer(replay.rows[10], "/event/body/state") != "CONFIRMED" ||
		pointer(replay.rows[10], "/event/body/version") != 5 ||
		pointer(replay.rows[11], "/event/kind") != "IncidentClaimed" ||
		pointer(replay.rows[12], "/event/kind") != "IncidentResolved" ||
		replay.attempts != 1 || replay.commits != 1 || replay.lookups != 1 || replay.human != 2 || replay.exits != 1 {
		t.Fatal("confirmation, incident or counters changed")
	}
	if replayInterventions(base, object{}, "") {
		t.Fatal("profile leaked into strict replay")
	}

	for _, name := range []string{"profile.json", historyMatrix, lostSchedule, "examples/history-publish-lost.json"} {
		t.Run(name, func(t *testing.T) {
			edited := maps.Clone(profile)
			edited[name] = append(bytes.Clone(edited[name]), ' ')
			why := "history_profile_member"
			if name == "profile.json" || name == lostHistory {
				why = "history_profile_pin"
			}
			fails(t, why, func() { profileInputs(base, edited, object{}) })
		})
	}
	// Exercise semantic checks independently of the raw byte pins.
	decision := ev["decision"].(string)
	swappedBack := maps.Clone(inputs)
	swappedBack[frozen+lostSchedule] = base[frozen+lostSchedule]
	fails(t, "history_profile_schedule", func() { checkHistoryDelta(base, swappedBack, strict, decision) })
	for _, field := range []string{"digest", "humanCommands", "scheduleDigest"} {
		edited := maps.Clone(inputs)
		matrix := inputs.list(frozen + historyMatrix)
		for _, v := range matrix {
			row := v.(object)
			if row["file"] == lostHistory {
				switch field {
				case "digest":
					row[field] = strict["digest"]
				case "humanCommands":
					row[field] = 1
				case "scheduleDigest":
					row[field] = strict["digest"]
				}
			}
		}
		edited[frozen+historyMatrix] = canon(matrix)
		fails(t, "history_profile_matrix", func() { checkHistoryDelta(base, edited, strict, decision) })
	}
	unrelated := maps.Clone(inputs)
	rows2 := inputs.list(frozen + historyMatrix)
	rows2[0].(object)["rows"] = 0
	unrelated[frozen+historyMatrix] = canon(rows2)
	fails(t, "history_profile_matrix", func() { checkHistoryDelta(base, unrelated, strict, decision) })
	badBase := maps.Clone(base)
	badBase[frozen+lostHistory] = append(bytes.Clone(badBase[frozen+lostHistory]), ' ')
	fails(t, "member_digest", func() { profileInputs(badBase, profile, object{}) })
}
