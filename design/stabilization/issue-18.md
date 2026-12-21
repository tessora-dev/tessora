# Issue 18 · First stabilization cycle

[Handoff](https://github.com/tessora-dev/tessora/issues/18) · 20 December 2026 · local branch `codex/issue18-stabilization`. Reviewed tip `93e05174375f1798b73428404095635be634cdab`. Candidate `ca9f6d71ed2a771bbcf6f5dba0f0366b2c2f1f00`. Fix IDs below are local. No shared ref, ADR, frozen file, DDL or historical report changed. Application scenarios stay in examples.

## Review and provenance

I checked actual PR bases in order. [#2](https://github.com/tessora-dev/tessora/pull/2) uses main (merge base `d06cdbb`) → `d9e86d4`. Each following PR uses the preceding draft as its base.
[#3](https://github.com/tessora-dev/tessora/pull/3) `417f67d` → [#4](https://github.com/tessora-dev/tessora/pull/4) `9b981a8` → [#5](https://github.com/tessora-dev/tessora/pull/5) `20f6929` → [#6](https://github.com/tessora-dev/tessora/pull/6) `9fb30ff` → [#7](https://github.com/tessora-dev/tessora/pull/7) `f55c12e` → [#8](https://github.com/tessora-dev/tessora/pull/8) `34ea6e5` → [#9](https://github.com/tessora-dev/tessora/pull/9) `f72b8cd` → [#10](https://github.com/tessora-dev/tessora/pull/10) `a66d6ce` → [#11](https://github.com/tessora-dev/tessora/pull/11) `93e0517`.

Current main `7371217c4f16c9a988e42475845a1dadc6c423b2` added nine disjoint files. Combined archives preserve `design/r01-studio.md`, `design/studio/` and `internal/AGENTS.md`. The review included exact-head CLI and verifier race tests with the authenticated inputs at #3, #9, #10 and #11. [#9's delta](https://github.com/tessora-dev/tessora/compare/e5d1fe7...f72b8cd) already records ADR 001 and preserves the strict failure after a corrected match. The earlier corrected-PASS finding no longer applies at that head.

## Reproduction and response to review

Unless specified, the affected source is the #11 snapshot. The commands below use the supplied environment described under Recheck. Checks use disposable fixtures. No production incident is inferred. Independent review of local changes is pending.

| Priority and origin | Failure reproduced or qualified | Correction and repeat check |
|---|---|---|
| P0 [#5](https://github.com/tessora-dev/tessora/pull/5#issuecomment-7884458874) | Matching public identifiers alone produced CONFIRMED on unsigned lookup. | `6ea5b3a` binds the enrolled fixture adapter key to scope, effect, intent, key and receipt. `tests/shadow.sh -run '^TestProviderLoss$'` confirmed only verified evidence. Unverified and inconclusive responses led to manual review. Each had one durable write and one lookup. The fixture key cannot establish issuer trust. |
| P0 [#6](https://github.com/tessora-dev/tessora/pull/6#issuecomment-7884459022) | Invalid predecessors reached SQL. Two duty swaps succeeded and the service settled after a raw reviewer self-acceptance. PostgreSQL independently rejected stale versions, forbidden state transitions and the disputed posting with 23514. | `8920408` checks the latest version, predecessor and duty history under lock. `tests/m2.sh` exercises concurrent commit and rollback. DISPUTED retained three holds, three liability receipts and zero terminal postings. Direct SQL alone still permits reviewer self-acceptance. |
| P0 [#7](https://github.com/tessora-dev/tessora/pull/7#issuecomment-7884459160) | An absent vote invoked a signer. A lost provider response had no durable UNKNOWN incident. | `40f4c8a` moves issuance to tests and requires evidence on replay. `tests/m2.sh` recreates services and connections. One submission, one reserved lookup with a five-second deadline, then durable MANUAL_REVIEW for an inconclusive result. The approved scenario recovered one write and revoked sent none. A crash after reservation consumes the lookup. Service restart was tested without killing a host. |
| P1 [#7 accounting](https://github.com/tessora-dev/tessora/pull/7) | A held quote expired during the recheck and still dispatched. Revocation and DRAINING stranded verified usage. | `d0986c5` checks expiry at dispatch and requires separate disposition authority bound to the original reservation. `tests/m2.sh` recorded zero expired sends. A denied disposition kept the hold. After rotation or draining, one send and two lookups settled 70 tokens, 95 microUSD and one call once per budget level. Output and new admission stayed blocked. Gateway and authority are fixtures. |
| P1 [#8](https://github.com/tessora-dev/tessora/pull/8#issuecomment-7884459296) | Live evidence claimed five observations and seed 60. The matrix added four retries unconditionally and accepted a different workload hash. | `ed699c7` counts unique Bridge traces separately from scripted projections. Logs report measured votes, calls, writes, lookups, cost and holds. The projection clock is the fixture schedule. `TestLiveObservationSources` rejects missing and duplicate evidence. The matrix counts successful duplicate replies and rejects changed harness pins. Archived results remain historical. |
| P1 [#9](https://github.com/tessora-dev/tessora/pull/9) | Missing Docker or a correction without a driver masked the known mismatch as exit 2. | `bc1125f` preserves FAIL 1 with the prerequisite in `blocker`. `TestScheduleCorrection` and `TestHistoryVerdictPrecedence` keep prerequisite-only cases BLOCKED 2 and tool errors separate. |
| P2 [#3](https://github.com/tessora-dev/tessora/pull/3#issuecomment-7878889123) and [#11](https://github.com/tessora-dev/tessora/pull/11) | Two invalid examples yielded different evidence IDs. Both report writers accepted a symlink followed by `..` into the input. | `83f1541` sorts control names, records tool-owned manifest locations and sorted control index, and writes to the checked resolved destination. `TestStableSchemaFailure` produced one ID in eight runs. `TestReportResolvesBeforeValidation` refused both paths without output. `618b43e` also tests CLI refusal and profile conflict without external inputs. Keep compiled edition pins for this release. A future edition needs a separately reviewed pin update. |
| P2 [#7](https://github.com/tessora-dev/tessora/pull/7) | A busy expiry stopped cleanup. Published links lacked a directory sync. Transient reads were treated as corruption. | `3f6615d` in `tests/m2.sh` deferred two busy cases while the third expired. Retry finished all three once. Injected directory sync failures returned no key on link and on deduplication. Retrying a temporary read succeeded. No hardware power-loss test. |
| [#4](https://github.com/tessora-dev/tessora/pull/4#issuecomment-7884458710) | Wrong first message or content reached event 12 in both schedules. | `1a9927e` aligns reader and writer. Full `tests/shadow.sh` then caught a new regression, `TestExecution` rejected signed worker results. `ca9f6d7` checks synthetic commitments only at Simulation.Apply. Signed JetStream results retain the separate envelope and output verification path. |
| [#6 catalog](https://github.com/tessora-dev/tessora/pull/6) | A name collision reached the frozen member FK, which already prevented publication with 23503. | `62db0f0` checks the immutable body under the name lock. `tests/m2.sh` rejects collisions, permits identical bindings and checks the raw FK separately using synthetic bundles. |
| [#2](https://github.com/tessora-dev/tessora/pull/2#issuecomment-7878888911) | An additional mount file escaped the prior inventory. No CI ran the live probe. | `185ced3` adds source pins, explicit exclusions, AST registration checks in mount packages and a read-only CI workflow. A new registration failed both inventory checks. `tests/integration.sh -v` passed route probes, patchDraft validation and Studio browser coverage. Local actionlint passed. Hosted Actions remains unverified. |
| [#8 restore](https://github.com/tessora-dev/tessora/pull/8) | A direct UPDATE(state) grant was invisible to the pilot checkpoint. | `f8b4ec1` checks effective pilot table and column privileges on the ledger and gate. `tests/restore.sh` refused four grant changes at inspection and locked reopen. The normal isolated restore and reversal checks passed. This covers the pilot fixture only. |

## Recheck

Use a checkout containing the reviewed commits, Go, Python, uv, Docker with the pinned test images, nats-server, OpenSSL and a local Chrome. Export `TESSORA_VERIFY_ROOT` to the authenticated expanded spec, `TESSORA_PARENT` to the v0.5.5 archive, `TESSORA_BASELINE` to the independent frozen tree, `TESSORA_TEST_CHROME` to Chrome and `TESSORA_ARCHIVE` to the v0.6.1 ZIP (SHA-256 `a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a`). The independent 571-member baseline compared cleanly.

```sh
unset TESSORA_TRUST TESSORA_TRUST_SHA256 TESSORA_SCHEDULE_CORRECTION TESSORA_RESEARCH
go vet ./...
go test -race -count=1 ./...
go run ./cmd/tessora validate examples/fork.yaml
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
for suite in sdk/python tests tests/matrix tests/staging
do
  python3 -B -m unittest discover -s "$suite"
done
python3 -B tests/parity.py --known
python3 -B tests/parity.py --profile legacy-supported-v2
python3 -B tests/parity.py  # historical exit 1
tests/m2.sh
TESSORA_RESEARCH=approved tests/m2.sh
TESSORA_RESEARCH=revoked tests/m2.sh
tests/shadow.sh
tests/restore.sh
tests/integration.sh -v
out=$(mktemp -d)
tests/verify-edition.sh "$out/reports"  # aggregate exit 1
go build -o "$out/tessora" ./cmd/tessora
"$out/tessora" check-history-profile --root "$TESSORA_VERIFY_ROOT" --profile profiles/history-v1 --sandbox docker-local --report "$out/profile.json"
```

## Results and remaining gates

On the candidate combined with main, vet, race, offline verification, fork validation, 40 Python tests and the full local integration script passed. The generic race run skips service-dependent suites. Dedicated runners exercised PostgreSQL 16.16, signed JetStream result recovery, SeaweedFS, Chrome, M2 and shadow scenarios. The restore test ran separately with two network-isolated PostgreSQL containers. No full T35, throughput matrix, physical failure exercise or hosted CI run was performed in this cycle.

The first seven-suite wrapper on `185ced3` failed integration in TestExecution. The [final evidence](evidence/) records all seven suites rerun individually using the same binary built from `ca9f6d7` plus main. The order of independent execution has no bearing on the strict result. Check archived report hashes with `(cd design/stabilization/evidence && shasum -a 256 -c checks.sha256)`.

- Contracts, schemas, database, authority and integration passed. The integration evidence includes all three M2 scenarios, the full shadow suite and focused transport tests.
- Strict histories failed with `intervention_mismatch` (1). At sequence 11 the frozen schedule produced IncidentClaimed where EffectObserved was expected. Counters matched. Live runs provided three Bridge traces with 6, 5 and 2 rows, and two scripted research projections. Each measured three reads, 210 tokens and 285 microUSD settled, zero held. Approved recorded one vote, write and lookup. Revoked recorded zero of each. The separate history-v1 check matched and `releaseEligible` is false.
- Signatures remain BLOCKED (2), `independent_trust_required`. The issuer must confirm the independent public bindings and pin. No fixture key or parent bundle substitutes for that confirmation.
- The original API remains at 43/44 with resolveIncident absent. The separate supported profile passes 43/43. [#10 review](https://github.com/tessora-dev/tessora/pull/10#pullrequestreview-6430055141) asks for a public owner record. [#11 review](https://github.com/tessora-dev/tessora/pull/11#pullrequestreview-6430055201) asks about the scope and lifetime of the second correction mechanism. These decisions stay with the owner.

Next unblocked work is independent re-review of the local candidate, especially accounting authority, the signed worker boundary and report provenance. Release remains closed. No #12–#17 proposal was implemented.

### Hosted verification correction · F6

The earlier local run description excludes later hosted checks. [PR #19 verification on 81c027d](https://github.com/tessora-dev/tessora/actions/runs/50729136709) succeeded. Only TestRouteParity was selected from the integration script. The remaining integration scenarios, M2, shadow and restore were outside that run. The workflow now names these omissions in the summary. This result applies to the reviewed head before the follow-up changes.
