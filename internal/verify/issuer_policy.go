package verify

import (
	"os"
	"path/filepath"
	"runtime"
)

// ReadIssuerPolicy applies the same external-file restrictions as the
// independent fixture registry. Only the separately pinned bytes can be used.
func ReadIssuerPolicy(path, pin, root, candidate string) (raw []byte, code int, reason string) {
	defer func() {
		if v := recover(); v != nil {
			raw = nil
			if r, ok := v.(result); ok {
				code, reason = r.code, "issuer_policy_"+r.reason
			} else {
				code, reason = 3, "policy_read_error"
			}
		}
	}()
	if path == "" || pin == "" || root == "" || candidate == "" {
		blocked("inputs_required")
	}
	_, source, _, ok := runtime.Caller(0)
	require(ok && filepath.IsAbs(source), "checkout_required")
	o := options{root: root, candidate: candidate, baseline: filepath.Clean(filepath.Join(filepath.Dir(source), "../..")), trust: path, pin: pin}
	// Limit issuance to the build checkout, including package test directories.
	dir, err := os.Getwd()
	require(err == nil, "checkout_required")
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		} else {
			require(os.IsNotExist(err), "checkout_required")
		}
		next := filepath.Dir(dir)
		require(next != dir, "checkout_required")
		dir = next
	}
	actual, err := os.Stat(dir)
	require(err == nil, "checkout_required")
	expected, err := os.Stat(o.baseline)
	require(err == nil && os.SameFile(expected, actual), "checkout_required")
	st := snapshotTrustFile(path)
	resolved := resolvedExternal(path, o)
	require(resolved != "", "unsafe_path")
	return readTrustInput(o, resolved, st), 0, "verified"
}
