# 0.6.4 local integration | #18 and #19

0.6.4 names a source integration milestone. The specification under
verification remains the signed 0.6.3 candidate. Its attestation covers
the candidate message only. No new signing, binary attestation, production
approval or change to a remote branch follows from these tests.

The integration branch is `codex/integration-0.6.4`. Test source **59fd35e0d826670c1e2ea6a9ce41a0182919f2f6**.
Use that object for all comparisons. The later evidence commit only
records results.

## What was integrated

PR #19 at `f7962078cd61e559bc54690c6f6cced60b5ab162` already includes
the #2–11 stack through `93e05174375f1798b73428404095635be634cdab`.
The 18 first-side commits through `0b3d8a46963f4a1bca93579bce73a83d0fe680fb`
touch 207 file changes (including two renames), with 27,763 insertions and 1,154 deletions.

| Area | Commits in that area | Review scope |
|---|---|---|
| Studio and platform | 1a14993, 50f353c, d7fe265 | Main guidance, pack selection in host and Studio, agent catalogs, shipment and procurement storage |
| M2 | 3544d6b, a73a35e, 2b38bb0 | Service denials, lookup-only recovery, F7 settlement, preflight, upgrade and offline withdrawal |
| Verification | 3f9f261, f8c3d7c, be2e56f, a58171f, 45f4203 | Report isolation, evidence, supported API, replay ordering and trust inputs |
| Candidate and issuer | 83cdc24, 3947865, 8301c71, a7c9a3b, dfd587b, f53d038, 0b3d8a4 | 0.6.2 delta and issuer custody, 0.6.3 fixture reissue and signed acceptance record |

Local merge `7cc6702508a1708c0522d0f8a70f81a6c5fcb26d` has that first
parent and main `7371217c4f16c9a988e42475845a1dadc6c423b2` as its second.
Its 649-file tree `183885b8392ed9fcaf7b063609690419da651f82` equals the
first parent's tree. The nine main-side blobs were already present,
including the Studio index, v0.4–v0.9 handoffs, r01 and internal guidance.

```sh
git log --oneline --reverse f796207..0b3d8a4
git diff --name-status f796207 0b3d8a4
git diff --exit-code 7cc6702^1 7cc6702
git diff --exit-code 7371217 59fd35e0d826670c1e2ea6a9ce41a0182919f2f6 -- design/r01-studio.md design/studio internal/AGENTS.md
git diff --stat 7cc6702 59fd35e0d826670c1e2ea6a9ce41a0182919f2f6
```

## Regressions

* An invalid stored graph on the oldest timer or exhausted lease formerly
  returned INVALID_SCHEMA on every sweep. The run now records one
  PINNED_PLAN_UNAVAILABLE incident. A separate valid run reaches timeout
  or its own ATTEMPTS_EXHAUSTED incident. Tests cover PAUSING, cancellation
  of the affected visit's timers, reuse of its signal correlation, pending
  human work, child cancellation and sibling lease fencing. The intermediate
  bba17dd left one signal timer and two human timers active. Database read
  errors still abort the transaction. No replacement plan is substituted.
* A damaged provider record previously turned an unknown payment into
  PAID. The simulated ERP checks intent, kind and token format. Wrong kind
  and malformed tokens leave the payment unknown until the original
  record is restored. A separate injected unknown order without a ledger
  entry performs one submit, one lookup and zero resends. The private
  fixture directory is trusted. A matching token shape cannot establish
  identity or authenticity for a real provider.
* An older same-graph inspection previously replaced the latest execution.
  The browser checks the timeline and canvas against reversed responses,
  changed input, draft replacement and access denial. These responses are
  controlled in Chrome. The service also exercises actual draft editing.
  Node covers the CSRF change. No live revocation notification, Figma or
  assistive technology test is implied.

## Corrections after cross-review

Claude identified two cases in bba17dd. Both were reproduced in
disposable PostgreSQL. W07's stale wait retained its partial unique index
entry. Cleanup now runs in the incident transaction and the test creates
another wait on that same correlation. A scheduler without a pack also
turned an intact wait into a permanent incident. The new reader compares
the stored graph plus lockfile to their canonical digest and the run pin.
When those agree but local compilation fails, Tick persists a single
PINNED_READER_REQUIRED event per visit and defers that reader for 30
seconds. The waiting state, deadline and correlation survive. A different
pack can resume immediately. The hint identifies the pack ID and version,
so processes with the same ID and version share the delay. It grants no
authority. Expiring an exhausted lease needs no successor, and the final
attempt limit still applies.

