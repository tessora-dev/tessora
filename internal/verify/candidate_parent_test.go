package verify

import (
	"archive/zip"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestCandidateParentRequired(t *testing.T) {
	for _, path := range []string{"", filepath.Join(t.TempDir(), "missing.zip")} {
		func() {
			defer func() {
				r, ok := recover().(result)
				if !ok || r.code != 2 {
					t.Fatalf("expected BLOCKED for %q, got %v", path, r)
				}
			}()
			candidateContracts(nil, path, object{})
		}()
	}
}

func TestCandidateParentInvalid(t *testing.T) {
	for _, tc := range []struct {
		reason string
		names  []string
	}{
		{"archive_digest", []string{"tessora-0.6.1/spec/edition.json"}},
		{"archive_path", []string{"outside", "outside"}},
		{"archive_path", []string{"../outside"}},
		{"archive_path", []string{"alias/", "alias"}},
	} {
		path := filepath.Join(t.TempDir(), "parent.zip")
		out, err := os.Create(path)
		must(t, err)
		w := zip.NewWriter(out)
		for _, name := range tc.names {
			_, err = w.Create(name)
			must(t, err)
		}
		must(t, w.Close())
		must(t, out.Close())
		fails(t, tc.reason, func() { candidateContracts(nil, path, object{}) })
	}
}

func TestCandidateParentEdition(t *testing.T) {
	root, parent := os.Getenv("TESSORA_VERIFY_ROOT"), os.Getenv("TESSORA_ARCHIVE")
	if root == "" || parent == "" {
		t.Skip("set TESSORA_VERIFY_ROOT and TESSORA_ARCHIVE for v0.6.1")
	}
	f := readTree(root)
	ev := object{}
	candidateContracts(f, parent, ev)
	if ev["directParentSHA256"] != editionArchivePin || ev["directParentCompared"] != 1297 ||
		ev["directParentFrozenCompared"] != 571 || ev["profileCases"] != 212 ||
		ev["baselineCompared"] != nil || ev["independentBaselineReverified"] != false ||
		ev["v055ParentReverified"] != false {
		t.Fatalf("unexpected direct parent evidence %v", ev)
	}
	for _, name := range []string{"edition.json", frozen + "SHA256SUMS"} {
		changed := maps.Clone(f)
		changed[name] = append([]byte(nil), f[name]...)
		changed[name][0] ^= 1
		fails(t, "direct_parent_mismatch", func() { candidateContracts(changed, parent, object{}) })
		delete(changed, name)
		fails(t, "direct_parent_mismatch", func() { candidateContracts(changed, parent, object{}) })
	}
	// A readable ZIP with identical members but different bytes is not the parent.
	raw, err := os.ReadFile(parent)
	must(t, err)
	altered := filepath.Join(t.TempDir(), "altered.zip")
	must(t, os.WriteFile(altered, append(raw, 0), 0600))
	fails(t, "archive_digest", func() { candidateContracts(f, altered, object{}) })

	extra := maps.Clone(f)
	extra["extra"] = []byte{}
	fails(t, "direct_parent_count", func() { candidateContracts(extra, parent, object{}) })
	runSuite(t, "contracts", root, 2, "baseline_required", "--archive", parent)
	runSuite(t, "contracts", root, 1, "archive_digest", "--parent", parent)
}
