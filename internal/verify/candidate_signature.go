package verify

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"

	"filippo.io/edwards25519"
)

// The candidate caller first verifies all independent bindings with signatures
// and excludes the parent fixture registry keys from the issuer role.
func verifyCandidateSignature(o options, ev object) {
	if o.issuerKey == "" || o.attestation == "" || o.pin == "" {
		blocked("candidate_signature_required")
	}
	const invalid = "candidate_signature_invalid"
	decode := func(s string, size int) []byte {
		require(len(s) == 2*size, invalid)
		raw, err := hex.DecodeString(s)
		require(err == nil && hex.EncodeToString(raw) == s, invalid)
		return raw
	}
	key := ed25519.PublicKey(decode(o.issuerKey, ed25519.PublicKeySize))
	// Require a canonical issuer public key outside the small-order subgroup.
	point, err := new(edwards25519.Point).SetBytes(key)
	require(err == nil && bytes.Equal(point.Bytes(), key) && new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 0, invalid)
	sig := decode(o.attestation, ed25519.SignatureSize)
	decode(o.pin, sha256.Size)

	// See design/release-gates/candidate-signing.md. The last LF is signed.
	msg := []byte("tessora/candidate/v1\n" + candidateEdition + "\n" +
		candidatePin + "\n" + editionArchivePin + "\n" + o.pin + "\n")
	require(ed25519.Verify(key, msg, sig), invalid)
	ev["candidateSignatureVerified"] = true
	ev["issuerKeySHA256"] = digest(key)
	ev["candidateMessageSHA256"] = digest(msg)
}
