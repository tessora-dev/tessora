# Contract integrity and release rules

## Authority and release order

Use the standalone JSON Schema as the source of each shared type. Generate the corresponding OpenAPI component from that source before client generation. Validate the component map, all diagnostics and their controls, the fixture graph, history oracles and the freeze record in that order. A failed preflight blocks packaging. A missing runtime test remains NOT_RUN.

| Owner | Authoritative input | Derived material | Failure surface |
|---|---|---|---|
| F12 | Standalone schemas | Control API components | Component pointer and first differing path |
| F12 | Error registry | Negative fixture expectations | Fixture ID, phase, code and pointer |
| F11 | Pinned policy, ledger and effect owner | Lookup reservation | SQLSTATE and remaining slot count |
| K05 | Verified confirmation and current authority | Separate resolution and adoption | Incident sequence and output count |

## Component parity

The map in contracts/component-map.json is exhaustive for the control document. Independently enumerate component names and top-level standalone schema basenames, stripping the .schema.json suffix. Normalize ASCII names by lowercasing and removing punctuation. Reject ambiguous collisions, missing pairs or extra entries. The current intersection contains 36 pairs. The map itself has a closed path pattern. Do not accept network references or paths outside contracts.

Resolve local component references against the original OpenAPI document before comparison. For this profile references must be pure local reference objects. Reject unresolved references, cycles or reference siblings. Remove only the top-level standalone dialect declaration after checking Draft 2020-12. Compare canonical typed trees, preserving array order, constraints, defaults, annotations, nullability and additionalProperties. An equivalent local reference may replace an inline definition. A discrepancy fails the package preflight with COMPONENT_DRIFT at the component pointer. This is a build finding, outside the fixture diagnostic vocabulary.

For RetentionHold test the same three inputs through both definitions. examples/artifact-hold.json passes. acceptance/invalid/missing-anchor.json fails at /target/anchorRevision. examples/retention-hold.json passes. Copying the anchor onto a case target must fail. An existing scoped artifact revision is still required by storage. No hold endpoint exists in this edition.

## Diagnostic registry

For every active row of acceptance/negative.json require a unique ID, available positive control, resolvable schema, exact expected key in validationDiagnostics and membership of phase in that key's phases. Fail the entire preflight on unknown codes or unapproved phases. Compare the exact RFC 6901 pointer. For a missing property report its intended path. For a forbidden property report the offending member. A native validator keyword may be attached as detail. Never use vendor-specific prose as an error code.

| Fixture | Phase | Expected | Pointer |
|---|---|---|---|
| forged-system-actor | schema | INVALID_SCHEMA | /actor |
| missing-anchor | schema | INVALID_SCHEMA | /target/anchorRevision |
| zero-budget | schema | INVALID_SCHEMA | /maxLookups |
| missing-payload | semantic | UNRESOLVED_PAYLOAD | /steps/0/payloadRef |
| changed-output | state | invalid_evidence | /output |

The first three failures correspond to additionalProperties, required and minimum. Check the first broken reference before unused payload detection. UNRESOLVED_PAYLOAD has no HTTP mapping. For changed-output verify scope, fresh idempotency key, independent owner and matching claimed version before comparing output to the confirmed bytes. Reject with 422 on mismatch. HTTP malformed_request remains distinct from the offline schema diagnostic. The isolated legacy suite retains its own contract.

## Lookup persistence

Use docs/007-recovery.sql in the original seven-file installation order. The effect service owns the insert and the read-only reconciler requests it. Under the existing transaction order lock the scoped effect, identify the first UNKNOWN timestamp U in ledger version order and read the immutable profile for the run. Move UNKNOWN to RECONCILING before inserting slot 1 in the same transaction. Roll back both operations on any failure. Later reservations reuse RECONCILING without a new version. One committed slot consumes budget even if the process dies before I/O.

The invoker trigger locks the effect, checks the current ledger version against run, task, epoch and state, compares opened_at with U, and enforces contiguous ordinals from 1 up to max_calls. Omit reserved_at on insert. The trigger assigns database wall time after lock acquisition and rejects a timestamp outside [U + (2^ordinal − 1) seconds, U + window_s seconds). Caller timestamps have no authority. Missing effect or profile gives 23503. An existing ordinal gives 23505 after successful lineage checks. Other lineage, gap, budget and time failures give 23514. Service roles cannot update or delete slots.

Use READ COMMITTED and lock in a separate statement before insertion. On transaction abort re-read state and budget. A duplicate is a consumed reservation. Never send from a losing transaction. SQL cannot prove the end of a network request. The effect service must still check previous disposition or expiry, policy revocation, adapter, grant and remaining window before dispatch. No database lock may span provider I/O.

Each examples/lookup-probe.json row starts from an isolated three-call, 30-second profile for run r. Run other exists in the same scope with its own profile. Both have valid local credentials. Only r owns the fixture effect. Seed prior consecutive reservations at their due times with completed responses. Set opened_at to U plus openedShiftMs and observe database time at U plus offsetMs. Treat exact boundary examples as deterministic clock oracles. On real clocks bracket each bound and record observed time. Never supply a caller timestamp as proof of the bound.

For C225 open two assigned connections on one effect. Pause the winner after reservation, race the same ordinal, then commit or roll back. Repeat in reverse order. After commit the other transaction must observe the spent slot. After rollback at most one valid reservation can survive. Repeat while crossing the window end. Require a fresh time check after waiting, isolation of another namespace and zero sends by aborted transactions. Archive the two transaction logs and independent provider observations.

## Version decisions

| Change | Minimum version action |
|---|---|
| Prose clarification, corrected projection, fixture or storage enforcement of an existing rule | Separate errata artifact with new archive checksum |
| New event kind, changed event meaning or incompatible event shape | New history revision, catalog digest, schema and reader |
| Changed workflow evaluation or execution meaning | New interpreter version and pinned replay profile |
| Incompatible worker messages, identity or transport | New protocol version and explicit negotiation |

Apply every applicable version action. These rules apply prospectively after baseline 0.4.7. RecoveryAccepted already belongs to its pinned revision 3. No subsequent event kind may be added to revision 3. Verify the admission digest before replay. Unknown catalogs fail closed. Preserve old readers and signed locks. No in-place conversion of a live run is permitted by this erratum.

Compare the original and current freeze records. Event catalog and history schema hashes must be identical. Only the expanded matrix changes among the three original semantic and test pins. SHA256SUMS covers raw bytes. The ddlSha256 entries and baseArchiveSha256 use lowercase hex over file bytes. Other hash fields use H over canonical JSON. The original freeze record remains tied to the original archive.
