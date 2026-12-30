# Phase 6 release gates · Issue 1 follow-up

> Since 30 December 2026 the `database`, `authority` and `integration` suites and the live
> part of `histories` report `driver_retired` (exit 2). They ran `internal/m2` and
> `internal/shadow`, which are removed. To repeat the live procedure below, check out
> commit `9bfd197`.

Base commit `34ea6e5cf5342f8f80665bfbd6526c29466b3099` preserves [the original decision](../phase6/Operations.md). **Keep deployment closed.** This follow-up changes the local verifier and its test harness. The core, migrations, runtime, routes, application code and external specification are unchanged.

## 0.6.3 internal candidate

[ADR 004](ADR-004-fixture-reissue.md) defines the scope of the signed
message, the fixture reissue, and rollback to the previous profile.
Use the [internal issuer inputs](internal-issuer.md) with the separately
approved **0.6.3** issuer, policy and registry pins, the corresponding
detached attestation, and the original 0.6.1 spec and archive. The
0.6.2 legacy registry preflight does not apply to this separate reissue.
Never treat an archive copy of a policy or registry as its authorization.

```sh
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_SCHEDULE_CORRECTION
sh tests/verify-internal.sh --edition-063 "$OUT/new-reports"
```

Require an unused report directory, exit 0, two verified policy checks
with the same issuer, message and policy digests, and seven PASS reports
with matching evidence hashes. The signatures report must state
`candidateSignatureVerified=true`. Keep `releaseEligible=false`.
`verify-edition.sh` alone does not check current policy. Rechecking after
expiry requires current independent approval. A signature has no trusted
timestamp and cannot prove current authorization.

## 0.6.2 candidate

For an internal attestation use [the policy-aware gate](internal-issuer.md) via `sh tests/verify-internal.sh NEW_DIRECTORY`. The candidate-only command below does not check current issuer policy.

Follow [ADR 003](ADR-003-candidate-edition.md) for the new specification
and [the candidate signing protocol](candidate-signing.md) for the issuer.
Run from the repository root with the service prerequisites below. Supply
TESSORA_VERIFY_ROOT as the original extracted spec directory and
TESSORA_ARCHIVE as the unmodified consolidated 0.6.1 ZIP. Keep the
candidate directory separate. Use only authenticated issuer inputs.

```sh
unset TESSORA_PARENT TESSORA_BASELINE TESSORA_SCHEDULE_CORRECTION
out=$(mktemp -d) || exit 3
python3 -B tests/build_candidate.py "$out/tessora-0.6.2-delta.zip"
python3 -B tests/check_issuer.py
sh tests/verify-edition.sh --candidate "$out/reports"
```

The POSIX preflight compares the public registry and pin against the
23 expected fixture bindings. It does not verify the new signature.
A missing delivery returns 2. To diagnose the remaining suites without
issuer material, leave all four issuer variables unset and run the wrapper
separately. Never use the preflight to create a pin.

Require seven 0.6.2 summaries for a complete run. A preflight failure in
the wrapper can prevent report creation. Check each referenced evidence
digest, scope, status and exit. Missing reports are incomplete. The
signatures report requires candidateSignatureVerified=true for a pass.
Schemas include the candidate inputs. Database and authority use inherited
fixtures. Integration includes route parity. The wrapper returns 3 for
tool failures, 1 for mismatches and 2 for missing prerequisites, in that
order of precedence. Return code 0 still requires independent review.
Legacy 43/44 and the old sequence 11 mismatch remain reproducible only
under their original contracts.

## Original edition acceptance procedure

Use the [client contract](api-client.md), [event order comparison](history-transition.md)
and [issuer input guide](issuer-handoff.md) alongside the seven edition suites.
The supported client does not replace the frozen contract. The corrected
schedule tests an issuer change without rewriting the original event stream.

To identify blockers while external inputs are pending, use the same
reviewed checkout, read-only spec and local service prerequisites as the
full run. Choose a new output directory outside every input. Unset any
untrusted or stale environment values before starting.

```sh
unset TESSORA_SCHEDULE_CORRECTION
out=$(mktemp -d) || exit 3
tests/verify-edition.sh --diagnose "$out/reports"
```

Diagnostics still start disposable service drivers and require the
authenticated TESSORA_VERIFY_ROOT. Missing archives, an independent
baseline or issuer material block the affected suites. Read every summary
and its referenced evidence. A missing report is incomplete. Exit 3 takes
precedence over 1, which takes precedence over 2. Diagnostic mode cannot
return 0. An unexpected success from a corrected history run is a tool
error. For an actual strict run, supply every independent input, leave the
correction unset and use the original command without --diagnose in a new
directory. Review the results separately from any deployment decision.

## Owner decision on event 11

On 20 December 2026 the owner [chose confirmation before claim](ADR-001-confirm-before-claim.md), in line with frozen `docs/conformance.md`. The rule in `docs/simulation.md` and C215 still applies. A clock tie uses explicit step order. There is no general priority for providers or humans.

