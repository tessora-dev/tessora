# Phase 6 · Operations and release evidence

Wave F of [the updated plan](../phase1/Gap-Analysis.md) builds on `f55c12ef464ec146620b454fd7f2d553a90d0fbf`. **Release remains blocked.** No cluster was changed. No production writer was enabled. The kernel, DDL, public contracts, deployed routes and dependencies are unchanged. The CLI supplies a fixture driver from `examples/procurement/replay`. The research observation adapter lives under `examples/research`. The existing dependency guard keeps all application packages out of both reducers, M2 and the native SDK.

## Reproduce from the repository root

Follow [Phase 1](../phase1/Verification.md) to authenticate and extract the consolidated and parent archives. Set `E` to the extracted edition, `TESSORA_ARCHIVE` to the consolidated ZIP, `TESSORA_PARENT` to the separate v0.5.5 ZIP and `TESSORA_BASELINE` to the frozen directory extracted from that parent. Export these variables. Archive SHA-256 is `a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a`. Spec manifest SHA-256 is `7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e`. All 571 frozen files matched.

Use a reviewed local source checkout with cached Go and Python dependencies, local Docker with `postgres:16-alpine`, OpenSSL, nats-server, Chrome, kubectl and sufficient free space. Use a disposable development environment. The drivers start local processes and create disposable databases. The verification commands reference the authenticated edition read-only. The report schema retains its required edition literal `0.6.0`.

```sh
export TESSORA_VERIFY_ROOT="$E/spec"
export TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
F="$TESSORA_VERIFY_ROOT/frozen/tessora-0.4.7-errata-2"
out=$(mktemp -d)
shasum -a 256 -c design/phase6/changed.sha256
diff -qr "$TESSORA_BASELINE" "$F"
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate --profile tessora.io/v1alpha3 --root "$F" "$F/examples/fork.yaml"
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
python3 deploy/rehearsal/images.py "$out/oci" --check
kubectl kustomize deploy/rehearsal > "$out/paused.yaml"
uv run --offline --no-project --with-requirements tests/requirements.txt python -B deploy/rehearsal/test_overlay.py -v
tests/load.sh smoke
python3 -B -m unittest discover -s tests/matrix -v
tests/matrix.sh full > "$out/full.log" 2>&1
python3 -B tests/matrix/report.py "$out/full.log" > "$out/matrix.json"
for mode in broker database restart
do
  tests/matrix.sh "$mode" > "$out/$mode.log" 2>&1 || exit 1
done
tests/verify-edition.sh "$out/reports"
```

The last command runs all seven suites and returns 1 for the frozen ordering conflict described below. Explicit `--database docker-local` selects the database and authority drivers. The integration suite and live portion of histories require `--sandbox docker-local`. Missing mandatory drivers block verification (C417). A reproducible offline mismatch still fails even when the live driver is omitted. Tool failures take precedence over mismatches and missing prerequisites. Use `TESSORA_TRUST` and `TESSORA_TRUST_SHA256` only with an independently authenticated public fixture key set and its separate pin. The checkout's test scripts run under the caller's local permissions. Review them before opting in.

## W16 · Visible decisions and operational signals

C434–C435 exercise `GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/explanations/{digest}` inside the isolated M2 service harness. A protected send needs fresh human and service checks, safe headroom, and a committed audit pointer alongside its durable intent before provider I/O. A failed audit prevents the write. The provider receipt and the reconciliation decision commit together. A retry after a lost response used one lookup, correlated the send and receipt by trace and added no further decisions on replay. A second identical denial preserves the same evidence and returns a denial again. The audit reader checks live scope generation and operation permission plus separate decision and proof visibility. An authenticated reader saw `revoked`, policy digest, recorded authority version 1 in the response header, one proof and truncation. The hidden ancestor, prompt and credential markers were absent. Empty visibility, stale generation and foreign scope returned 404. Missing permission returned 403. An unbound service returned 401.

Metrics aggregate scoped SQL decisions with fixed labels. Duplicate effects and negative headroom stop new dispatch. The capacity helper takes eight daily nonce inventory readings, uses the higher of mean and peak growth, warns below 30 days, escalates below seven and sheds at one day or less. No purge or new grant. These tests exercise injected observations. Continuous collection, all-stage trace emission and production identity wiring remain open.

## W17 · Fixed demand and separate fault trials

[Full log](full.log) and [windows and medians](matrix.json) record the seed-60 run with harness revision `17ae204f4d96ddbfe9772b601166adc22f5b9733`. The same harness hashes appear in each fault log. Other verifier work continued during measurement. The [first run](rejected-wrapper.log) at `8a74387` reported shell errors after the Go test passed because the wrapper was edited mid-run. Both disposable services exited. We excluded that run, added a log rejection test and reran smoke and the entire matrix with a stable wrapper. The test host was an Apple Mac16,8 with 14 cores and 24 GiB of RAM running Darwin arm64. OrbStack exposed 14 CPUs and 12,598,894,592 bytes. Go 1.25.3, NATS 2.14.1, Docker 29.8.2 and PostgreSQL 16.16 used loopback. PostgreSQL ran with fsync and synchronous commit on, compressed WAL and a 192 MB max WAL setting. A 64-connection pool served all cells. The log pins the PostgreSQL image ID. Each cell used a separate 16 MiB file-backed work queue with one replica, discard-new, explicit ACK, 30 s ACK wait and 256 pending ACK limit.

