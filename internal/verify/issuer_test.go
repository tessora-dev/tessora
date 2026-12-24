package verify

import (
	"archive/zip"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Public test point only. These tests never sign or load a credential.
const testIssuerPoint = "5866666666666666666666666666666666666666666666666666666666666666"

func issuanceText(pin string) string {
	return "tessora/candidate/v1\n0.6.2\n" +
		"c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba\n" +
		"a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a\n" + pin + "\n"
}

func TestIssuanceFormat(t *testing.T) {
	pin := digest([]byte("fixture only"))
	if string(candidateMessage(pin)) != issuanceText(pin) {
		t.Fatal("unexpected signed bytes")
	}
	candidatePublicKey(testIssuerPoint)
	for _, key := range []string{"ff", strings.Repeat("0", 64), "01" + strings.Repeat("00", 31), strings.Repeat("FF", 32)} {
		fails(t, "candidate_signature_invalid", func() { candidatePublicKey(key) })
	}
	fails(t, "candidate_signature_invalid", func() { candidateMessage(strings.ToUpper(pin)) })
}

func rejectIssuance(t *testing.T, o options, want result) {
	t.Helper()
	msg, code, reason := PrepareIssuance(o.root, o.archive, o.candidate, o.trust, o.pin, o.issuerKey)
	if msg != nil || (result{code, reason}) != want {
		t.Fatalf("got %d bytes, %d %s, want nil and %v", len(msg), code, reason, want)
	}
}

func TestPrepareIssuanceRequired(t *testing.T) {
	o := options{}
	rejectIssuance(t, o, result{2, "root_required"})
	o.root = t.TempDir()
	rejectIssuance(t, o, result{2, "parent_required"})
	o.archive = "parent.zip"
	rejectIssuance(t, o, result{2, "candidate_required"})
	o.candidate = t.TempDir()
	rejectIssuance(t, o, result{2, "independent_trust_required"})
	o.trust = "fixture.json"
	rejectIssuance(t, o, result{2, "independent_trust_required"})
	o.trust, o.pin = "", digest(nil)
	rejectIssuance(t, o, result{2, "independent_trust_required"})
	o.trust = "fixture.json"
	rejectIssuance(t, o, result{2, "candidate_signature_required"})
	o.issuerKey = testIssuerPoint
	rejectIssuance(t, o, result{1, "candidate_manifest"})
	o.candidate = candidateDir
	rejectIssuance(t, o, result{1, "edition_manifest"})
}

func TestPrepareIssuanceFixtureOnly(t *testing.T) {
	root, parent := os.Getenv("TESSORA_VERIFY_ROOT"), os.Getenv("TESSORA_ARCHIVE")
	if root == "" || parent == "" {
		t.Skip("set TESSORA_VERIFY_ROOT and TESSORA_ARCHIVE for v0.6.1")
	}
	keys := fixtureKeys(readTree(root))
	var entries []object
	for _, k := range keys {
		entries = append(entries, k)
	}
	raw := canon(entries)
	path := filepath.Join(t.TempDir(), "fixture-only.json")
	must(t, os.WriteFile(path, raw, 0600))
	pin := digest(raw)
	msg, code, reason := PrepareIssuance(root, parent, candidateDir, path, pin, testIssuerPoint)
	if code != 0 || reason != "verified" || string(msg) != issuanceText(pin) {
		t.Fatalf("unexpected issuance result %d %s (%d bytes)", code, reason, len(msg))
	}

	o := options{root: root, archive: parent, candidate: candidateDir, trust: path, pin: pin, issuerKey: testIssuerPoint}
	bad := o
	bad.archive = path
	rejectIssuance(t, bad, result{1, "invalid_zip"})
	bad.archive = filepath.Join(t.TempDir(), "different.zip")
	z, err := os.Create(bad.archive)
	must(t, err)
	w := zip.NewWriter(z)
	_, err = w.Create("different")
	must(t, err)
	must(t, w.Close())
	must(t, z.Close())
	rejectIssuance(t, bad, result{1, "archive_digest"})
	bad = o
	bad.trust = filepath.Join(candidateDir, "edition.json")
	rejectIssuance(t, bad, result{1, "unsafe_trust"})
	bad = o
	bad.pin = digest(nil)
	rejectIssuance(t, bad, result{1, "trust_pin"})
	bad = o
	fixture, err := b64.DecodeString(keys["issuer1"]["x"].(string))
	must(t, err)
	bad.issuerKey = hex.EncodeToString(fixture)
	rejectIssuance(t, bad, result{1, "fixture_issuer"})
	bad.issuerKey = strings.Repeat("0", 64)
	rejectIssuance(t, bad, result{1, "candidate_signature_invalid"})
	must(t, os.WriteFile(path, []byte("[]"), 0600))
	o.pin = digest([]byte("[]"))
	rejectIssuance(t, o, result{1, "untrusted_key"})
}

func TestReadIssuerPolicy(t *testing.T) {
	dir, root, candidate := t.TempDir(), t.TempDir(), t.TempDir()
	raw := []byte("public policy")
	pin := digest(raw)
	read := func(path, p string, want int) {
		t.Helper()
		b, code, reason := ReadIssuerPolicy(path, p, root, candidate)
		if code != want || (code != 0 && b != nil) || (code == 0 && string(b) != string(raw)) {
			t.Fatalf("unexpected policy read %d %s", code, reason)
		}
	}
	file := filepath.Join(dir, "external")
	must(t, os.WriteFile(file, raw, 0600))
	read(file, pin, 0)
	read(file, digest(nil), 1)
	for _, loc := range []string{root, candidate} {
		inside := filepath.Join(loc, "policy")
		must(t, os.WriteFile(inside, raw, 0600))
		read(inside, pin, 1)
	}
	read("issuer_test.go", pin, 1)
	t.Chdir(dir)
	read(file, pin, 1)
}
func TestReadIssuerPolicyLink(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "external")
	link := file + ".link"
	must(t, os.WriteFile(file, []byte("test"), 0600))
	if err := os.Symlink(file, link); err != nil {
		t.Skip(err)
	}
	if b, c, _ := ReadIssuerPolicy(link, digest([]byte("test")), t.TempDir(), t.TempDir()); c != 1 || b != nil {
		t.Fatal("accepted link")
	}
}