TestPinnedReaderHandoff exercises an unconfigured reader, another due
core call, a repeat after backoff, and the original pack taking over.
A vendor map was discarded as the control because it too requires the
application pack. Agy's broader questions about arbitrary failures in
effect and abandoned-work scans remain outside the two scheduler paths
tested here.

### Migration and rollback

Apply [012](../../migrations/012_reader_retry.sql) after 011, before
starting the updated scheduler. Check both nullable columns, the
reader_retry_pair check and runtime column grants. The control job probes
only reader_retry_at when resuming. A manually drifted schema needs
inspection. Dockerfile, Compose, the rehearsal image and cmd/control
include 012. TestUpgrade ran the job twice on an older database. A separate
network-isolated PostgreSQL 16.16 probe applied 012 over a live timer
fixture, verified the original deadline and correlation, rejected a partial
pair and a cross-namespace update, then removed the columns in that
disposable database and repeated the checks after reapplication.

To back out, stop scheduler writes, preserve the database and history,
and restore the prior application version with the nullable columns left
in place. Keep incompatible readers off that scope. No automatic down
migration or history rewrite is provided. A terminal incident still
requires investigation. A schema change cannot undo a payment.

## Reproduction

Use an isolated checkout of the test source, cached dependencies and
local test images only. The PostgreSQL 16 harness needs Docker,
SeaweedFS, nats-server and OpenSSL. Set TESSORA_TEST_CHROME to a local
Chrome executable. Use Python 3.11+ with tests/requirements.txt installed.

```sh
unset GOPRIVATE GONOPROXY SSH_AUTH_SOCK SSH_AGENT_PID
export GOPROXY=off GOWORK=off GOENV=off GOTOOLCHAIN=local
go vet ./...
go test -race -count=1 ./...
python3 -B tests/verify.py
for suite in tests tests/matrix tests/staging sdk/python; do
  python3 -B -m unittest discover -s "$suite" || exit 1
done
python3 -B tests/parity.py --profile legacy-supported-v2
sh tests/integration.sh -v
sh tests/restore.sh
sh tests/load.sh smoke
```

For the seven suites follow [the 0.6.3 internal candidate procedure](../release-gates/Verification.md)
with the authenticated spec directory, parent archive, external registry,
current approved policy, public key and existing attestation. Run
`sh tests/verify-internal.sh --edition-063 "$OUT/new-reports"` once into
a fresh private directory. A missing or expired policy blocks reruns.
Keep the original strict check separate. `python3 -B tests/parity.py`
still exits 1 for the absent resolveIncident operation.

## Test scope on 59fd35e

Each count covers top-level Go tests in a separate invocation. The
invocations overlap. Child entry points, gated load and missing external
inputs are among the skips. Each row retains its own skips.

| Invocation | Pass | Skip | Fail |
|---|---:|---:|---:|
| Go race, offline | 132 | 112 | 0 |
| Disposable service harness with race | 203 | 41 | 0 |
| Restore harness | 3 | 0 | 0 |
| Spec and archive supplement | 56 | 1 | 0 |

The supplement ran `go test -race -count=1 -v ./internal/verify ./cmd/tessora ./internal/floweditor`
with TESSORA_VERIFY_ROOT set to the authenticated spec directory and
TESSORA_ARCHIVE to the consolidated 0.6.1 ZIP. TestSigningRequest lacked
the older v0.5.5 TESSORA_PARENT input. TestIssuerCLI, TestEditor and
TestEdition063Preflight passed. Vet, the offline verifier and 75 Python
tests passed. Supported API parity was 43/43. The legacy failure was
preserved at 43/44.

The separate T35 smoke run on a shared host completed 1,593 tasks in
20.12 seconds (79.17/s), with ready-to-dispatch p95 of 1,272 ms.
The final 1,693 accepted tasks included drain, with zero duplicate
acceptances, failures or pending tasks. This is a short functional
measurement. Sustained T35 and cross-host R03 remain open.

