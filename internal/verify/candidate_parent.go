package verify

import (
	"bytes"
	"io"
	"strings"
)

// candidateContracts checks the unmodified spec snapshot against its direct
// parent. The candidate delta and the original edition's independent inputs
// are outside this comparison.
func candidateContracts(f files, parent string, ev object) {
	if parent == "" {
		blocked("parent_required")
	}
	z := archive(parent, editionArchivePin)
	const prefix = "tessora-0.6.1/spec/"
	compared, frozenCompared := 0, 0
	for _, member := range z.File {
		name, ok := strings.CutPrefix(member.Name, prefix)
		if !ok || member.Mode().IsDir() {
			continue
		}
		want := f[name]
		require(want != nil && uint64(len(want)) == member.UncompressedSize64, "direct_parent_mismatch")
		r, err := member.Open()
		require(err == nil, "direct_parent_read")
		data, err := io.ReadAll(r)
		closeErr := r.Close()
		require(err == nil && closeErr == nil, "direct_parent_read")
		require(bytes.Equal(data, want), "direct_parent_mismatch")
		compared++
		if strings.HasPrefix(name, frozen) {
			frozenCompared++
		}
	}
	require(compared == len(f) && compared == 1297 && frozenCompared == 571, "direct_parent_count")
	contractInventory(f, ev)
	ev["directParentSHA256"] = editionArchivePin
	ev["directParentCompared"] = compared
	ev["directParentFrozenCompared"] = frozenCompared
	ev["independentBaselineReverified"] = false
	ev["v055ParentReverified"] = false
}
