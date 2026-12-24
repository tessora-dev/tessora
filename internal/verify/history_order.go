package verify

import (
	"bytes"
	"maps"
)

// Both schedules are parsed independently. Compare a disposable copy, never
// supply a transformed schedule or a golden row to either driver.
func historySteps(before, after, ruling object) object {
	a, b := before["steps"].([]any), after["steps"].([]any)
	require(len(a) == len(b) && len(a) >= 7, "history_order_steps")
	for i, action := range []string{"claimIncident", "lookupReply"} {
		step := a[5+i].(object)
		require(step["atMs"] == float64(4000) && step["order"] == float64(6+i) && step["action"] == action, "history_order_tie")
	}
	want := parse(canon(before)).(object)
	steps := want["steps"].([]any)
	steps[5], steps[6] = steps[6], steps[5]
	steps[5].(object)["order"], steps[6].(object)["order"] = 6, 7
	require(hash(want) == hash(after) && hash(b[5:7]) == hash(ruling["steps"]), "history_order_steps")
	return object{"before": a[5:7], "after": b[5:7]}
}

func historyEvents(strict, corrected []object, golden []any) []object {
	require(len(strict) == 17 && hash(corrected) == hash(golden) && len(golden) == len(strict), "history_order_rows")
	var delta []object
	for i := 10; i <= 11; i++ {
		row := strict[i]
		actual := pointer(row, "/event/kind")
		expected := pointer(golden[i], "/event/kind")
		require(actual == []string{"IncidentClaimed", "EffectObserved"}[i-10] &&
			expected == []string{"EffectObserved", "IncidentClaimed"}[i-10], "history_order_kind")
		delta = append(delta, object{"sequence": i + 1, "eventId": row["eventId"], "observedKind": actual,
			"expectedKind": expected, "correctedKind": pointer(corrected[i], "/event/kind")})
	}
	for i, raw := range strict {
		row := maps.Clone(raw)
		if i == 10 || i == 11 {
			// IDs and envelope fields stay in place. Only the event moves.
			row["event"] = strict[10+11-i]["event"]
		}
		require(hash(row) == hash(golden[i]), "history_order_envelope")
	}
	return delta
}

func historyOrder(base, inputs files, g, original, ruling object) object {
	before, after := base.obj(frozen+lostSchedule), inputs.obj(frozen+lostSchedule)
	steps := historySteps(before, after, ruling)
	require(bytes.Equal(base[frozen+lostHistory], inputs[frozen+lostHistory]), "history_order_golden")
	strict := intervention{inputs: interventionInputs(base), keys: fixtureKeys(base)}
	corrected := intervention{inputs: interventionInputs(inputs), keys: fixtureKeys(inputs)}
	strict.drive(before)
	corrected.drive(after)
	golden := base.list(frozen + lostHistory)
	events := historyEvents(strict.rows, corrected.rows, golden)
	actual, replay := strict.observation(g), corrected.observation(g)
	checkHistoryObservations(original, replay, ruling)
	require(hash(actual) == hash(strictObservation(original)), "history_order_control")
	return object{"history": lostHistory, "steps": steps, "events": events, "goldenDigest": hash(golden),
		"strictDigest": actual["digest"], "correctedReplay": replay, "correctionSHA256": correctionPin,
		"originalSchedule": hash(before), "correctedSchedule": hash(after)}
}

// The comparator appends these fields only to a failed observation.
func strictObservation(control object) object {
	raw := maps.Clone(control)
	for _, key := range []string{"expectedDigest", "firstSequence", "observedKind", "expectedKind"} {
		delete(raw, key)
	}
	return raw
}

func checkHistoryObservations(control, replay, ruling object) {
	require(control["expectedDigest"] == ruling["expectedReplay"] && control["digest"] == ruling["originalReplay"] &&
		control["match"] == false && control["countersMatch"] == true, "history_order_control")
	want := strictObservation(control)
	want["digest"], want["match"] = ruling["expectedReplay"], true
	require(hash(want) == hash(replay), "history_order_replay")
}
