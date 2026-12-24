package verify

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding.Strict()

func detached(s object, key object, clock time.Time) bool {
	parts := strings.Split(s["jws"].(string), ".")
	if len(parts) != 3 || parts[1] != "" || key["kty"] != "OKP" || key["crv"] != "Ed25519" || key["alg"] != "EdDSA" {
		return false
	}
	header := object{"alg": "EdDSA", "kid": key["kid"], "typ": key["typ"]}
	if b64.EncodeToString(canon(header)) != parts[0] {
		return false
	}
	pub, e := b64.DecodeString(key["x"].(string))
	if e != nil || len(pub) != ed25519.PublicKeySize || b64.EncodeToString(pub) != key["x"] {
		return false
	}
	sig, e := b64.DecodeString(parts[2])
	if e != nil || b64.EncodeToString(sig) != parts[2] {
		return false
	}
	payload := s["payload"].(object)
	var start time.Time
	for _, field := range []string{"issued", "issuedAt"} {
		if v, ok := payload[field]; ok {
			start, e = time.Parse(time.RFC3339, v.(string))
			if e != nil || clock.Before(start) {
				return false
			}
		}
	}
	limit := 5 * time.Minute
	if key["typ"] == "tessora-bridge-v1" {
		limit = 30 * time.Second
	}
	if exp, ok := payload["expires"]; ok {
		end, e := time.Parse(time.RFC3339, exp.(string))
		if e != nil || !clock.Before(end) || (payload["issued"] != nil && end.Sub(start) > limit) {
			return false
		}
	}
	return ed25519.Verify(pub, []byte(parts[0]+"."+b64.EncodeToString(canon(payload))), sig)
}

func fixtureKeys(f files) map[string]object {
	keys := inheritedKeys(f)
	for _, name := range []string{"admissions", "host", "bundle", "release"} {
		k := f.obj(eng + name + "-key.json")
		keys[k["kid"].(string)] = k
	}
	return keys
}

func inheritedKeys(f files) map[string]object {
	keys := map[string]object{}
	for _, v := range f.list("fixtures/public-keys.json") {
		k := v.(object)
		k["alg"] = "EdDSA"
		keys[k["kid"].(string)] = k
	}
	for _, p := range []string{"registry/fixtures/bundle", "dynamic/fixtures/admission", "integrity/fixtures/bridge", "integrity/fixtures/tick", "integrity/fixtures/host"} {
		k := f.obj(p + "-key.json")
		keys[k["kid"].(string)] = k
	}
	for _, v := range f.obj(frozen + "examples/fixture-keys.json")["bindings"].([]any) {
		binding := v.(object)
		key := binding["jwk"].(object)
		key["typ"] = binding["purpose"]
		keys[key["kid"].(string)] = key
	}
	keys["issuer1"] = f.obj(frozen + "bridge/public-key.json")
	return keys
}

type fixtureSample struct {
	name, kid string
	second    int
}

func fixtureSamples() []fixtureSample {
	samples := []fixtureSample{
		{"fixtures/signed-release", "demo-release-r2", 1}, {"fixtures/signed-assertion", "demo-assertion", 21}, {"fixtures/signed-vote-receipt", "demo-vote-receipt", 21},
		{"registry/fixtures/signed-bundle", "registry-test", 1}, {"dynamic/fixtures/signed-admission", "admission-test-55", 1},
		{"integrity/fixtures/signed-child", "admission-test-55", 1}, {"integrity/fixtures/signed-host", "host-test", 1},
		{"integrity/fixtures/tick-1", "tick55", 3601}, {"integrity/fixtures/tick-2", "tick55", 7201},
		{"integrity/fixtures/bridge-create", "bridge55", 1}, {"integrity/fixtures/bridge-start", "bridge55", 4},
		{eng + "signed-release", "release60", 1}, {eng + "signed-bundle", "bundle60", 1}, {eng + "signed-host", "host60", 1},
		{eng + "research#/admission", "research60", 1}, {eng + "research#/revisedAdmission", "research60", 1},
	}
	for i := range 3 {
		samples = append(samples, fixtureSample{fmt.Sprintf("%sresearch#/branches/%d/admission", eng, i), "research60", 1})
	}
	// Purposes are selected by the fixture role, never by its JWS header.
	for _, pair := range [][2]string{
		{"runtime-reply", "test-runtime-reply"}, {"expired-reply", "test-runtime-reply"},
		{"runtime-rpc", "test-runtime-rpc"}, {"publish-begin-rpc", "test-runtime-rpc"},
		{"task-grant", "test-task-grant"}, {"publish-grant", "test-task-grant"},
		{"claim-response#/grant", "test-task-grant"}, {"publish-claim#/grant", "test-task-grant"},
		{"runtime-apply#/workerSet", "test-worker-set"}, {"signed-worker-set", "test-worker-set"}, {"publish-set", "test-worker-set"},
		{"signed-extension", "test-extension"}, {"signed-approval", "test-approval"}, {"assertion", "test-assertion"},
		{"fork-release", "fixture"}, {"publish-release", "fixture"}, {"signed-runtime-manifest", "test-runtime-manifest"}, {"publish-manifest", "test-runtime-manifest"},
		{"result", "test-result"}, {"publish-result", "test-result"}, {"failure", "test-result"},
	} {
		samples = append(samples, fixtureSample{frozen + "examples/" + pair[0], pair[1], 0})
	}
	for i, op := range []string{"create", "start", "read", "suspend", "resume", "cancel"} {
		samples = append(samples, fixtureSample{frozen + "bridge/requests#/" + op, "issuer1", 3 * i})
	}
	for _, id := range []string{"fresh", "conflicting", "missingOrigin"} {
		samples = append(samples, fixtureSample{frozen + "bridge/retries#/" + id, "issuer1", 35})
	}
	for _, app := range []string{"payment", "procurement", "infrastructure"} {
		samples = append(samples, fixtureSample{frozen + "applications/" + app + "/signed-extension", "test-extension", 0})
	}

	return samples
}

