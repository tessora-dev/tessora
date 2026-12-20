package verify

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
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
	st, err := os.Lstat(o.trust)
	if os.IsNotExist(err) {
		blocked("trust_missing")
	}
	require(err == nil && st.Mode().IsRegular() && resolvedExternal(o.trust, o) != "", "unsafe_trust")
	file, err := os.Open(o.trust)
	if err != nil {
		blocked("trust_missing")
	}
	defer file.Close()
	opened, err := file.Stat()
	require(err == nil && os.SameFile(st, opened), "unsafe_trust")
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	require(err == nil && len(raw) <= limit && digest(raw) == o.pin, "trust_pin")
	pinned := map[string]object{}
	for _, v := range parse(raw).([]any) {
		k := v.(object)
		id := k["kid"].(string)
		require(pinned[id] == nil && keys[id] != nil && hash(keys[id]) == hash(k), "trust_binding")
		pinned[id] = k
	}
	return pinned
}
