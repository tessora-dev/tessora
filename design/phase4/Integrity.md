# Phase 4 · Bridge and M2 integrity

Wave D of the [18-workstream plan](../phase1/Gap-Analysis.md) builds on 20f6929bb200a23251b93b4dc4ae7eed1ea20334. The changes are proposed for isolated use. The production kernel, public contracts, migration chain, original ledger and active histories are unchanged.

## Reproduce

Use the authenticated read-only v0.6.1 directory from [Phase 1](../phase1/Verification.md) as E. The archive SHA-256 is `a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a`. The specification manifest SHA-256 is `7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e`. All 571 files under the frozen kernel matched the separately extracted baseline. Bridge authority SHA-256 is `45c0e77aedc1d9e5f9cab4f30d94c8a1c4bf7c463c571ad2712c624a6b401014`.

Measured with Go 1.25.3 on darwin/arm64, Docker 29.8.2, PostgreSQL 16.16, nats-server 2.14.1, Chrome and local test keys. The shell harnesses provision and remove their own databases. They require no live provider or deployment credentials.

```sh
export TESSORA_VERIFY_ROOT="$E/spec"
F="$TESSORA_VERIFY_ROOT/frozen/tessora-0.4.7-errata-2"
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate --profile tessora.io/v1alpha3 --root "$F" "$F/examples/fork.yaml"
go mod tidy -diff
go vet ./...
go test -race ./...
tests/shadow.sh
tests/m2.sh
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B -m unittest discover -s sdk/python -v
python3 -B -m unittest discover -s tests -p test_parity.py
python3 tests/parity.py --known
TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome' tests/integration.sh -v
shasum -a 256 -c design/phase4/changed.sha256
```

## Measured outcomes

[Selected observations](observations.txt) include actual PostgreSQL blocking PIDs, SQLSTATEs and history digests. PIDs and durations vary. The edition fixtures set the scenario clock to 2026-12-19 UTC. PostgreSQL supplies real storage time and lock ordering. The synthetic identities, proofs, service decisions and accounting references have no authority outside these tests.

|Gate|Result in the isolated profile|
|---|---|
|W09 BR01–BR03|PASS. All six POST routes use the frozen authority map. Missing peer, mismatched subject, missing origin, tampered proof and wrong permissions fail. Retried creation/start and conflicting keys follow the original receipts. A forced second-dispatch collision rolls the entire start back.|
|W09 BR04–BR06|PASS. Life, lost reply and refused traces match all three frozen digests. Foreign scope/run, stale version, migration, bad audience, missing protected approval and revocation fail closed. Independent kernel connections race the same signed request and the renewed proof after reconnect. One run and two branch dispatches survive.|
|W09 active drain|PASS. The first regression failed with `inactive` on an existing worker result. Suspension now stops claims and records prior results without advancing the graph. The busy barrier refuses early completion. After two completions the join count remains zero until resume and becomes one after resume. Cancellation releases outstanding slots.|
|W04 B01–B05 storage prerequisites|PASS. A non-superuser installed 050, 053, 054, 055 and 060 together after a rollback trial. Reinstallation refused. Installer membership revoked and login disabled. Ten isolated logins with one explicit role each, 55 forced-RLS tables, 479 column grants, deletion denial, cross-tenant and namespace reads checked. All 35 original negative writes or reads returned the specified SQLSTATE.|
|W04 C401–C409|PASS. Only the matching child committed. Root generation seven, missing allocation, overdue tick, suspended-to-paused transition, wrong schedule owner, bundle triage and missing operation link failed. The second current tick waited and received 23505.|
|W12 C426–C427|PASS. Checked principal types, scope, permission and object predicates for 30 authority entries. The single-seat M2 trial denied worker impersonation, directory rotation, stale MFA and a changed form. The supplied signed receipt committed once. Policy revocation denied replay and effect admission. Legacy T13–T16, browser and card rotation, disabled adapter and pre-submit revocation passed.|
|W03 C398–C400|PASS. The fourth 100-token reservation against 300 failed. Both direct row-lock and service races observed a real waiter. Commit left parent/left/right at 300/100/100 with loser 23514. Rollback allowed 300/200/0. A 65-token, 85-microUSD settlement charged one call per ancestor once. Unknown evidence retained the hold.|
|W03 liability|PASS. The 70-token, 175-microUSD measurement against 100/145 quarantined the route. Self-adjudication, self-settlement and unknown disposition failed. Independent closure posted 70/145 once on each leg and retained the 30-microUSD excess in the original measurement.|
|W13 C428–C429|PASS. Verified the signed fixture bundle and Host, topological closure, reachability, immutable version names, publication replay, sealed membership and revocation. An authorized Host omission returned `host_not_allowed`. Hidden objects returned HTTP 404 `invisible`. Unpublished, revoked and foreign bindings were unavailable. No extra preparation was created.|

## Boundaries and open gates

- The additional Go handlers run in isolated test compositions. Bridge uses simulated certificate status, the fixture issuer and a pure fork. There is no deployed listener or protected effect issuer. The renewed-proof race uses two deliveries of the supplied renewal. Distinct new issuer signatures and live mTLS remain unverified.
- B01–B05 evidence covers prerequisites. The M2 command path intentionally accepts only the direct single-seat approval profile. Directory, MFA, object rights, approved content and accounting proofs are supplied by isolated resolvers. Full delegated quorum, all production object policies, identity-provider integration, live route quarantine and multi-revision charge carry-forward require further evidence. The authority matrix checks are independent of public HTTP route registration.
- The optional interaction adapter receives only the authorized view. NewChat presentation stays in [examples](../../examples/newchat/card.go). The default legacy mount remains compatible. The two reviewed file hashes were refreshed. The dependency check excludes application imports from both reducers, M2 and the adapter contract.
- Both readers, vet, race, Python checks and disposable integration passed. The [Phase 1 reports](../phase1/evidence/) reproduced byte for byte. Contracts and schemas passed. Signatures, histories, database, authority and integration remain BLOCKED in the offline verifier. The dedicated harnesses supply separate observations. Strict legacy parity still fails on `resolveIncident` at 43/44. T35 was skipped and remains unmeasured.
- Independent review of identity, ledger, migration and effect ownership remains required before promotion. Roll back the branch and discard the disposable databases. No production data was migrated or upgraded. Wave E starts with W05 under the existing freeze. Keep live routing disabled.
