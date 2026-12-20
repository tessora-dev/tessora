package verify

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestScheduleCorrection(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	t.Setenv("PATH", t.TempDir())
	for _, trial := range []struct {
		flags   []string
		blocker string
	}{
		{[]string{"--sandbox", "docker-local"}, "missing_docker"},
		{[]string{"--schedule-correction", correctionID}, "replay_unavailable"},
		{[]string{"--schedule-correction", correctionID, "--sandbox", "docker-local"}, "missing_docker"},
	} {
		ev := runSuite(t, "histories", root, 1, "intervention_mismatch", trial.flags...)
		if ev["blocker"] != trial.blocker || ev["replay"] != "PARTIAL" {
			t.Fatal("lost live blocker", ev["blocker"])
		}
	}
	runSuite(t, "histories", root, 1, "intervention_mismatch")
	if Run([]string{"histories", "--root", root, "--schedule-correction", "other", "--report", filepath.Join(t.TempDir(), "report")}, io.Discard, io.Discard) != 3 {
		t.Fatal("unknown correction accepted")
	}

	f := readTree(root)
	ev := object{}
	if !replayInterventions(f, ev, correctionID) {
		t.Fatal("corrected replay failed")
	}
	name := "examples/history-publish-lost.json"
	original := ev["frozenSimulations"].(object)[name].(object)
	observed := ev["scheduleCorrection"].(object)["observation"].(object)
	if original["match"] != false || observed["match"] != true || observed["writes"] != 1 || observed["commits"] != 1 || observed["lookups"] != 1 || observed["exits"] != 1 || observed["rows"] != 17 {
		t.Fatal("lost observations", original, observed)
	}
	if replayInterventions(f, object{}, "") {
		t.Fatal("correction leaked into strict inputs")
	}

	matrixPath := frozen + "acceptance/golden-matrix.json"
	matrix := f.list(matrixPath)
	for _, row := range matrix {
		g := row.(object)
		if g["file"] != name {
			continue
		}
		for _, field := range []string{"digest", "countersMatch", "firstSequence", "expectedKind", "observedKind"} {
			changed := maps.Clone(original)
			delete(changed, field)
			fails(t, "correction_precondition", func() { correctedReplay(f, g, changed, object{}, correctionID) })
		}
		bad := maps.Clone(g)
		bad["digest"] = "changed"
		fails(t, "correction_target", func() { correctedReplay(f, bad, original, object{}, correctionID) })
		path := frozen + g["schedule"].(string)
		changed := maps.Clone(f)
		schedule := f.obj(path)
		schedule["origin"] = "2026-12-19T00:00:01Z"
		changed[path] = canon(schedule)
		fails(t, "correction_input", func() { correctedReplay(changed, g, original, object{}, correctionID) })
	}
	// The owner decision cannot absorb any other case's mismatch.
	matrix[0].(object)["digest"] = "other"
	f[matrixPath] = canon(matrix)
	if replayInterventions(f, object{}, correctionID) {
		t.Fatal("unrelated mismatch waived")
	}
}

// Use an ephemeral copy solely for verifier plumbing tests. This is never
// an independent anchor and no reports from this test are release evidence.
func TestFixtureTrust(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT to extracted spec")
	}
	f := readTree(root)
	keys := fixtureKeys(f)
	var doc []object
	for _, id := range slices.Sorted(maps.Keys(keys)) {
		doc = append(doc, keys[id])
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "keys.json")
	check := func(raw []byte, code int, reason string) {
		t.Helper()
		must(t, os.WriteFile(path, raw, 0600))
		runSuite(t, "signatures", root, code, reason, "--trust", path, "--trust-sha256", digest(raw))
	}
	raw := canon(doc)
	check(raw, 0, "verified")
	runSuite(t, "signatures", root, 2, "independent_trust_required", "--trust", path)
	runSuite(t, "signatures", root, 2, "independent_trust_required", "--trust-sha256", digest(raw))
	runSuite(t, "signatures", root, 1, "trust_pin", "--trust", path, "--trust-sha256", digest(nil))
	runSuite(t, "signatures", root, 1, "unsafe_trust", "--trust", filepath.Join(root, "fixtures/public-keys.json"), "--trust-sha256", digest(f["fixtures/public-keys.json"]))
	link := filepath.Join(dir, "link")
	must(t, os.Symlink(path, link))
	runSuite(t, "signatures", root, 1, "unsafe_trust", "--trust", link, "--trust-sha256", digest(raw))
	check([]byte(`[{"kid":"one","kid":"two"}]`), 1, "duplicate_key")
	check(canon(append(doc, doc[0])), 1, "trust_binding")
	check(canon(slices.DeleteFunc(slices.Clone(doc), func(k object) bool { return k["kid"] == "release60" })), 1, "untrusted_key")
	// A partial document must name all missing roles once, even when
	// several signatures use one issuer. Never fill gaps from the edition.
	partial := canon(slices.DeleteFunc(slices.Clone(doc), func(k object) bool {
		return k["kid"] == "release60" || k["kid"] == "research60"
	}))
	must(t, os.WriteFile(path, partial, 0600))
	ev := object{}
	got := execute("signatures", options{root: root, trust: path, pin: digest(partial)}, ev)
	missing, _ := ev["missingKeyIDs"].([]string)
	if got != (result{1, "untrusted_key"}) || !slices.Equal(missing, []string{"release60", "research60"}) || ev["trust"] != nil {
		t.Fatalf("partial trust verdict %v, missing %v", got, missing)
	}
	for _, field := range []string{"d", "alg", "typ", "x", "kid"} {
		bad := slices.Clone(doc)
		bad[0] = maps.Clone(doc[0])
		bad[0][field] = "unexpected"
		check(canon(bad), 1, "trust_binding")
	}
	parent := os.Getenv("TESSORA_PARENT")
	if parent != "" {
		runSuite(t, "signatures", root, 2, "independent_trust_required", "--parent", parent)
		f[frozen+"bridge/public-key.json"] = nil
		fails(t, "parent_key_drift", func() { checkParentKeys(f, parent) })
	}
}

