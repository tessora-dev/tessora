package verify

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"runtime"

	"example.com/tessora/internal/verify/driver"
)

const (
	historyProfileID  = "history-v1"
	historyProfilePin = "08e48f377c3ec3edff3ea477e5faf61f99189f7dd82649987fb6850e01cbe6d1"
	historyMatrix     = "acceptance/golden-matrix.json"
	lostSchedule      = "acceptance/schedules/history-publish-lost.json"
	lostHistory       = "examples/history-publish-lost.json"
)

// profileInputs validates a separately published input set before replay.
// Neither the original tree nor the golden event stream is writable here.
func profileInputs(f, profile files, ev object) files {
	require(manifest(f, "") == 1297 && digest(f["SHA256SUMS"]) == manifestPin, "edition_manifest")
	require(manifest(f, frozen) == 571 && digest(f[frozen+"SHA256SUMS"]) == frozenPin, "frozen_manifest")
	require(len(profile) == 3 && digest(profile["profile.json"]) == historyProfilePin, "history_profile_pin")
	p := profile.obj("profile.json")
	require(p["id"] == historyProfileID && p["specManifestSHA256"] == manifestPin && p["frozenManifestSHA256"] == frozenPin && p["correctionSHA256"] == correctionPin, "history_profile_base")
	changes := p["replacements"].(object)
	require(len(changes) == 2, "history_profile_scope")
	inputs := maps.Clone(f)
	for name, kind := range map[string]string{historyMatrix: "golden-matrix", lostSchedule: "intervention-schedule"} {
		binding := changes[name].(object)
		require(digest(f[frozen+name]) == binding["originalSHA256"] && digest(profile[name]) == binding["replacementSHA256"], "history_profile_member")
		schema, err := compile(f.get(frozen + "contracts/" + kind + ".schema.json"))
		require(err == nil && schema.Validate(profile.get(name)) == nil, "history_profile_schema")
		inputs[frozen+name] = profile[name]
	}

	// The frozen control must still reproduce exactly the one known failure.
	control := object{}
	require(!replayInterventions(f, control, ""), "history_profile_stale")
	observations := control["frozenSimulations"].(object)
	for name, raw := range observations {
		require(raw.(object)["match"] == (name != lostHistory), "history_profile_control")
	}
	original := observations[lostHistory].(object)
	ev["historyOrder"] = checkHistoryDelta(f, inputs, original, p["decision"].(string))
	ev["profileSHA256"] = historyProfilePin
	ev["decision"] = p["decision"]
	ev["replacements"] = changes
	ev["strictControl"] = original
	return inputs
}

// Compare parsed content independently of the file pins. The only allowed
// matrix edit is a commitment to the separately supplied schedule.
func checkHistoryDelta(base, inputs files, original object, decision string) object {
	expected := base.list(frozen + historyMatrix)
	var target, ruling object
	for _, v := range expected {
		g := v.(object)
		if g["file"] != lostHistory {
			continue
		}
		c := authorizedCorrection(base, g, original, correctionID)
		require(target == nil && c["decision"] == decision && g["schedule"] == lostSchedule, "history_profile_target")
		target, ruling = g, c
		require(hash(base.get(frozen+lostSchedule)) == c["originalSchedule"] && hash(inputs.get(frozen+lostSchedule)) == c["correctedSchedule"], "history_profile_schedule")
		g["scheduleDigest"] = c["correctedSchedule"]
	}
	require(target != nil && hash(expected) == hash(inputs.get(frozen+historyMatrix)), "history_profile_matrix")
	return historyOrder(base, inputs, target, original, ruling)
}

// CheckHistoryProfile has a distinct command and report. It never emits
// an edition PASS, consumes a trust input or changes the W07 aggregate.
func CheckHistoryProfile(args []string, out, stderr io.Writer, apps ...driver.Profile) int {
	o := options{apps: apps}
	flags := flag.NewFlagSet("check-history-profile", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&o.root, "root", "", "authenticated spec directory")
	flags.StringVar(&o.historyProfile, "profile", "", "separate history-v1 directory")
	flags.StringVar(&o.report, "report", "", "new profile report outside both inputs")
	flags.StringVar(&o.driver, "sandbox", "", "docker-local for isolated service observations")
	var dest *reportTarget
	if flags.Parse(args) == nil && flags.NArg() == 0 && o.historyProfile != "" && o.root != "" {
		dest = o.openReport()
	}
	if dest == nil {
		fmt.Fprintln(stderr, "invalid profile arguments or unsafe report destination")
		return 3
	}
	defer dest.dir.Close()
	ev := object{"command": "tessora check-history-profile", "version": verifierVersion, "phase": "offline", "clock": "fixture", "seed": 0, "environment": runtime.GOOS + "/" + runtime.GOARCH + " " + runtime.Version()}
	r := execute("histories", o, ev)
	if rows, ok := ev["frozenSimulations"]; ok {
		ev["profileInterventions"] = rows
		delete(ev, "frozenSimulations")
	}
	if r.code == 0 {
		r.reason = "profile_matched"
	} else {
		// A malformed input can supply a case label before authentication.
		delete(ev, "case")
	}
	report := object{"profile": historyProfileID, "outcome": []string{"MATCH", "MISMATCH", "BLOCKED", "BLOCKED"}[r.code], "exit": r.code, "reason": r.reason, "releaseEligible": false, "evidence": ev}
	data, err := json.Marshal(report)
	data = append(data, '\n')
	if err != nil || dest.writeReport(data) != nil {
		fmt.Fprintln(stderr, "cannot create profile report")
		return 3
	}
	fmt.Fprintf(out, "%s %s %s sha256:%s\n", historyProfileID, report["outcome"], r.reason, digest(data))
	return r.code
}