func (trial fixtureSample) original(f files) object {
	path, ptr, _ := strings.Cut(trial.name, "#")
	return pointer(f.get(path+".json"), ptr).(object)
}

func (trial fixtureSample) check(s object, keys map[string]object) {
	k := keys[trial.kid]
	clock := time.Date(2026, 12, 19, 0, 0, trial.second, 0, time.UTC)
	require(detached(s, k, clock), "signature")
	changed := maps.Clone(s["payload"].(object))
	changed["mutation"] = true
	require(!detached(object{"payload": changed, "jws": s["jws"]}, k, clock), "payload_accepted")
	wrong := maps.Clone(k)
	wrong["typ"] = "wrong"
	require(!detached(s, wrong, clock), "purpose_accepted")
	wrong = maps.Clone(k)
	other := "research60"
	if trial.kid == other {
		other = "release60"
	}
	require(keys[other] != nil, "untrusted_key")
	wrong["x"] = keys[other]["x"]
	require(!detached(s, wrong, clock), "key_accepted")
}

// verifyLegacyCorpus checks internal consistency only. Bundled fixture
// keys cannot establish the identity of any signer.
func verifyLegacyCorpus(f files, ev object) {
	legacy := object{}
	checkLegacySamples(f, fixtureKeys(f), legacy)
	ev["legacyCorpus"] = legacy
	ev["legacyIdentityVerified"] = false
}

func checkLegacySamples(f files, keys map[string]object, ev object) object {
	samples := fixtureSamples()
	bindings := object{}
	// Only report verifier-selected IDs. Never echo untrusted document fields.
	missing := map[string]bool{}
	for _, sample := range samples {
		k := keys[sample.kid]
		if k == nil {
			missing[sample.kid] = true
			continue
		}
		bindings[sample.kid] = object{"typ": k["typ"], "jwkDigest": hash(k)}
	}
	if len(missing) != 0 {
		ev["missingKeyIDs"] = slices.Sorted(maps.Keys(missing))
		require(false, "untrusted_key")
	}
	for _, purpose := range []string{"runtime-rpc", "runtime-reply"} {
		wrong := f.obj(frozen + "acceptance/invalid/" + purpose + "-purpose.json")
		require(!detached(wrong, keys["test-"+purpose], time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)), "purpose_fixture")
	}
	for _, trial := range samples {
		ev["case"] = trial.name
		trial.check(trial.original(f), keys)
	}
	ev["signatures"] = len(samples)
	ev["wrongPurposeControls"] = 2
	ev["mutations"] = 3 * len(samples)
	research(f, ev)
	require(manifest(f, "") == 1297 && digest(f["SHA256SUMS"]) == manifestPin, "edition_manifest")
	ev["requiredBindings"] = bindings
	return bindings
}

func signatures(f files, o options, ev object) {
	keys := fixtureKeys(f)
	trusted := o.trust != "" || o.pin != ""
	if trusted {
		keys = trustedKeys(o, keys)
	}
	bindings := checkLegacySamples(f, keys, ev)
	if o.parent != "" {
		parent := checkParentKeys(f, o.parent)
		ev["parentArchive"] = parentPin
		ev["inheritedDocuments"] = len(parent)
		ev["inheritedKeyIDs"] = coveredKeyIDs(inheritedKeys(parent), bindings)
	}
	if !trusted {
		blocked("independent_trust_required")
	}
	ev["trust"] = o.pin
}
