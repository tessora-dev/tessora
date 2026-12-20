# Phase 6 release gates · Issue 1 follow-up

Base commit `34ea6e5cf5342f8f80665bfbd6526c29466b3099` preserves [the original decision](../phase6/Operations.md). **Keep deployment closed.** This follow-up changes the local verifier and its test harness. The core, migrations, runtime, routes, application code and external specification are unchanged.

## Owner decision on event 11

On 20 December 2026 the owner [chose confirmation before claim](ADR-001-confirm-before-claim.md), in line with frozen `docs/conformance.md`. The rule in `docs/simulation.md` and C215 still applies. A clock tie uses explicit step order. There is no general priority for providers or humans.

The default [strict run](evidence/strict-histories.json) fails. At 4,000 ms the original step 6 claims the incident, then step 7 delivers the lookup reply. The driver emits `IncidentClaimed` where the golden row at sequence 11 expects `EffectObserved`. [The correction](../../internal/verify/corrections/confirm-before-claim-v1.json) has SHA-256 `efdc42b1cb6a0028ae9da912a91e8f75d3240ac2d9b5ad0fe009a9b8d5100656`. Select it by name on the histories suite only.

The verifier checks the edition and original schedule commitments, replays the original inputs and requires the exact original discrepancy and counters. It then gives a fresh driver a separate schedule with `lookupReply` at step 6 and `claimIncident` at step 7. Both keep their original times, actors and payload references. Every other byte of the distribution remains read-only. The driver receives no expected rows. A changed original replay, an unrelated failure or a missing service observation prevents success.

| Canonical SHA-256 | Strict | With owner correction |
|---|---|---|
| Schedule | `57fa0fe46373ffa0cd1c75f354a0fd4385769babe2be71da4e1f2cc2ad53fc97` | `d01fe8e49dd7d7419d10c9615c89c612c96b841acbed8e0b0b1ef6a9b1d2c6be` |
| History | `426b3c773b73f0d6a7c63e38e5ad4e4eac86d963751371033683ab51d5dcc9bf` | `e41c8ec63ff83a850b34fd4db500f61a74fba4f6b380e17717ef082c00db6727` |

The [opt-in report](evidence/histories.json) and strict run both return **FAIL with exit 1** for the frozen mismatch. The W07 summary schema permits only PASS, FAIL and BLOCKED. The correction cannot satisfy a strict release gate. The reason `strict_mismatch_correction_matched` is emitted only after the corrected simulation and all other required replays match. Check `scheduleCorrection.observation.match` for the separate simulation result. The opt-in evidence keeps the 19 original observations under `frozenSimulations` and adds a separate `scheduleCorrection.observation`. Each execution of this simulation records 17 rows, one provider write, one commit, one lookup, two human commands and one exit. No external write was retried. The corrected projection counts once toward 68 histories. There are 63 simulations and five scenarios with isolated services. No simulation proves independent provider behavior.

## Signing handoff

[The signature evidence](evidence/d6313acb174cceb9ae4a917ecfbb09b91014f67859b598ab6101581d78a28e30.json) lists the 23 required key IDs, their purposes and SHA-256 of each canonical public binding. These are review fingerprints only. The verifier counts the public documents that match the pinned v0.5.5 archive byte for byte. It normalizes their keys, compares each required public binding by ID and digest, and lists the matches in `inheritedKeyIDs`. Eight documents covered 19 required IDs. Four more are `bundle60`, `host60`, `release60` and `research60`. Archive continuity supplies no independent signing authority. Local verification checked 52 positive controls, 156 mutations and two wrong-purpose controls at fixture time.

Obtain the public document and its SHA-256 from an independently authenticated issuer or owner channel. Never derive the trusted pin from this checkout, the edition, a report or a test copy. Use a regular JSON file outside the edition, at most 1 MiB, containing an array of public JWKs. Bind each required `kid` exactly once to its full public fields including `kty`, `crv`, `x`, `alg` (`EdDSA`), `typ` (purpose) and `use` where present. Preserve frozen JWK fields and include their binding purpose as `typ`. Supply no private fields. The verifier checks the raw document against the supplied lower-case hex digest and checks each binding against the authenticated edition. The operator must verify provenance independently.

## Reproduce

