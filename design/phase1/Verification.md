# Issue 1 · Offline verification, 20 December 2026

This updates the [pre-implementation plan](Gap-Analysis.md) for W06, W08, W01 and W07. The [independent review](https://github.com/tessora-dev/tessora/issues/1#issuecomment-7874195831) correctly distinguishes commitment checks from replay and local keys from independent trust. A separate copy of Tessora-v0.5.5-Specification.zip became available after planning. Its digest matches the authenticated edition parent. Its extracted frozen subtree matched all 571 members including Bridge and SHA256SUMS. Independent trust remains unavailable.

The [seven reports and evidence](evidence/) use the expanded spec's required edition 0.6.0. The outer package is 0.6.1. Each evidence ID addresses the exact bytes of a sibling JSON file. A second run matched byte for byte on Go 1.25.3 darwin/arm64. Python jsonschema independently accepted all seven summaries against the supplied schema and all evidence hashes matched. Run `shasum -a 256 -c design/phase1/verification.sha256` at the repository root.

|Suite|Exit|Observed scope and limit|
|---|---|---|
|contracts|0 PASS|Both archives pinned, independent frozen comparison, 1,297 spec members, 227 core and 212 profile cases, 67 profile paths, 69 profile operations, 16 NATS operations and six Bridge operations.|
|schemas|0 PASS|301 positive controls, 24 additional schemas, 113 OpenAPI operations and 123 examples. 45 structural rejections at declared pointers. The other 73 negatives passed shape validation as required before their later phases. Their semantic outcomes remain untested and are marked individually.|
|signatures|2 BLOCKED|52 detached fixture signatures, 156 payload/key/purpose mutations and two wrong-purpose controls checked at fixture time. Requires independently pinned public keys.|
|histories|2 BLOCKED|68 trials, 936 rows. Checked counts, commitments, sequence, available links and tails. Checked five admissions and ordered vendors and blockedmail mappings. No reset-state driver, independent effect observations or runtime meter comparison.|
|database|2 BLOCKED|Requires edition installer and concurrent service-role probes.|
|authority|2 BLOCKED|Requires live grants, RLS and cross-namespace denial proof.|
|integration|2 BLOCKED|Requires isolated edition drivers and independent observed journals.|

## Reproduction

Use authenticated downloads and a fresh private temporary directory. Set ZIP and PARENT to absolute archive paths. Verify both SHA-256 strings before extraction. Use the already extracted read-only directory if available.

```sh
set -e
printf '%s  %s\n' a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a "$ZIP" \
  230ddea700d2b0d3d59d62e014d551299d85312e9aa2b3ba97efa49cde8fb194 "$PARENT" | shasum -a 256 -c -
D=$(mktemp -d)
unzip -q "$ZIP" -d "$D"
unzip -q "$PARENT" 'tessora-0.5.5/frozen/tessora-0.4.7-errata-2/*' -d "$D"
E="$D/tessora-0.6.1"
export TESSORA_VERIFY_ROOT="$E/spec"
B="$D/tessora-0.5.5/frozen/tessora-0.4.7-errata-2"
chmod -R a-w "$E" "$B"
for tree in "$E" "$E/spec" "$E/spec/frozen/tessora-0.4.7-errata-2"
do
  (cd "$tree" && shasum -a 256 -c SHA256SUMS)
done
diff -qr "$B" "$E/spec/frozen/tessora-0.4.7-errata-2"
go build -o "$D/tessora" ./cmd/tessora
out=$(mktemp -d)
for suite in contracts schemas signatures histories database authority integration
do
  set --
  expected=2
  case "$suite" in
    contracts) expected=0
      set -- --baseline "$B" --parent "$PARENT" --archive "$ZIP" ;;
    schemas) expected=0 ;;
  esac
  rc=0
  "$D/tessora" verify "$suite" --root "$E/spec" --report "$out/$suite.json" "$@" || rc=$?
  test "$rc" = "$expected"
done
```

The three independent manifest checks covered 1,314 / 1,296 / 570 entries. The CLI checks the archive digest and the two manifests under the spec root. Use a new report path outside all input trees. Exit 1 means mismatch, 2 means unavailable prerequisite and 3 means tooling or invocation failure. An unsafe destination or invalid invocation produces no report. Database and integration options never initiate connections.

For signatures add `--trust FILE --trust-sha256 HEX` only with an independently authenticated JSON array of public fixture JWKs. Bind each unique kid to its exact public fields, including EdDSA alg and purpose typ. Preserve frozen JWK fields and add the binding purpose as typ. Never adopt the distribution's own keys as a trust anchor.

## Repository checks

Run from the checkout with TESSORA_VERIFY_ROOT exported as above, Python 3.15.2, cached uv requirements, Docker, PostgreSQL 16 Alpine, SeaweedFS 3.96, OpenSSL, local nats-server and Chrome.

```sh
go version
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B -m unittest discover -s sdk/python -v
go run ./cmd/tessora validate examples/fork.yaml
python3 -B -m unittest discover -s tests -p test_parity.py
python3 tests/parity.py --known
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
```

These passed, including two Python SDK tests, the unchanged five-node fork, the isolated staging and full fixture route tests, Studio browser and TestEdition. TestEdition requires the external root and uses disposable copies. It rejected a frozen edit with refreshed manifests, a changed signed payload, invalid example, broken link and changed mapping. Other controls cover unsafe and duplicate paths, duplicate keys, links, CLI misuse and blocked prerequisites. The integration harness skips standalone T35 load and direct invocation of RelayProcess, EffectProcess, UploadChild and RollChild subprocess helpers. Legacy integration provides no edition runtime certification.

Strict `python3 tests/parity.py` still exits 1 for resolveIncident. The known-exception guard returns zero only with expected drift. Owner review of deprecation versus a separately authorized adapter and independent trust provisioning can proceed. Stop here. Revert the verifier commit before the parity commit to roll back. No migration or runtime state change is involved.
