package verify

import _ "embed"

const correctionID = "confirm-before-claim-v1"
const correctionPin = "efdc42b1cb6a0028ae9da912a91e8f75d3240ac2d9b5ad0fe009a9b8d5100656"

//go:embed corrections/confirm-before-claim-v1.json
var correctionDocument []byte

// The owner ruling applies only to this precise discrepancy. Keep the
// original observation and run a fresh driver on a separately parsed copy.
// No arbitrary patches, reordering policy or expected rows reach the driver.
func authorizedCorrection(f files, g, original object, id string) object {
	require(digest(correctionDocument) == correctionPin, "correction_pin")
	c := parse(correctionDocument).(object)
	require(id == correctionID && c["id"] == id && c["frozenManifest"] == "sha256:"+digest(f[frozen+"SHA256SUMS"]), "correction_scope")
	require(g["schedule"] == c["schedule"] && g["scheduleDigest"] == c["originalSchedule"] && g["digest"] == c["expectedReplay"], "correction_target")
	require(original["digest"] == c["originalReplay"] && original["firstSequence"] == 11 && original["observedKind"] == "IncidentClaimed" && original["expectedKind"] == "EffectObserved" && original["countersMatch"] == true, "correction_precondition")
	return c
}

func correctedReplay(f files, g, original, ev object, id string) object {
	c := authorizedCorrection(f, g, original, id)
	s := f.obj(frozen + c["schedule"].(string))
	require(hash(s) == c["originalSchedule"], "correction_input")
	steps := s["steps"].([]any)
	copy(steps[5:7], c["steps"].([]any))
	require(hash(s) == c["correctedSchedule"], "correction_output")
	d := intervention{inputs: interventionInputs(f), keys: fixtureKeys(f)}
	d.drive(s)
	observed := d.observation(g)
	ev["scheduleCorrection"] = object{"id": id, "decision": c["decision"], "sha256": correctionPin, "schedule": c["schedule"], "originalSchedule": c["originalSchedule"], "correctedSchedule": c["correctedSchedule"], "observation": observed}
	return observed
}
