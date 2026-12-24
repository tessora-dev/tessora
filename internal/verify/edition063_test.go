package verify

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const dir063 = "../../profiles/edition-0.6.3"

func TestEdition063Isolation(t *testing.T) {
	for _, args := range [][]string{
		{"schemas", "--edition-063", dir063, "--candidate", candidateDir},
		{"schemas", "--candidate", candidateDir, "--edition-063", dir063},
		{"signatures", "--edition-063", dir063, "--parent", "legacy"},
		{"histories", "--edition-063", dir063, "--schedule-correction", correctionID},
		{"contracts", "--edition-063", ""},
	} {
		if code := Run(append(args, "--report", filepath.Join(t.TempDir(), "result.json")), io.Discard, io.Discard); code != 3 {
			t.Fatalf("%v returned %d", args, code)
		}
	}
}

func TestEdition063Preflight(t *testing.T) {
	root, archive := os.Getenv("TESSORA_VERIFY_ROOT"), os.Getenv("TESSORA_ARCHIVE")
	if root == "" || archive == "" {
		t.Skip("requires TESSORA_VERIFY_ROOT and TESSORA_ARCHIVE")
	}
	delta := readTree(dir063)
	trust := filepath.Join(t.TempDir(), "test.json")
	if err := os.WriteFile(trust, delta["registry.json"], 0600); err != nil {
		t.Fatal(err)
	}
	msg, code, reason := PrepareIssuance063(root, archive, dir063, trust, registry063, issuer063)
	if code != 0 || digest(msg) != "29f18004e0808d2b9a2b7e5f9d6b9fcf6f3baa061d10f22ca63cca54c92bcc95" || bytes.Equal(msg, candidateMessage(registry063)) {
		t.Fatal(code, reason)
	}
	for _, tc := range []struct {
		dir, path, pin, key string
		want                int
	}{
		{candidateDir, trust, registry063, issuer063, 1},
		{dir063, trust, registry063, strings.Repeat("1", 64), 1},
		{dir063, trust, manifest063, issuer063, 1},
		{dir063, filepath.Join(dir063, "registry.json"), registry063, issuer063, 1},
		{dir063, "", registry063, issuer063, 2},
	} {
		if raw, n, why := PrepareIssuance063(root, archive, tc.dir, tc.path, tc.pin, tc.key); n != tc.want || len(raw) != 0 {
			t.Fatalf("expected %d got %d %s", tc.want, n, why)
		}
	}
	o := options{is063: true, candidate: dir063, root: root, trust: trust, pin: registry063, issuerKey: issuer063}
	ev := object{}
	if r := execute("signatures", o, ev); r.code != 2 || r.reason != "candidate_signature_required" || ev["candidateSignatureVerified"] != false || ev["legacyIdentityVerified"] != false || ev["signatures"] != 52 || ev["mutations"] != 156 {
		t.Fatal(r)
	}
	o.attestation = strings.Repeat("0", 128)
	if r := execute("signatures", o, object{}); r.code != 1 || r.reason != invalidCandidateSignature {
		t.Fatal(r)
	}
	if raw, n, _ := PrepareIssuance(root, archive, dir063, trust, registry063, issuer063); n != 1 || len(raw) != 0 {
		t.Fatal("accepted new delta in old mode")
	}
}

func TestEdition063PinnedMessageOffline(t *testing.T) {
	o := options{is063: true, pin: registry063}
	d := readTree(dir063)
	if digest(d["edition.json"]) != manifest063 || digest(d["registry.json"]) != registry063 || digest(o.message()) != "29f18004e0808d2b9a2b7e5f9d6b9fcf6f3baa061d10f22ca63cca54c92bcc95" {
		t.Fatal("0.6.3 proposal or signing message drift")
	}
}