Follow [the extraction procedure](../phase1/Verification.md) and export `TESSORA_VERIFY_ROOT`, `TESSORA_BASELINE`, `TESSORA_PARENT`, `TESSORA_ARCHIVE` and `TESSORA_TEST_CHROME` as in [Phase 6](../phase6/Operations.md). Use a reviewed checkout with the same disposable test prerequisites.

```sh
out=$(mktemp -d)
go build -o "$out/tessora" ./cmd/tessora
"$out/tessora" verify histories --root "$TESSORA_VERIFY_ROOT" \
  --sandbox docker-local --report "$out/strict-histories.json"
# Expect exit 1. Run the seven suites separately.
TESSORA_SCHEDULE_CORRECTION=confirm-before-claim-v1 tests/verify-edition.sh "$out/reports"
# Expect exit 1. The frozen history mismatch takes precedence over blocked signatures.
python3 -B -m unittest discover -s tests/matrix -v
```

For an independently provisioned file, set `TESSORA_TRUST` to its path and `TESSORA_TRUST_SHA256` to its authenticated digest and repeat the seven suites in a fresh directory. For signatures alone use the following command.

```sh
"$out/tessora" verify signatures --root "$TESSORA_VERIFY_ROOT" \
  --parent "$TESSORA_PARENT" --trust "$TESSORA_TRUST" \
  --trust-sha256 "$TESSORA_TRUST_SHA256" --report "$out/trusted.json"
```

To withdraw the correction omit the option and unset `TESSORA_SCHEDULE_CORRECTION`. To restore the former verifier use the base commit and retain both reports for review. No data or routing rollback is necessary.

## Observed results · 20 December 2026

Verifier `phase6.3` updates the [previous reports at e5d1fe7](https://github.com/tessora-dev/tessora/tree/e5d1fe792cfffc38ecb7abce5191bd76b7b71b97/design/release-gates/evidence). Contracts, schemas, database, authority and integration passed locally. Signatures were blocked. Histories and the aggregate exited 1. All 68 histories matched with the separate correction applied. All 571 frozen members matched the parent. Compare the old Phase 6 checksums at the base commit and use [these hashes](changed.sha256) at this revision.

The [earlier full T35 run](t35.log) used PostgreSQL 16.16 with fsync and synchronous commit enabled, JetStream, 100 concurrent workflows and two dispatchers. The log omits provisioning SQL. In 1,800.012 seconds it completed 133,947 tasks at 74.41/s. Ready-to-dispatch p50, p95 and p99 were 1.234, 1.338 and 3.340 seconds. All 134,047 accepted tasks including drain were distinct. Attempts matched acceptances, with zero failed runs, duplicate deliveries or pending outbox rows after drain. This passes the legacy targets of at least 50/s and p95 below two seconds. Other local verification ran concurrently and unused Docker build cache was cleared near the end. Treat this as a local acceptance run. The earlier W17 matrix has no pinned performance comparison and was not rerun.

[Earlier regression output](regressions.txt) covers Go 1.25.3 on darwin/arm64, NATS 2.14.1 and Docker 29.8.2. For the review update we repeated both readers, Go checks with an uncached race run, the offline verifier, SDK, parity, evidence and integration tests. The separate Phase 5, restore and T35 runs below are prior evidence. Strict parity still fails. The evidence tests ran again after T35 with all ten passing. The standalone integration harness skips subprocess helpers, dedicated load, matrix, profile, restore and shadow checks. The separate runs cover the load, profile, restore and shadow scenarios. Subprocess helpers execute under their parent tests.

```sh
go version
nats-server -v
docker --version
F="$TESSORA_VERIFY_ROOT/frozen/tessora-0.4.7-errata-2"
go run ./cmd/tessora validate --profile tessora.io/v1alpha3 --root "$F" "$F/examples/fork.yaml"
go run ./cmd/tessora validate examples/fork.yaml
go mod tidy -diff
go vet ./...
go test -race ./...
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B -m unittest discover -s sdk/python -v
python3 -B -m unittest discover -s tests -p test_parity.py
python3 tests/parity.py --known
tests/integration.sh -v
tests/phase5.sh
tests/restore.sh
tests/load.sh full
shasum -a 256 -c design/release-gates/changed.sha256
python3 tests/parity.py
```

Strict parity exits 1 for the existing `resolveIncident` gap (43/44). Issue 1 requires a separate decision on deprecation or an authorized adapter. No purchase route is aliased. Independent signing trust, that route decision and separate release review remain open.
