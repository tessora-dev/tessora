package verify

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"

	"filippo.io/edwards25519"
)

const invalidCandidateSignature = "candidate_signature_invalid"

func candidateHex(s string, size int) []byte {
	require(len(s) == 2*size, invalidCandidateSignature)
	raw, err := hex.DecodeString(s)
	require(err == nil && hex.EncodeToString(raw) == s, invalidCandidateSignature)
	return raw
}

func candidatePublicKey(encoded string) ed25519.PublicKey {
	key := ed25519.PublicKey(candidateHex(encoded, ed25519.PublicKeySize))
	// Require a canonical issuer public key outside the small-order subgroup.
	point, err := new(edwards25519.Point).SetBytes(key)
	require(err == nil && bytes.Equal(point.Bytes(), key) && new(edwards25519.Point).MultByCofactor(point).Equal(edwards25519.NewIdentityPoint()) == 0, invalidCandidateSignature)
	return key
}

func candidateMessage(pin string) []byte {
	candidateHex(pin, sha256.Size)
	// See design/release-gates/candidate-signing.md. The last LF is signed.
	return []byte("tessora/candidate/v1\n" + candidateEdition + "\n" +
		candidatePin + "\n" + editionArchivePin + "\n" + pin + "\n")
}

// The candidate caller first verifies all independent bindings with signatures
// and excludes the parent fixture registry keys from the issuer role.
func verifyCandidateSignature(o options, ev object) {
	if o.issuerKey == "" || o.attestation == "" || o.pin == "" {
		blocked("candidate_signature_required")
	}
	key := candidatePublicKey(o.issuerKey)
	sig := candidateHex(o.attestation, ed25519.SignatureSize)
	msg := candidateMessage(o.pin)
	require(ed25519.Verify(key, msg, sig), invalidCandidateSignature)
	ev["candidateSignatureVerified"] = true
	ev["issuerKeySHA256"] = digest(key)
	ev["candidateMessageSHA256"] = digest(msg)
}
