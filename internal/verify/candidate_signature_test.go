package verify

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

func TestCandidateSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Synthetic digest only. No trust document or release credential is used.
	pin := digest([]byte("synthetic candidate signature test"))
	message := strings.Join([]string{"tessora/candidate/v1", "0.6.2", candidatePin, editionArchivePin, pin, ""}, "\n")
	sign := func(s string) string {
		return hex.EncodeToString(ed25519.Sign(priv, []byte(s)))
	}
	key, sig := hex.EncodeToString(pub), sign(message)
	ev := object{}
	verifyCandidateSignature(options{issuerKey: key, attestation: sig, pin: pin}, ev)
	want := object{"candidateSignatureVerified": true, "issuerKeySHA256": digest(pub), "candidateMessageSHA256": digest([]byte(message))}
	if !reflect.DeepEqual(ev, want) {
		t.Fatal("unexpected signature evidence")
	}

	invalid := result{1, "candidate_signature_invalid"}
	missing := result{2, "candidate_signature_required"}
	for _, tc := range []struct {
		name, issuer, signature, trust string
		want                           result
	}{
		{"missing key", "", sig, pin, missing},
		{"missing signature", key, "", pin, missing},
		{"missing pin", key, sig, "", missing},
		{"short key", key[2:], sig, pin, invalid},
		{"short signature", key, sig[2:], pin, invalid},
		{"uppercase key", strings.ToUpper(key), sig, pin, invalid},
		{"uppercase signature", key, strings.ToUpper(sig), pin, invalid},
		{"nonhex", key, "zz" + sig[2:], pin, invalid},
		{"extra newline", key, sig + "\n", pin, invalid},
		{"uninitialized issuer", strings.Repeat("0", 64), sig, pin, invalid},
		{"wrong issuer", hex.EncodeToString(other), sig, pin, invalid},
		{"wrong domain", key, sign(strings.Replace(message, "v1", "v2", 1)), pin, invalid},
		{"wrong edition", key, sign(strings.Replace(message, "0.6.2", "0.6.1", 1)), pin, invalid},
		{"wrong manifest", key, sign(strings.Replace(message, candidatePin, digest(nil), 1)), pin, invalid},
		{"wrong archive", key, sign(strings.Replace(message, editionArchivePin, digest(nil), 1)), pin, invalid},
		{"wrong trust", key, sig, digest(nil), invalid},
		{"uppercase trust", key, sign(strings.Replace(message, pin, strings.ToUpper(pin), 1)), strings.ToUpper(pin), invalid},
		{"missing LF", key, sign(strings.TrimSuffix(message, "\n")), pin, invalid},
		{"prehash", key, sign(digest([]byte(message))), pin, invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := object{}
			defer func() {
				if got := recover(); got != tc.want || len(ev) != 0 {
					t.Fatalf("expected %v and no evidence, got %v and %d fields", tc.want, got, len(ev))
				}
			}()
			verifyCandidateSignature(options{issuerKey: tc.issuer, attestation: tc.signature, pin: tc.trust}, ev)
		})
	}
}