The default [strict run](evidence/strict-histories.json) fails. At 4,000 ms the original step 6 claims the incident, then step 7 delivers the lookup reply. The driver emits `IncidentClaimed` where the golden row at sequence 11 expects `EffectObserved`. [The correction](../../internal/verify/corrections/confirm-before-claim-v1.json) has SHA-256 `efdc42b1cb6a0028ae9da912a91e8f75d3240ac2d9b5ad0fe009a9b8d5100656`. Select it by name on the histories suite only.

The verifier checks the edition and original schedule commitments, replays the original inputs and requires the exact original discrepancy and counters. It then gives a fresh driver a separate schedule with `lookupReply` at step 6 and `claimIncident` at step 7. Both keep their original times, actors and payload references. Every other byte of the distribution remains read-only. The driver receives no expected rows. A changed original replay, an unrelated failure or a missing service observation prevents success.

| Canonical SHA-256 | Strict | With owner correction |
|---|---|---|
| Schedule | `57fa0fe46373ffa0cd1c75f354a0fd4385769babe2be71da4e1f2cc2ad53fc97` | `d01fe8e49dd7d7419d10c9615c89c612c96b841acbed8e0b0b1ef6a9b1d2c6be` |
| History | `426b3c773b73f0d6a7c63e38e5ad4e4eac86d963751371033683ab51d5dcc9bf` | `e41c8ec63ff83a850b34fd4db500f61a74fba4f6b380e17717ef082c00db6727` |

The [opt-in report](evidence/histories.json) and strict run both return **FAIL with exit 1** for the frozen mismatch. The W07 summary schema permits only PASS, FAIL and BLOCKED. The correction cannot satisfy a strict release gate. The reason `strict_mismatch_correction_matched` is emitted only after the corrected simulation and all other required replays match. Check `scheduleCorrection.observation.match` for the separate simulation result. The opt-in evidence keeps the 19 original observations under `frozenSimulations` and adds a separate `scheduleCorrection.observation`. Each execution of this simulation records 17 rows, one provider write, one commit, one lookup, two human commands and one exit. No external write was retried. The corrected projection counts once toward 68 histories. There are 63 simulations and five scenarios with isolated services. Erratum (#19): those five comprise three observed Bridge histories and two scripted research projections, alongside separately recorded measured service counters. The strict FAIL, event-11 mismatch and issuer-trust BLOCKED status are unchanged; this note claims no rerun and no new PASS. No simulation proves independent provider behavior.

## Signing handoff

[The issuer request](Signing-request.md) lists the 23 public bindings to check against independent signing records. It contains fingerprints and no usable key set. If a supplied document is missing required IDs, the verifier rejects it before checking signatures and lists those IDs once in `missingKeyIDs`. This list comes from the verifier's fixture roles. Values supplied by the caller are never copied into it.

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

Verifier `phase6.3` updates the [previous reports at e5d1fe7](https://github.com/tessora-dev/tessora/tree/e5d1fe792cfffc38ecb7abce5191bd76b7b71b97/design/release-gates/evidence). Contracts, schemas, database, authority and integration passed locally. Signatures were blocked. Histories and the aggregate exited 1. All 68 histories matched with the separate correction applied. All 571 frozen members matched the parent. Verify [the original review hashes](changed.sha256) at `f72b8cd`. Use [the new profile hashes](profile.sha256) for the follow-up.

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
shasum -a 256 -c design/release-gates/profile.sha256
python3 tests/parity.py
```

## Legacy API disposition and trust follow-up

The owner [approved deprecation in a separate profile](ADR-002-legacy-api.md). The historical parity command above must still return 1 for `resolveIncident` (43/44). Select `legacy-supported-v2` for the new 43/43 registration check. The complete fixture composition mounted 43 operations. Minimal and staging each mounted seven. The original reader accepted all four deprecated command shapes and none matched a handler. The supported document SHA-256 is `6001c83d12d32caaa4139bc81aa9d4bb16828f7c1412e3568fa471a6fc36f5de`. Repeating the export yielded identical bytes. Existing files and combinations with `--known` or `--write` were rejected.

[Selected observations](profile-checks.txt) and [the seven fresh reports](profile-evidence/) cover the isolated service probes. The aggregate exited 1. Reproduce the route checks using ADR 002, then run the commands below with the authenticated archives and paths from the earlier instructions.

```sh
go test -race -count=1 -v ./internal/verify -run '^Test(SigningRequest|FixtureTrust|ParentCoverage)$'
go test -race -count=1 ./...
python3 -B -m unittest discover -s tests/matrix -v
```

The no-trust signatures report and content-addressed evidence reproduced byte for byte. A disposable test omitted two required roles. The verifier rejected the document and reported both IDs without granting trust. The positive control uses a test copy and cannot establish issuer provenance. The frozen schedule still differs from the golden rows. Keep release closed pending independent key verification, specification resolution and release review. The full T35, W17 matrix and restore observations remain historical. To roll back, return to `f72b8cd` and retain the evidence. No store or route rollback is needed. No cluster was changed.