Twelve cells ran concurrently with other local tests. Each used one or eight worker subscriptions, one, 16 or 64 clients, and isolated or shared root keys. The client offered 80 jobs every five seconds per cell after a 60-second warmup, for five 300-second windows. The four equal groups performed a pure hash, a lookup at 95 synthetic microUSD, a paired wait and approval, or a simulator journal write. The harness re-delivered 5% of jobs. Workers are in-process subscriptions calling a SQL service. This measures a synthetic handoff at fixed demand. It does not establish saturation capacity or independent worker performance.

Elapsed durations use Go's monotonic clock. Latency runs from client submission to the last ACK including deliberate retries. Queue age ends at the callback and lock wait includes the advisory lock round trip. Both use the final delivery sample. Drain measures elapsed time beyond the scheduled end through the empty consumer check. The simulator journal has no uniqueness constraint. C436–C437 require exact effect and distinct-key counts and reject duplicate effects regardless of throughput. The comparator accepts a matching reference via `--reference FILE --sha256 HEX` and flags median throughput loss over 10% or p99 growth over 20%. No pinned reference was available. **No regression verdict.**

The 60 measured windows recorded 288,000 completions, 14,400 deliberate retries and 72,000 distinct effects. Every window recorded zero failures and timeouts and 23.75 synthetic microUSD per success. Each value below is the median across five windows.

| Root | Clients | Workers | p50 ms | p95 ms | p99 ms | Queue p95 ms | Lock p95 ms | Drain ms | Jobs/s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| isolated | 1 | 1 | 3.442 | 9.748 | 33.813 | 2.54 | 0.588 | 12 | 15.9993 |
| shared | 1 | 1 | 3.432 | 9.918 | 32.418 | 2.574 | 0.574 | 12 | 15.9993 |
| isolated | 1 | 8 | 3.395 | 10.054 | 33.288 | 2.528 | 0.58 | 12 | 15.9993 |
| shared | 1 | 8 | 3.425 | 9.879 | 32.776 | 2.597 | 0.575 | 13 | 15.9993 |
| isolated | 16 | 1 | 52.602 | 143.114 | 263.554 | 138.51 | 0.56 | 13 | 15.9993 |
| shared | 16 | 1 | 52.214 | 140.78 | 273.026 | 132.389 | 0.572 | 13 | 15.9993 |
| isolated | 16 | 8 | 13.887 | 66.296 | 224.884 | 53.803 | 1.991 | 11 | 15.9994 |
| shared | 16 | 8 | 45.203 | 165.745 | 252.262 | 133.002 | 43.047 | 13 | 15.9993 |
| isolated | 64 | 1 | 180.292 | 372.461 | 612.774 | 368.128 | 0.575 | 11 | 15.9994 |
| shared | 64 | 1 | 179.043 | 374.837 | 614.927 | 370.833 | 0.566 | 12 | 15.9993 |
| isolated | 64 | 8 | 58.253 | 225.657 | 259.996 | 220.37 | 2.131 | 12 | 15.9993 |
| shared | 64 | 8 | 153.469 | 332.322 | 549.736 | 309.674 | 48.001 | 13 | 15.9993 |

At 64 clients, increasing subscriptions from one to eight reduced median p99 from 613 to 260 ms for isolated keys. With a shared root it fell from 615 to 550 ms. At eight subscriptions the shared root had 48 ms median p95 lock wait versus 2.1 ms for isolated keys. Fixed demand kept throughput near 16 jobs/s per cell. These figures describe this host and workload only.

[Broker](broker.log), [database](database.log) and [subscription](restart.log) trials each used eight subscriptions, 64 clients and one shared root. At 150 seconds between bursts, each interrupted one component. Reopening the same broker store took 1.177 s to reconnect and inspect the durable. Terminating a checked-out PostgreSQL connection took 14.48 ms through pool ping. Replacing subscriptions took 17.80 ms. Each run recorded 4,800 successes, 240 deliberate retries, 1,200 distinct effects and zero failures or timeouts. These are resumption checks between bursts. Whole Runtime process failure during an active write and regional failure remain unverified.

## W18 · Isolated restore and reversal

