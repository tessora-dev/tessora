# Phase 5 · Authoring and governed execution

Wave E of the [updated plan](../phase1/Gap-Analysis.md) starts at `9fb30fffbef5c654b7237a6ecb306d7513fca9a8`. This proposal is an isolated profile. The kernel, production routes, migration chain, public wire contracts and dependencies are unchanged. The read-only edition archive has SHA-256 `a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a`. The spec manifest has SHA-256 `7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e`. All 571 frozen files matched the separate v0.5.5 extraction.

## Reproduction

Follow [Phase 1](../phase1/Verification.md) to authenticate the archives and set E to the extracted edition. Use local Docker, PostgreSQL 16, nats-server, Chrome, Go and the Python dependencies from tests/requirements.txt. The [observations](observations.txt) contain selected outputs and log hashes. Run the commands from the repository root.

```sh
export TESSORA_VERIFY_ROOT="$E/spec"
export TESSORA_TEST_CHROME='/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
F="$TESSORA_VERIFY_ROOT/frozen/tessora-0.4.7-errata-2"
shasum -a 256 -c design/phase5/changed.sha256
go run ./cmd/tessora validate examples/fork.yaml
go run ./cmd/tessora validate --profile tessora.io/v1alpha3 --root "$F" "$F/examples/fork.yaml"
go mod tidy -diff
go vet ./...
go test -race ./...
tests/phase5.sh
tests/shadow.sh
tests/integration.sh -v
uv run --offline --no-project --with-requirements tests/requirements.txt python -B tests/verify.py
python3 -B -m unittest discover -s sdk/python -v
python3 -B -m unittest discover -s tests -p test_parity.py
python3 tests/parity.py --known
```

To try the editor, run `go run ./examples/research/cmd/editor` with the same spec root and open the printed loopback URL. Import JSON or strict YAML, move a node by dragging or using the arrow keys, then export source and positions separately.

## Changes and observations

The earlier branch had registry inspection and metering. It lacked a durable preparation protocol, typed resolution, detached flow editor and model recovery for this profile. Legacy validation and frozen fork compilation remained separate controls. Each scenario below uses synthetic identities and fixture data. Timing and row counts are local observations.

| Gates | Observation |
| --- | --- |
| W05 · C410–C413 | Lost funding reply blocked admission until retry. Recovery used one case and one budget. Removing the owner blocked replay. An expired activation produced no admission and stayed closed after two sweeps. Five concurrent requests produced four cases and one quota denial mapped to 429. The HTTP inspection returned `registry_missing` only with enumeration rights. |
| W02 · C396–C397 | The planner waited for the producer, rejected a substituted generation, projected `first.status` into `second.record` and committed one dispatch. A reconnect returned the original bytes. Revoked read authority stopped replay. Corrupted stored content produced one quarantine. |
| W14 · C430–C431 | Two exports after movement preserved canonical source. Chrome exercised keyboard movement, recompilation and unknown-language handling. Invalid positions, cycles, duplicate keys and reviewer drift failed closed. The editor has no publish or activation operation. |
| W15 · C432–C433 | The model gateway lost a reply. The session kept the original key and 100-token reservation through an inconclusive lookup. A second lookup settled 70 tokens once. A context substitution failed before inference. A proposal requesting its own capabilities was charged for inference and blocked without tool execution. |
| W01 via W15 · C394–C395 | Three read operations finished in order 3, 1, 2. The merge consumed verified outputs in plan order and rejected a swap. The approved run recovered one accepted write by lookup after a lost response. Revocation before the vote left zero receipts for approval and zero sends. Both runs settled 210 tokens, 285 microUSD and three calls with no holds. Revision two carried 790 tokens, 715 microUSD and two calls. |

## Authority and recovery

- The planner locks the scope, owner and activation. It persists an immutable intent before case creation and the preparation proof before funding. Case and funding ports use separate credentials. The sweeper checks for admissions and outstanding effects through the trusted service boundary. Cancellation records `CaseClosed` with an expiry reason and retains the tombstone.
- The dataflow compiler has no admission authority. SQL holds ordered commitments to private local artifacts. The planner rechecks generation, reader authority, schema and content before dispatch. The append-only queue is the handoff boundary. This trial did not deploy a distributed artifact backend or a live dispatcher.
- The model receives selected context and a pinned quote. The session controller and metering service hold separate credentials. The local gateway supports a bounded final result. No external model, tool credentials or publication authority enter this path.
- Application mappings, the synthetic records provider, mail arguments and operation identity live in `examples/research`. The test harness stages five signed admissions at fixture time. The designated reviewer uses an injected identity with fresh MFA. The human service issues and verifies a scoped vote using an ephemeral test signing key. The expected fixture approval grants no authority. The effect adapter persists a possible send before starting the isolated keyed provider. Only lookup can recover a lost reply.
- The preparation fixture and the signed parent share a business key. Running both in the same database correctly rejected the second case. The harness uses separate clean databases for preparation, approved delivery and revoked delivery. No fixture or identity was rewritten.

## Limits and rollback

Production wiring, independent signing trust, real provider reconciliation and a second review of identity, accounting and effect ownership remain outstanding. Do not enable live traffic. The integrated offline verifier still reports five BLOCKED suites. Contracts and schemas pass. Strict legacy parity fails on `resolveIncident`. The normal integration run skips T35. Wave F starts with W16 and continues with W17, W18 and full W07.

Stop the local editor and discard only the disposable test databases. To withdraw the proposal revert the Phase 5 commit. No core migration or history conversion is required. For any retained pilot state preserve private artifacts, vote receipts, operation keys and unresolved holds. Reconcile by original key before retiring its adapter.
