package verify

import (
	"encoding/hex"
	"maps"
	"strings"

	kit "example.com/tessora/contracts"
)

const candidateEdition = "0.6.2"
const candidatePin = "c553478287b0cd296c2293c563e15ada19f69211499ce913d4a98bfaefc3c8ba"

// An edition is a pinned specification delta over an immutable parent.
// Never interpret a candidate member as a driver, path or trust anchor.
func candidateMembers(delta files) {
	require(len(delta) == 4 && digest(delta["edition.json"]) == candidatePin, "candidate_manifest")
	ed := delta.obj("edition.json")
	require(ed["edition"] == candidateEdition && ed["parentSha256"] == editionArchivePin && ed["parentManifestSHA256"] == manifestPin, "candidate_parent")
	members := ed["members"].(object)
	require(len(members) == 3, "candidate_scope")
	for _, name := range []string{historyMatrix, lostSchedule, "client.openapi.json"} {
		require(delta[name] != nil && digest(delta[name]) == members[name], "candidate_member")
	}
}

func candidateSnapshot(parent, delta files, ev object) files {
	candidateMembers(delta)
	return overlayCandidate(parent, delta, ev)
}
func overlayCandidate(parent, delta files, ev object) files {
	candidateClient(delta["client.openapi.json"])
	require(digest(parent["SHA256SUMS"]) == manifestPin && manifest(parent, "") == 1297, "edition_manifest")
	require(digest(parent[frozen+"SHA256SUMS"]) == frozenPin && manifest(parent, frozen) == 571, "frozen_manifest")
	inputs := maps.Clone(parent)
	for name, kind := range map[string]string{historyMatrix: "golden-matrix", lostSchedule: "intervention-schedule"} {
		schema, err := compile(parent.get(frozen + "contracts/" + kind + ".schema.json"))
		require(err == nil && schema.Validate(delta.get(name)) == nil, "candidate_schema")
		inputs[frozen+name] = delta[name]
	}
	ev["candidateManifest"] = candidatePin
	ev["clientSHA256"] = digest(delta["client.openapi.json"])
	ev["parentManifest"] = manifestPin
	return inputs
}

// Verify the compatibility control separately. Strict candidate replay
// consumes the two shipped files directly, with no runtime correction.
func candidateControl(parent, inputs files, ev object) {
	control := object{}
	require(!replayInterventions(parent, control, ""), "candidate_parent_control")
	observations := control["frozenSimulations"].(object)
	for name, v := range observations {
		require(v.(object)["match"] == (name != lostHistory), "candidate_parent_control")
	}
	original := observations[lostHistory].(object)
	ev["historyOrder"] = checkHistoryDelta(parent, inputs, original, "design/release-gates/ADR-001-confirm-before-claim.md")
	ev["parentControl"] = original
}

// Check the entire document against the exact ADR 002 transformation,
// independently of the packaging pins and the Python route inventory.
func candidateClient(raw []byte) {
	legacy, err := kit.Schemas.ReadFile("openapi.json")
	require(err == nil && digest(legacy) == "95d218b68cbb355ed09a48a51a917398a113d62750b05676613cdbf19938252b", "legacy_client")
	want := parse(legacy).(object)
	paths := want["paths"].(object)
	const deprecated = "/v1/namespaces/{namespace}/incidents/{id}/resolve"
	item := paths[deprecated].(object)
	require(len(item) == 1 && item["post"].(object)["operationId"] == "resolveIncident", "legacy_client")
	delete(paths, deprecated)
	info := want["info"].(object)
	info["version"] = "2.0.0"
	info["title"] = info["title"].(string) + " (supported legacy fixture)"
	want["x-tessora-profile"] = "legacy-supported-v2"
	seen := map[string]bool{}
	for _, v := range paths {
		path := v.(object)
		for _, entry := range path {
			id := entry.(object)["operationId"].(string)
			require(id != "" && !seen[id] && id != "resolveIncident", "legacy_client")
			seen[id] = true
		}
		path["parameters"] = []any{object{"name": "namespace", "in": "path", "required": true, "schema": object{"type": "string", "minLength": 1}}}
	}
	require(len(seen) == 43 && hash(parse(raw)) == hash(want), "candidate_client")
}

func candidateScope(s string) string {
	switch s {
	case "contracts":
		return "direct_parent_inventory_and_delta"
	case "schemas":
		return "parent_schemas_and_candidate_contracts"
	case "signatures":
		return "parent_fixture_signatures_and_delta_attestation"
	case "histories":
		return "candidate_replay_with_parent_control"
	case "integration":
		return "inherited_integration_and_client_route_parity"
	default:
		return "inherited_" + s
	}
}

// The issuer key must be delivered independently. Distribution keys
// authenticate fixture payloads only.
func checkCandidateIssuer(f files, key string) {
	if key == "" {
		return
	}
	for _, k := range fixtureKeys(f) {
		raw, err := b64.DecodeString(k["x"].(string))
		require(err == nil && hex.EncodeToString(raw) != strings.ToLower(key), "fixture_issuer")
	}
}
