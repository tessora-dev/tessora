package issuer

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"
)

// Synthetic public point and digest only.
const (
	policyTestKey   = "c9a3f86aae465f0e56513864510f3997561fa2c9e85ea21dc2292309f3cd6022"
	policyTestTrust = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	policyTestStart = "2026-12-24T00:00:00Z"
	policyTestEnd   = "2026-12-25T00:00:00.125Z"
	policyTestJSON  = `{"schema":"tessora/issuer/v1","edition":"0.6.2","issuerKey":"` + policyTestKey +
		`","trustSHA256":"` + policyTestTrust + `","notBefore":"` + policyTestStart +
		`","notAfter":"` + policyTestEnd + `","status":"active"}`
)

func policyTestPin(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func TestIssuerPolicyWindow(t *testing.T) {
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	end := start.Add(24*time.Hour + 125*time.Millisecond)
	pin := policyTestPin(policyTestJSON)
	p, err := ParsePolicy([]byte(policyTestJSON), pin, start)
	if err != nil || p != (Policy{IssuerKey: policyTestKey, TrustSHA256: policyTestTrust, NotBefore: start, NotAfter: end}) {
		t.Fatalf("unexpected policy or error: %v", err)
	}
	for _, tc := range []struct {
		now   time.Time
		valid bool
	}{
		{start.Add(-1), false}, {start, true}, {end.Add(-1), true}, {end, false}, {end.Add(1), false},
	} {
		got, err := ParsePolicy([]byte(policyTestJSON), pin, tc.now)
		if p.ValidAt(tc.now) != tc.valid || (err == nil) != tc.valid || (!tc.valid && got != (Policy{})) {
			t.Errorf("at %v want valid=%t, err=%v", tc.now, tc.valid, err)
		}
	}
}

func TestIssuerPolicyPin(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	pin := policyTestPin(policyTestJSON)
	for _, bad := range []string{"", pin[1:], "z" + pin[1:], pin + " ", strings.ToUpper(pin), policyTestTrust, policyTestPin(policyTestJSON + "\n")} {
		if _, err := ParsePolicy([]byte(policyTestJSON), bad, now); err == nil {
			t.Error("accepted invalid or mismatched policy pin")
		}
	}
}

func TestIssuerPolicyRejectsPinnedMutations(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, old, replacement string }{
		{"missing", `,"status":"active"`, ""},
		{"extra", "}", `,"more":"yes"}`},
		{"duplicate", "{", `{"status":"revoked",`},
		{"escaped duplicate", "{", `{"st\u0061tus":"active",`},
		{"alias", "issuerKey", "IssuerKey"},
		{"unknown field", "notAfter", "expires"},
		{"trailing object", "}", "} {}"},
		{"trailing garbage", "}", "} !"},
		{"truncated", "}", ""},
		{"array", policyTestJSON, "[" + policyTestJSON + "]"},
		{"null", `"active"`, "null"},
		{"number", `"active"`, "1"},
		{"boolean", `"active"`, "true"},
		{"nested", `"active"`, "{}"},
		{"schema", "issuer/v1", "issuer/v2"},
		{"edition", "0.6.2", "0.6.1"},
		{"revoked", "active", "revoked"},
		{"status", "active", "ACTIVE"},
		{"digest case", policyTestTrust, strings.ToUpper(policyTestTrust)},
		{"digest length", policyTestTrust, policyTestTrust[2:]},
		{"digest syntax", policyTestTrust, "zz" + policyTestTrust[2:]},
		{"key case", policyTestKey, strings.ToUpper(policyTestKey)},
		{"key length", policyTestKey, policyTestKey[2:]},
		{"key syntax", policyTestKey, "zz" + policyTestKey[2:]},
		{"small order", policyTestKey, strings.Repeat("0", 64)},
		{"identity", policyTestKey, "01" + strings.Repeat("0", 62)},
		{"off curve", policyTestKey, "02" + strings.Repeat("0", 62)},
		{"noncanonical", policyTestKey, "f0" + strings.Repeat("ff", 30) + "7f"},
		{"offset", policyTestStart, "2026-12-24T00:00:00+00:00"},
		{"hour width", policyTestStart, "2026-12-24T0:00:00Z"},
		{"calendar", policyTestStart, "2026-02-30T00:00:00Z"},
		{"comma", policyTestEnd, "2026-12-25T00:00:00,1Z"},
		{"precision", policyTestEnd, "2026-12-25T00:00:00.1234567891Z"},
		{"empty window", policyTestEnd, policyTestStart},
		{"reversed", policyTestEnd, "2026-12-23T00:00:00Z"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(policyTestJSON, tc.old, tc.replacement, 1)
			if raw == policyTestJSON {
				t.Fatal("mutation did not apply")
			}
			if p, err := ParsePolicy([]byte(raw), policyTestPin(raw), now); err == nil || p != (Policy{}) {
				t.Fatal("mutation returned success or partial policy")
			}
		})
	}
}
