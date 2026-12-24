package verify

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

const parentPin = "230ddea700d2b0d3d59d62e014d551299d85312e9aa2b3ba97efa49cde8fb194"

// Match the exact inherited documents in a separately supplied, pinned
// archive. Continuity is useful for review but never authorizes a signer.
func checkParentKeys(f files, path string) files {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		blocked("archive_missing")
	}
	require(err == nil && digest(raw) == parentPin, "archive_digest")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require(err == nil, "invalid_zip")
	parent := files{}
	for _, name := range []string{
		"fixtures/public-keys.json", "registry/fixtures/bundle-key.json",
		"dynamic/fixtures/admission-key.json", "integrity/fixtures/bridge-key.json",
		"integrity/fixtures/tick-key.json", "integrity/fixtures/host-key.json",
		frozen + "examples/fixture-keys.json", frozen + "bridge/public-key.json",
	} {
		r, err := z.Open("tessora-0.5.5/" + name)
		require(err == nil, "parent_key_missing")
		data, err := io.ReadAll(r)
		r.Close()
		require(err == nil && bytes.Equal(f[name], data), "parent_key_drift")
		parent[name] = data
	}
	return parent
}

// Count each required kid once, matching the normalized public binding
// (including purpose). Unused parent keys contribute no coverage.
func coveredKeyIDs(parent map[string]object, required object) []string {
	ids := []string{}
	for id, binding := range required {
		key, ok := parent[id]
		if !ok {
			continue
		}
		require(hash(key) == binding.(object)["jwkDigest"], "parent_binding_drift")
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Match the complete public binding, including the purpose and any use
// constraint. Never accept additional fields or substitute a bundled key
// for one missing from the operator's trust set.
func trustedKeys(o options, keys map[string]object) map[string]object {
	if o.trust == "" || o.pin == "" {
		blocked("independent_trust_required")
	}
	if o.candidate != "" {
		_, source, _, ok := runtime.Caller(0)
		require(ok && filepath.IsAbs(source), "checkout_required")
		// Candidate trust must also be independent of the build checkout.
		o.baseline = filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	}
	st := snapshotTrustFile(o.trust)
	path := resolvedExternal(o.trust, o)
	require(path != "", "unsafe_trust")
	raw := readTrustInput(o, path, st)
	pinned := map[string]object{}
	entries, ok := parse(raw).([]any)
	require(ok, "invalid_shape")
	for _, v := range entries {
		k, ok := v.(object)
		require(ok, "invalid_shape")
		id, ok := k["kid"].(string)
		require(ok, "invalid_shape")
		require(pinned[id] == nil && keys[id] != nil && hash(keys[id]) == hash(k), "trust_binding")
		pinned[id] = k
	}
	return pinned
}

func snapshotTrustFile(path string) os.FileInfo {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		blocked("trust_missing")
	}
	// Windows loads the file ID lazily. Capture it before resolving and reopening the path.
	require(err == nil && st.Mode().IsRegular() && os.SameFile(st, st), "unsafe_trust")
	return st
}

// A second name could be inside the edition. Reject ambiguous provenance
// even when the supplied directory itself resolves outside the edition.
func checkTrustFile(info os.FileInfo) {
	require(info.Mode().IsRegular(), "unsafe_trust")
	require(info.Size() >= 0 && info.Size() <= trustLimit, "trust_pin")
}

const trustLimit = 1 << 20

func readTrustInput(o options, path string, expected os.FileInfo) []byte {
	checkTrustFile(expected)
	// Do not follow a swapped leaf or wait for a writer on a substituted FIFO.
	file, err := openTrustFile(path)
	if os.IsNotExist(err) {
		blocked("trust_missing")
	}
	require(err == nil, "unsafe_trust")
	defer file.Close()
	check := func() {
		opened, err := file.Stat()
		require(err == nil && os.SameFile(expected, opened), "unsafe_trust")
		checkTrustFile(opened)
		require(singleTrustLink(file, opened), "unsafe_trust")
		require(resolvedExternal(o.trust, o) == path, "unsafe_trust")
		current, err := os.Lstat(o.trust)
		require(err == nil && os.SameFile(opened, current), "unsafe_trust")
	}
	check()
	raw, err := io.ReadAll(io.LimitReader(file, trustLimit+1))
	check()
	require(err == nil && len(raw) <= trustLimit && int64(len(raw)) == expected.Size() && digest(raw) == o.pin, "trust_pin")
	return raw
}
