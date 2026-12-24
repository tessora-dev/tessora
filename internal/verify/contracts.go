package verify

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func safe(p string) bool { return p != "." && fs.ValidPath(p) && !strings.ContainsAny(p, "\\:\x00") }
func readTree(root string) files {
	st, err := os.Lstat(root)
	if os.IsNotExist(err) {
		blocked("input_missing")
	}
	require(err == nil && st.IsDir(), "unsafe_root")
	f := files{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		name, _ := filepath.Rel(root, path)
		name = filepath.ToSlash(name)
		require(d.Type().IsRegular() && safe(name), "unsafe_member")
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f[name] = b
		return nil
	})
	if err != nil {
		panic(result{3, "read_error"})
	}
	return f
}
func manifest(f files, prefix string) int {
	raw := f[prefix+"SHA256SUMS"]
	require(len(raw) > 0, "manifest_missing")
	seen := map[string]bool{"SHA256SUMS": true}
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		sum, p, ok := strings.Cut(line, "  ")
		require(ok && safe(p) && !seen[p], "manifest_path")
		require(f[prefix+p] != nil && digest(f[prefix+p]) == sum, "member_digest")
		seen[p] = true
	}
	for p := range f {
		if strings.HasPrefix(p, prefix) {
			require(seen[strings.TrimPrefix(p, prefix)], "extra_member")
		}
	}
	return len(seen)
}

const editionArchivePin = "a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a"

// Parse and authenticate one snapshot, even if the path is replaced.
func archive(name, pin string) *zip.Reader {
	raw, err := os.ReadFile(name)
	if os.IsNotExist(err) {
		blocked("archive_missing")
	}
	require(err == nil, "invalid_zip")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require(err == nil, "invalid_zip")
	seen := map[string]bool{}
	for _, file := range z.File {
		p := strings.TrimSuffix(file.Name, "/")
		require(safe(p) && !seen[p] && (file.Mode().IsRegular() || file.Mode().IsDir()), "archive_path")
		seen[p] = true
	}
	require(digest(raw) == pin, "archive_digest")
	return z
}
func contractInventory(f files, ev object) object {
	for path, b := range f {
		if strings.HasSuffix(path, ".json") {
			parse(b)
		}
	}
	require(manifest(f, "") == 1297 && manifest(f, frozen) == 571, "member_count")
	ed := f.obj("edition.json")
	require(ed["edition"] == "0.6.0" && ed["parentSha256"] == parentPin, "edition_pin")
	for path, pin := range ed["pins"].(object) {
		require(safe(path) && digest(f[path]) == pin, "profile_pin")
	}
	cases, operations, paths := 0, 0, 0
	for i, p := range profiles {
		name := strings.TrimSuffix(p, "/")
		if i == 0 {
			name = "m2"
		}
		counts := ed["inventory"].(object)[name].(object)
		for k, file := range map[string]string{"cases": "scenarios", "negative": "negative", "goldens": "golden-matrix"} {
			n := len(f.list(p + "acceptance/" + file + ".json"))
			require(float64(n) == counts[k], "acceptance_count")
			if k == "cases" {
				cases += n
			}
		}
		n := len(f.list(p + "contracts/authority.json"))
		operations += n
		require(float64(n) == counts["operations"], "authority_count")
		paths += len(f.obj(p + "contracts/openapi.json")["paths"].(object))
	}
	require(paths == 67 && cases == 212 && operations == 69 && len(f.list("engineering/tickets.json")) == 18 && len(f.list(frozen+"planning/readiness.json")) == 32 && len(f.list(frozen+"contracts/authority-matrix.json")) == 36, "inventory_count")
	require(len(f.obj(frozen+"contracts/nats-operations.json")) == 16 && len(f.list(frozen+"bridge/authority.json")) == 6 && len(f.list(frozen+"bridge/acceptance.json")) == 6 && len(f.list(frozen+"acceptance/scenarios.json")) == 227, "frozen_inventory")
	ev["bridgeOperations"] = 6
	ev["natsOperations"] = 16
	ev["coreCases"] = 227
	ev["profileCases"] = cases
	ev["profileOperations"] = operations
	ev["paths"] = paths
	require(digest(f[frozen+"SHA256SUMS"]) == frozenPin, "frozen_manifest")
	require(digest(f["SHA256SUMS"]) == manifestPin, "edition_manifest")
	ev["frozenCommitments"] = 571
	return ed
}

func contracts(f files, o options, ev object) {
	ed := contractInventory(f, ev)
	if o.archive != "" {
		archive(o.archive, editionArchivePin)
	}
	if o.parent != "" {
		archive(o.parent, ed["parentSha256"].(string))
	}
	if o.baseline == "" {
		blocked("baseline_required")
	}
	a, _ := os.Stat(filepath.Join(o.root, frozen))
	b, err := os.Stat(o.baseline)
	if err != nil || os.SameFile(a, b) {
		blocked("independent_baseline_required")
	}
	baseline := readTree(o.baseline)
	require(len(baseline) == 571, "baseline_count")
	for p, v := range baseline {
		require(f[frozen+p] != nil && bytes.Equal(v, f[frozen+p]), "frozen_mismatch")
	}
	ev["baselineCompared"] = 571
	if o.parent == "" {
		blocked("parent_required")
	}
	if o.archive == "" {
		blocked("archive_required")
	}
}
