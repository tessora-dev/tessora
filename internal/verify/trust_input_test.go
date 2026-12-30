package verify

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Empty arrays exercise file intake only. No signer is provisioned.
func TestTrustInputHardLink(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "edition")
	must(t, os.Mkdir(root, 0700))
	src := filepath.Join(root, "keys.json")
	raw := []byte("[]")
	must(t, os.WriteFile(src, raw, 0600))
	path := filepath.Join(dir, "outside.json")
	must(t, os.Link(src, path))
	fails(t, "unsafe_trust", func() { trustedKeys(options{root: root, trust: path, pin: digest(raw)}, nil) })
}

func TestTrustInputPin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "public.json")
	raw := append([]byte("[]"), bytes.Repeat([]byte(" "), (1<<20)-2)...)
	must(t, os.WriteFile(path, raw, 0600))
	o := options{root: t.TempDir(), trust: path, pin: digest(raw)}
	if got := trustedKeys(o, nil); len(got) != 0 {
		t.Fatal("unexpected binding")
	}
	for _, pin := range []string{strings.ToUpper(o.pin), o.pin + " ", digest([]byte("[]"))} {
		o.pin = pin
		fails(t, "trust_pin", func() { trustedKeys(o, nil) })
	}
	raw = append(raw, '\n')
	must(t, os.WriteFile(path, raw, 0600))
	o.pin = digest(raw)
	fails(t, "trust_pin", func() { trustedKeys(o, nil) })
}

func TestTrustInputReplacement(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "public.json")
	raw := []byte("[]")
	o := options{root: t.TempDir(), trust: path, pin: digest(raw)}
	must(t, os.WriteFile(path, raw, 0600))
	old := snapshotTrustFile(path)
	resolved := resolvedExternal(path, o)
	moved := path + ".old"
	must(t, os.Rename(path, moved))
	must(t, os.Symlink(moved, path))
	fails(t, "unsafe_trust", func() { readTrustInput(o, resolved, old) })
	replacement := path + ".new"
	must(t, os.WriteFile(replacement, raw, 0600))
	must(t, os.Rename(replacement, path))
	fails(t, "unsafe_trust", func() { readTrustInput(o, resolved, old) })
}

// Do not let a previous comparison populate a lazy Windows file ID.
func TestTrustInputSameSizeReplacement(t *testing.T) {
	path := filepath.Join(t.TempDir(), "public.json")
	raw := []byte("[]")
	o := options{root: t.TempDir(), trust: path, pin: digest(raw)}
	must(t, os.WriteFile(path, raw, 0600))
	old := snapshotTrustFile(path)
	resolved := resolvedExternal(path, o)
	must(t, os.Rename(path, path+".old"))
	must(t, os.WriteFile(path, raw, 0600))
	fails(t, "unsafe_trust", func() { readTrustInput(o, resolved, old) })
}

func TestTrustInputMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing")
	for _, tc := range []struct{ path, pin, reason string }{
		{"", "", "independent_trust_required"},
		{path, "", "independent_trust_required"},
		{"", digest(nil), "independent_trust_required"},
		{path, digest(nil), "trust_missing"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			defer func() {
				if got := recover(); got != (result{2, tc.reason}) {
					t.Fatalf("expected BLOCKED %s, got %v", tc.reason, got)
				}
			}()
			trustedKeys(options{trust: tc.path, pin: tc.pin}, nil)
		})
	}
}

func TestTrustInputReject(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "edition")
	must(t, os.Mkdir(root, 0700))
	path := filepath.Join(dir, "public.json")
	o := options{root: root, trust: path, pin: digest(nil)}
	for input, reason := range map[string]string{
		"[] []":                        "invalid_json",
		"{}":                           "invalid_shape",
		"[null]":                       "invalid_shape",
		"[{}]":                         "invalid_shape",
		`[{"kid":"unknown"}]`:          "trust_binding",
		`[{"kid":"a","k\u0069d":"b"}]`: "duplicate_key",
	} {
		raw := []byte(input)
		must(t, os.WriteFile(path, raw, 0600))
		o.pin = digest(raw)
		fails(t, reason, func() { trustedKeys(o, nil) })
	}
	alias := filepath.Join(dir, "alias")
	must(t, os.Symlink(root, alias))
	inside := filepath.Join(root, "inside.json")
	must(t, os.Rename(path, inside))
	must(t, os.Symlink(inside, path))
	for _, p := range []string{dir, path, inside, filepath.Join(alias, "inside.json")} {
		o.trust = p
		fails(t, "unsafe_trust", func() { trustedKeys(o, nil) })
	}
}

// Check the public request against this edition. No test verifies the
// inheritance column: that needs the v0.5.5 parent archive, which the project does not hold.
func TestSigningRequestEdition(t *testing.T) {
	root := os.Getenv("TESSORA_VERIFY_ROOT")
	if root == "" {
		t.Skip("set TESSORA_VERIFY_ROOT")
	}
	ev := object{}
	if got := execute("signatures", options{root: root}, ev); got != (result{2, "independent_trust_required"}) || ev["trust"] != nil {
		t.Fatal(got)
	}
	bindings := ev["requiredBindings"].(object)
	keys := fixtureKeys(readTree(root))
	raw, err := os.ReadFile("../../design/release-gates/Signing-request.md")
	must(t, err)
	_, table, ok := strings.Cut(string(raw), "|---|---|---|---|---|\n")
	rows := strings.Split(strings.TrimSuffix(table, "\n"), "\n")
	if !ok || len(bindings) != 23 || len(rows) != len(bindings) {
		t.Fatal("issuer checklist length")
	}
	seen := map[string]bool{}
	for _, row := range rows {
		cols := strings.Split(row, " | ")
		if len(cols) != 5 {
			t.Fatal("invalid issuer checklist row")
		}
		id := strings.TrimPrefix(cols[0], "| ")
		entry, ok := bindings[id].(object)
		if !ok || seen[id] {
			t.Fatal("unexpected or duplicate binding")
		}
		seen[id] = true
		use, ok := keys[id]["use"].(string)
		if !ok {
			use = "-"
		}
		if cols[1] != entry["typ"] || cols[2] != use || "sha256:"+strings.TrimSuffix(cols[4], " |") != entry["jwkDigest"] {
			t.Fatal("issuer checklist drift", id)
		}
	}
}
