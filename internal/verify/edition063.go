package verify

import "bytes"

// ADR 004 pins this reissue only. A changed registry needs a new proposal.
const manifest063 = "2a8ba9765158c6b3deb7629e85df4f635c1b85fc77e9fbb187da8dac2c8d3e7d"
const registry063 = "d312fa8d0f77fd744229de0f70e0c259e87162d81ad7ac6d71aabc83b7a283a7"
const issuer063 = "84052528206864fa40396861c6878255dd59337111dca5d715c670e6fc5b07be"

func (o options) edition() string {
	if o.is063 {
		return "0.6.3"
	}
	return candidateEdition
}
func (o options) scope(s string) string {
	if o.is063 && s == "signatures" {
		return "reissued_fixture_signatures_and_delta_attestation"
	}
	return candidateScope(s)
}
func (o options) snapshot(parent files, ev object) files {
	if !o.is063 {
		return candidateSnapshot(parent, o.delta, ev)
	}
	d := o.delta
	require(len(d) == 6 && digest(d["edition.json"]) == manifest063, "candidate_manifest")
	ed := d.obj("edition.json")
	require(ed["edition"] == "0.6.3" && ed["predecessorManifestSHA256"] == candidatePin && ed["parentSha256"] == editionArchivePin && ed["parentManifestSHA256"] == manifestPin, "candidate_parent")
	members := ed["members"].(object)
	require(len(members) == 5, "candidate_scope")
	for _, n := range []string{historyMatrix, lostSchedule, "client.openapi.json", "registry.json", "envelopes.json"} {
		require(d[n] != nil && digest(d[n]) == members[n], "candidate_member")
	}
	inputs := overlayCandidate(parent, d, ev)
	ev["candidateManifest"] = manifest063
	ev["predecessorManifest"] = candidatePin
	return inputs
}
func (o options) message() []byte {
	if !o.is063 {
		return candidateMessage(o.pin)
	}
	require(o.pin == registry063, "reissue_pin")
	return []byte("tessora/candidate/v1\n0.6.3\n" + manifest063 + "\n" + editionArchivePin + "\n" + registry063 + "\n")
}
func (o options) checkSignatures(f files, ev object) {
	if !o.is063 {
		signatures(f, o, ev)
		return
	}
	verifyLegacyCorpus(f, ev)
	verifyReissue(f, o.delta["registry.json"], o.delta["envelopes.json"], ev)
	if o.trust == "" || o.pin == "" {
		blocked("independent_trust_required")
	}
	require(o.pin == registry063, "reissue_pin")
	raw, code, _ := ReadIssuerPolicy(o.trust, o.pin, o.root, o.candidate)
	if code != 0 {
		panic(result{code, "registry_input"})
	}
	require(bytes.Equal(raw, o.delta["registry.json"]), "registry_mismatch")
	ev["trust"] = o.pin
	if o.issuerKey == "" {
		blocked("candidate_signature_required")
	}
	require(o.issuerKey == issuer063, "reissue_issuer")
	pub := b64.EncodeToString(candidatePublicKey(o.issuerKey))
	for _, entry := range parse(raw).([]any) {
		require(entry.(object)["x"] != pub, "fixture_issuer")
	}
}
