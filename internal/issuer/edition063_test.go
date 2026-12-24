package issuer

import (
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestIssuerPolicy063(t *testing.T) {
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	end := start.Add(24*time.Hour + 125*time.Millisecond)
	raw := strings.Replace(policyTestJSON, "0.6.2", "0.6.3", 1)
	pin := policyTestPin(raw)
	want := Policy{IssuerKey: policyTestKey, TrustSHA256: policyTestTrust, NotBefore: start, NotAfter: end}
	if p, err := ParsePolicy063([]byte(raw), pin, start); err != nil || p != want {
		t.Fatalf("valid policy rejected or changed: %v", err)
	}
	if p, err := ParsePolicy([]byte(raw), pin, start); err == nil || p != (Policy{}) {
		t.Fatal("legacy parser accepted 0.6.3")
	}
	reject := func(body, digest string, at time.Time) {
		t.Helper()
		if p, err := ParsePolicy063([]byte(body), digest, at); err == nil || p != (Policy{}) {
			t.Fatal("invalid policy returned success or partial result")
		}
	}
	reject(raw, "", start)
	reject(raw+"\n", pin, start)
	reject(raw, pin, start.Add(-1))
	reject(raw, pin, end)
	for _, bad := range []string{
		policyTestJSON,
		strings.Replace(raw, "0.6.3", "0.6.4", 1),
		strings.Replace(raw, "issuer/v1", "issuer/v2", 1),
		strings.Replace(raw, "active", "revoked", 1),
		strings.Replace(raw, "{", `{"edition":"0.6.2",`, 1),
		strings.Replace(raw, policyTestKey, strings.Repeat("0", 64), 1),
		strings.Replace(raw, policyTestTrust, strings.ToUpper(policyTestTrust), 1),
	} {
		reject(bad, policyTestPin(bad), start)
	}
}

func TestKeychain063(t *testing.T) {
	var seed [32]byte
	pub := ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey)
	key := hex.EncodeToString(pub)
	manifest, registry := policyTestPin("synthetic edition"), policyTestPin("synthetic registry")
	const parent = "a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a"
	message := func(m, r string) string {
		return strings.Join([]string{"tessora/candidate/v1", "0.6.3", m, parent, r, ""}, "\n")
	}
	msg := message(manifest, registry)
	noAccess := func(int, *[32]byte, *[32]byte) error {
		t.Fatal("invalid request reached item store")
		return nil
	}
	if sig, err := signItem(key, []byte(msg), noAccess); err == nil || sig != "" {
		t.Fatal("legacy signer accepted 0.6.3")
	}
	reject := func(k, body, m, r string) {
		t.Helper()
		if sig, err := signItem063(k, []byte(body), m, r, noAccess); err == nil || sig != "" {
			t.Fatal("invalid signing request accepted")
		}
	}
	for _, bad := range []string{"PENDING", "", strings.Repeat("z", 64), strings.Repeat("A", 64)} {
		reject(key, message(bad, registry), bad, registry)
		reject(key, message(manifest, bad), manifest, bad)
	}
	reject("", msg, manifest, registry)
	for _, bad := range []string{
		agentPrefix + registry + "\n",
		strings.Replace(msg, "0.6.3", "0.6.2", 1),
		strings.Replace(msg, "candidate/v1", "candidate/v2", 1),
		message(registry, registry), message(manifest, manifest),
		strings.Replace(msg, parent, registry, 1),
		strings.ReplaceAll(msg, "\n", "\r\n"), msg[:len(msg)-1], msg + "\n", "",
	} {
		reject(key, bad, manifest, registry)
	}
	item := func(op int, dst, _ *[32]byte) error {
		switch op {
		case readMetadata:
			copy(dst[:], pub)
		case readSecret:
			*dst = seed
		default:
			t.Fatal("unexpected item operation")
		}
		return nil
	}
	sig, err := signItem063(key, []byte(msg), manifest, registry, item)
	raw, decodeErr := hex.DecodeString(sig)
	if err != nil || decodeErr != nil || !ed25519.Verify(pub, []byte(msg), raw) {
		t.Fatalf("synthetic signature failed: %v", err)
	}
}

// Both the offline verifier and the custody boundary must reproduce this
// independently recorded proposal digest without consulting the Keychain.
func TestPinnedEdition063(t *testing.T) {
	msg := "tessora/candidate/v1\n0.6.3\n" + manifest063 + "\n" + editionArchivePin + "\n" + registry063 + "\n"
	if policyTestPin(msg) != "29f18004e0808d2b9a2b7e5f9d6b9fcf6f3baa061d10f22ca63cca54c92bcc95" {
		t.Fatal("0.6.3 signing request drift")
	}
}