OpenCode checked the main blobs, the two implementation commits,
all 16 changed files, four migration references and all 32 reviewed
source pins. The reviewed route manifest covers the host and fixture
changes. It does not pin SQL. Phase 1 source snapshots remain historical.

## Independent review and existing signed profile

Claude Code reviewed bba17dd and then 59fd35e in the same Orca session.
The final read-only review confirmed cleanup of broken waits, deferral
of intact waits, the two independent receipt checks and the Studio
draft/403 scenarios. It found no unconditional blocker for this local
scope. Test execution was by Commander.

Do not mix different application profiles on schedulers or result
consumers handling one namespace. A graph that compiles without the
application may still require its runtime map projection. A mismatched
consumer may also reject a result until leases expire. These pre-existing
paths are outside the Tick handoff test. The default server operates in
acme/lab and control in acme/staging. Both Compose scheduler definitions
select the same base configuration. These source settings are not proof
of any running deployment. Confirm common pack/version and queue
isolation before rollout. An unresolved reader event needs operator
attention. No automated alert is installed.

An existing Compose volume does not rerun initialization scripts.
The readiness probe cannot certify 012. Before enabling the scheduler
check that the following query returns five true values in the target
database. Stop on drift. For a new deployment also verify a scoped timer
update on a disposable copy.

```sql
SELECT
  EXISTS (SELECT FROM pg_attribute WHERE attrelid='wf.timers'::regclass
          AND attname='deferred_reader' AND atttypid='text'::regtype AND NOT attisdropped),
  EXISTS (SELECT FROM pg_attribute WHERE attrelid='wf.timers'::regclass
          AND attname='reader_retry_at' AND atttypid='timestamptz'::regtype AND NOT attisdropped),
  EXISTS (SELECT FROM pg_constraint WHERE conrelid='wf.timers'::regclass
          AND conname='reader_retry_pair' AND contype='c' AND convalidated),
  has_column_privilege('tessora_runtime','wf.timers','deferred_reader','UPDATE'),
  has_column_privilege('tessora_runtime','wf.timers','reader_retry_at','UPDATE');
```

This is a presence and privilege check. Compare the constraint definition
to 012 before accepting a manually altered database.

The initial wrapper precheck stopped on an enclosing directory. The
correct input is the authenticated spec subdirectory. An earlier pass
on bba17dd was superseded by a full run of the same gate on the final
code. The two policy checks below bracket that final run.

* Precheck `2026-12-25T10:58:18.399785Z`
* Postcheck `2026-12-25T11:06:50.183556Z`
* Matching message, policy and issuer key digests, no signing agent
  contact, wrapper exit 0, candidateSignatureVerified=true and
  releaseEligible=false. All seven report schemas and their referenced
  evidence hashes were checked against the on-disk bytes.

| 0.6.3 suite on 59fd35e | Outcome | Evidence SHA-256 |
|---|---|---|
| contracts | PASS | `dc30e13964cb88e8d2517b7b55e59f26697944a65f1609399e0a730f5ac845fe` |
| schemas | PASS | `6f5f8fd76f4b321f28aec7338fae58036701d882b0fa1486f9b9bf0b98e4b0a8` |
| signatures | PASS | `d19da689fc213bd81eb17b6bdce94dc06046808ae3f55c1ce4ad2dc975270800` |
| histories | PASS | `9533ab7e25f2350631a2d28edb1f778b318f3478d21e137021b492e568ca45dc` |
| database | PASS | `0f59799b7fba9dfbaf949de9cbd2da3cecad95ae4980ff1aee83b24145edb8cd` |
| authority | PASS | `cb8d52bece804bd5b2b4112eb624b0a167a03e846b8a5c8aeda8ebde761e75ef` |
| integration | PASS | `e31926c2f31f311b300a6880cb240091d92a41e4bbaaf94320da6f5ef56920be` |

The legacy strict failure at event 11 and the separate API exception
remain visible. The new integration run does not establish legacy issuer
identity. No hosted CI or deployment was requested. Next isolate a
workflow versioning pilot for maintenance, preserving the original
execution digest when a new draft is published.
