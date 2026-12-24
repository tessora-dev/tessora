package verify

import (
	"bytes"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"example.com/tessora/examples/procurement/replay"
)

const candidateDir = "../../profiles/edition-0.6.2"

func TestCandidateEdition(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT")
	}
	// Without Docker an exact match blocks for live evidence. A mismatch still fails.
	for _, tc := range []struct {
		dir, edition, reason string
		exit                 int
	}{
		{"", "0.6.0", "intervention_mismatch", 1},
		{candidateDir, "0.6.2", "replay_unavailable", 2},
	} {
		var out bytes.Buffer
		p := filepath.Join(t.TempDir(), "report.json")
		args := []string{"histories", "--report", p, "--root", root}
		if tc.dir != "" {
			args = append(args, "--candidate", tc.dir)
		}
		code := Run(args, &out, io.Discard, replay.Application())
		if code != tc.exit {
			t.Fatalf("edition %s code %d: %s", tc.edition, code, out.String())
		}
		s := parse(out.Bytes()).(object)
		if s["edition"] != tc.edition || s["reason"] != tc.reason {
			t.Fatal(s)
		}
		ref := s["evidence"].([]any)[0].(string)[7:]
		data, err := os.ReadFile(filepath.Join(filepath.Dir(p), ref+".json"))
		must(t, err)
		if digest(data) != ref {
			t.Fatal("evidence hash")
		}
		ev := parse(data).(object)
		if ev["scheduleCorrection"] != nil {
			t.Fatal("implicit correction")
		}
		if tc.dir != "" {
			m := ev["candidateSimulations"].(object)
			control := ev["parentControl"].(object)
			if len(m) != 19 || m[lostHistory].(object)["match"] != true || control["firstSequence"] != float64(11) || control["match"] != false || ev["frozenSimulations"] != nil {
				t.Fatal("wrong candidate or parent observation")
			}
		}
	}
}

func TestCandidateRejectsMixedInputs(t *testing.T) {
	for _, args := range [][]string{
		{"histories", "--candidate", candidateDir, "--schedule-correction", correctionID},
		{"contracts", "--candidate", candidateDir, "--baseline", "legacy"},
		{"signatures", "--candidate", candidateDir, "--parent", "legacy"},
		{"schemas", "--candidate", ""},
		{"schemas", "--candidate", candidateDir, "--report", filepath.Join(candidateDir, "bad.json")},
	} {
		if args[len(args)-2] != "--report" {
			args = append(args, "--report", filepath.Join(t.TempDir(), "new.json"))
		}
		if got := Run(args, io.Discard, io.Discard); got != 3 {
			t.Fatalf("args %v returned %d", args, got)
		}
	}
}

func TestCandidatePinAndMembers(t *testing.T) {
	delta := readTree(candidateDir)
	candidateMembers(delta)
	for name, data := range delta {
		bad := maps.Clone(delta)
		bad[name] = bytes.Clone(data)
		bad[name][0] ^= 1
		reason := "candidate_member"
		if name == "edition.json" {
			reason = "candidate_manifest"
		}
		fails(t, reason, func() { candidateMembers(bad) })
		delete(bad, name)
		fails(t, "candidate_manifest", func() { candidateMembers(bad) })
	}
	delta["extra.json"] = []byte("{}")
	fails(t, "candidate_manifest", func() { candidateMembers(delta) })
}

func TestCandidateSignaturesNeedIndependentTrust(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT")
	}
	ev := object{}
	got := execute("signatures", options{root: root, candidate: candidateDir}, ev)
	if got != (result{2, "independent_trust_required"}) || ev["signatures"] != 52 || ev["mutations"] != 156 || len(ev["requiredBindings"].(object)) != 23 || ev["trust"] != nil {
		t.Fatalf("unexpected fixture verification %v", got)
	}
}

// These controls use inert fixture material and cannot attest a candidate.
func TestCandidateIssuerBoundary(t *testing.T) {
	for _, path := range []string{"../../README.md", filepath.Join(candidateDir, "edition.json")} {
		o := options{candidate: candidateDir, trust: path, pin: "nonempty"}
		fails(t, "unsafe_trust", func() { trustedKeys(o, nil) })
	}
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT")
	}
	keys := fixtureKeys(readTree(root))
	var values []object
	for _, key := range keys {
		values = append(values, key)
	}
	raw := canon(values)
	path := filepath.Join(t.TempDir(), "fixture-only.json")
	must(t, os.WriteFile(path, raw, 0600))
	o := options{root: root, candidate: candidateDir, trust: path, pin: digest(raw)}
	ev := object{}
	if r := execute("signatures", o, ev); r != (result{2, "candidate_signature_required"}) || ev["candidateSignatureVerified"] != false {
		t.Fatal(r)
	}
	k, err := b64.DecodeString(keys["issuer1"]["x"].(string))
	must(t, err)
	o.issuerKey = hex.EncodeToString(k)
	if r := execute("signatures", o, object{}); r != (result{1, "fixture_issuer"}) {
		t.Fatal(r)
	}
}

func TestCandidateClientSemantics(t *testing.T) {
	raw := readTree(candidateDir)["client.openapi.json"]
	candidateClient(raw)
	for _, field := range []string{"paths", "security", "components", "x-tessora-profile"} {
		broken := parse(raw).(object)
		delete(broken, field)
		fails(t, "candidate_client", func() { candidateClient(canon(broken)) })
	}
}