C438–C439 used two separate PostgreSQL containers with networking disabled, a synthetic four-row ledger and a sealed, stopped JetStream store copied to an independent directory. A fresh database restore and two loopback broker readers agreed with the pre-stop pin on keys, counts, tail, open task, timer, hold, effect, pilot privileges, stream digest and ACK floor 2. Unresolved sends and changed dispositions prevented activation. The test restored old routing under a fresh epoch before writing, fenced it again, admitted one canary write on the candidate, then refused reversal and left both writers closed. The witness stores exclusive epoch claims outside either backup. It requires a single externally coordinated operator and retained independent storage. Losing a reply consumes a claim. Never infer a fence from an unreachable writer.

The [rehearsal overlay](../../deploy/rehearsal/kustomization.yaml) pins reproducible local Linux arm64 control and worker OCI manifests for the existing staging binaries. Two builds matched. Tests render the five zero-replica deployments, two suspended jobs, distinct accounts, resource bounds, default deny and paused pending/age scalers. Registry names are placeholders. No image publication, live readiness negotiation, cross-region rollout or migration of a production store was attempted. T36 and T37 separately exercised the legacy recovery paths.

## W07 · Verification and release decision

The seven [suite reports and evidence objects](evidence/) and [selected observations](observations.txt) distinguish local tests from release evidence.

| Suite | Observed result and scope |
|---|---|
| Contracts | PASS. The separate parent matched all 571 frozen files. |
| Schemas | PASS. 301 controls, 24 additional schemas, 113 operations and 123 examples. All 45 structural and 73 later-stage negatives matched their phases and pointers after the corresponding valid controls passed. |
| Signatures | BLOCKED. C416 exercised 52 controls, 156 mutations and two wrong-purpose controls. Independent trust is missing. |
| Histories | FAIL. Commitments cover 68 histories and 936 rows. Of 63 reset-state simulations, 62 matched and one diverged. Both research schedules and all three Bridge histories matched in five separate scenarios using the isolated services. |
| Database | PASS locally. Fresh install, rollback, 55 forced RLS tables, 479 column grants, 10 role switches, 35 storage probes and live two-session commit and rollback races. |
| Authority | PASS locally. OpenAPI security, errors, role and scope checks plus revocation and denial observations. |
| Integration | PASS locally. Three M2 runs, shadow Bridge and JetStream cuts, isolated reference applications and provider recovery. Both measured research histories matched separately after execution. |

### Frozen ordering conflict

The driver receives the virtual clock, actor, command, referenced inputs and opaque event ID allocator. The comparator reads the golden rows separately. The 63 simulations comprise 19 frozen schedules, 21 case and operations schedules, 15 registry, dynamic and integrity schedules and eight engineering schedules. Simulated counters are local projections. They do not constitute signed attestations from independent providers. The five live scenarios use local service roles, test trust and simulated providers. Erratum (#19): the five non-simulation histories are three observed Bridge histories and two scripted research projections; measured service counters from the research runs are recorded separately and do not turn the projections into observed histories. This note does not rerun the suite or change the historical FAIL above. The [histories report](evidence/histories.json) points to the full measurements.

Frozen `docs/simulation.md` makes step order the sole tie breaker at the same millisecond. C215 forbids implicit tie breaking. In `acceptance/schedules/history-publish-lost.json` the human `claimIncident` is step 6 and the provider `lookupReply` is step 7. Both occur at 4,000 ms. The resulting event 11 is `IncidentClaimed`. The frozen `examples/history-publish-lost.json` instead has `EffectObserved` with state `CONFIRMED` at 11 and records the claim at 12. Both runs yield 17 rows, one provider write, one lookup and one exit.

| Input | Canonical history SHA-256 |
|---|---|
| Original scheduled order | `426b3c773b73f0d6a7c63e38e5ad4e4eac86d963751371033683ab51d5dcc9bf` |
| Expected history and isolated swap of steps 6 and 7 | `e41c8ec63ff83a850b34fd4db500f61a74fba4f6b380e17717ef082c00db6727` |

`go test -count=1 -v ./internal/verify -run 'TestInterventions|TestRejectOrderBeforeStart'` checks the original discrepancy, swaps only the two inputs in memory and also rejects duplicate order before starting a run. That diagnostic test passes when it reproduces the conflict. The release verifier always uses the untouched schedule and returns FAIL. Review the schedule and expected order with the specification owner. Do not silently reorder tied commands, change the frozen inputs or retry an external effect.

The legacy verifier, Go vet, race tests, SDK tests, browser checks and isolated integration passed. Strict `python3 tests/parity.py` still exits 1 for `resolveIncident`. The known-exception check passed. Legacy T35 ran only the 20-second smoke workload. The 30-minute gate remains open.

## Stop and rollback

Keep routing closed. Obtain an authoritative ruling on the same-time claim, supply independently authenticated signing trust and complete a separate review before any release decision. To withdraw the proposal before use, revert its commits newest first and retain the prior reader, evidence and original stores. Before any new write, verify drained queues, matching scoped checkpoints and fresh fences on both sides before restoring old routing and grants. After a write, stop admission and dispatch, preserve provider keys, holds and pending work, reconcile forward and require fresh evidence. Never reopen an old snapshot with active provider keys.
