package verify

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"time"
)

// ReissueFixtures creates detached test vectors only. It conveys no human
// consent, external receipt, issuer authority or independent registry approval.
func ReissueFixtures(root string) (registry, envelopes []byte, err error) {
	defer func() {
		if p := recover(); p != nil {
			registry, envelopes = nil, nil
			err = errors.New("fixture reissue failed")
			if r, ok := p.(result); ok {
				err = errors.New(r.reason)
			}
		}
	}()
	require(root != "", "root_required")
	f := readTree(root)
	verifyLegacyCorpus(f, object{})
	legacy := fixtureKeys(f)
	samples := fixtureSamples()
	ids := reissueIDs(samples)
	keys := map[string]ed25519.PrivateKey{}
	defer func() {
		for _, k := range keys {
			clear(k)
		}
	}()
	var entries, rows []object
	for _, id := range ids {
		pub, secret, e := ed25519.GenerateKey(rand.Reader)
		require(e == nil, "fixture_generation")
		keys[id] = secret
		k := maps.Clone(legacy[id])
		k["x"] = b64.EncodeToString(pub)
		entries = append(entries, k)
	}
	for _, trial := range samples {
		header := object{"alg": "EdDSA", "kid": trial.kid, "typ": legacy[trial.kid]["typ"]}
		protected := b64.EncodeToString(canon(header))
		payload := trial.original(f)["payload"]
		sig := ed25519.Sign(keys[trial.kid], []byte(protected+"."+b64.EncodeToString(canon(payload))))
		rows = append(rows, object{"name": trial.name, "jws": protected + ".." + b64.EncodeToString(sig)})
	}
	registry, envelopes = canon(entries), canon(rows)
	verifyReissue(f, registry, envelopes, object{})
	return registry, envelopes, nil
}

func reissueIDs(samples []fixtureSample) []string {
	ids, names := map[string]bool{}, map[string]bool{}
	for _, trial := range samples {
		require(!names[trial.name], "fixture_duplicate")
		names[trial.name], ids[trial.kid] = true, true
	}
	require(len(names) == 52 && len(ids) == 23, "fixture_inventory")
	return slices.Sorted(maps.Keys(ids))
}

// The caller authenticates the registry and edition independently. Each
// row references the original payload, including all opaque nested JWSs.
func verifyReissue(f files, registry, envelopes []byte, ev object) {
	samples := fixtureSamples()
	ids := reissueIDs(samples)
	legacy := fixtureKeys(f)
	entries, ok := parse(registry).([]any)
	require(ok && len(entries) == len(ids), "reissue_registry")
	used := map[string]bool{}
	for _, k := range legacy {
		used[k["x"].(string)] = true
	}
	keys := map[string]object{}
	bindings := object{}
	for i, id := range ids {
		k, ok := entries[i].(object)
		require(ok, "reissue_binding")
		x, ok := k["x"].(string)
		require(ok && !used[x], "reissue_key")
		pub, e := b64.DecodeString(x)
		require(e == nil && len(pub) == ed25519.PublicKeySize && b64.EncodeToString(pub) == x, "reissue_key")
		candidatePublicKey(hex.EncodeToString(pub))
		expected := maps.Clone(legacy[id])
		expected["x"] = x
		require(maps.Equal(expected, k), "reissue_binding")
		used[x], keys[id] = true, k
		bindings[id] = object{"typ": k["typ"], "jwkDigest": hash(k)}
	}
	rows, ok := parse(envelopes).([]any)
	require(ok && len(rows) == len(samples), "reissue_envelopes")
	controls := 0
	for i, trial := range samples {
		ev["case"] = trial.name
		row, ok := rows[i].(object)
		require(ok && len(row) == 2 && row["name"] == trial.name, "reissue_row")
		jws, ok := row["jws"].(string)
		require(ok, "reissue_row")
		signed := object{"jws": jws, "payload": trial.original(f)["payload"]}
		trial.check(signed, keys)
		// Cross the RPC/reply purposes while retaining the correct key and kid.
		if trial.name == frozen+"examples/runtime-rpc" || trial.name == frozen+"examples/runtime-reply" {
			other := "test-runtime-rpc"
			if trial.kid == other {
				other = "test-runtime-reply"
			}
			wrong := maps.Clone(keys[trial.kid])
			wrong["typ"] = keys[other]["typ"]
			require(!detached(signed, wrong, time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)), "purpose_fixture")
			controls++
		}
	}
	require(controls == 2, "purpose_fixture")
	ev["signatures"], ev["mutations"], ev["wrongPurposeControls"] = len(samples), 3*len(samples), controls
	ev["requiredBindings"] = bindings
}