func TestParentCoverage(t *testing.T) {
	key := object{"kid": "required", "typ": "purpose"}
	parent := map[string]object{"required": key, "unused": {"kid": "unused"}}
	required := object{"required": object{"jwkDigest": hash(key)}, "new": object{"jwkDigest": hash(key)}}
	if got := coveredKeyIDs(parent, required); !slices.Equal(got, []string{"required"}) {
		t.Fatalf("unexpected inherited IDs %v", got)
	}
	delete(required, "required")
	if got := coveredKeyIDs(parent, required); len(got) != 0 {
		t.Fatalf("counted unused keys %v", got)
	}
	required["required"] = object{"jwkDigest": hash(object{"kid": "required", "typ": "other"})}
	fails(t, "parent_binding_drift", func() { coveredKeyIDs(parent, required) })
}

// The issuer handoff must cover the exact required keys, without including
// public key material that could be copied back as a trust document.
func TestSigningRequest(t *testing.T) {
	root, parent := os.Getenv("TESSORA_VERIFY_ROOT"), os.Getenv("TESSORA_PARENT")
	if root == "" || parent == "" {
		t.Skip("set TESSORA_VERIFY_ROOT and TESSORA_PARENT")
	}
	ev := object{}
	if got := execute("signatures", options{root: root, parent: parent}, ev); got != (result{2, "independent_trust_required"}) {
		t.Fatal(got)
	}
	keys := fixtureKeys(readTree(root))
	bindings := ev["requiredBindings"].(object)
	inherited := ev["inheritedKeyIDs"].([]string)
	var want []string
	for _, id := range slices.Sorted(maps.Keys(bindings)) {
		key := keys[id]
		use, ok := key["use"].(string)
		if !ok {
			use = "-"
		}
		previous := "no"
		if slices.Contains(inherited, id) {
			previous = "yes"
		}
		want = append(want, fmt.Sprintf("| %s | %s | %s | %s | %s |", id, key["typ"], use, previous, digest(canon(key))))
	}
	raw, err := os.ReadFile("../../design/release-gates/Signing-request.md")
	must(t, err)
	_, table, ok := strings.Cut(string(raw), "|---|---|---|---|---|\n")
	if !ok || len(want) != 23 || table != strings.Join(want, "\n")+"\n" {
		t.Fatal("issuer checklist drift")
	}
}

func TestHistoryVerdictPrecedence(t *testing.T) {
	for _, tc := range []struct {
		match, corrected bool
		live, want       result
	}{
		{false, false, result{2, "missing_docker"}, result{1, "intervention_mismatch"}},
		{true, true, result{2, "missing_docker"}, result{1, "intervention_mismatch"}},
		{true, false, result{2, "missing_docker"}, result{2, "missing_docker"}},
		{false, false, result{3, "driver_failure"}, result{3, "driver_failure"}},
		{true, true, result{}, result{1, "strict_mismatch_correction_matched"}},
		{true, false, result{}, result{0, "verified"}},
	} {
		ev := object{}
		check := func() (r result) {
			defer func() {
				if p := recover(); p != nil {
					r = p.(result)
				}
			}()
			return finishHistories(tc.match, tc.corrected, ev, func() {
				if tc.live.code != 0 {
					panic(tc.live)
				}
			})
		}
		if got := check(); got != tc.want {
			t.Fatalf("%+v: got %v", tc, got)
		}
		if tc.live.code == 2 && tc.want.code == 1 && ev["blocker"] != tc.live.reason {
			t.Fatal("dropped blocker")
		}
	}
}
