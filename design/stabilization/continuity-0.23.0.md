# Workflow continuity 0.23.0

## ADR-013 · Change executions at a committed checkpoint

An execution retains one immutable release. At a safe boundary Tessora
closes the old run as `CONTINUED` and creates a successor with a new ID
and revision 1. A single scoped PostgreSQL transaction holds the old run
lock through both writes and the command receipt. Readers should follow
`SEGMENT_CLOSED.data.next` or operator status until they reach the current
run. A continued segment is terminal and never a successful completion.
A business key is shared context, not a run identifier.

Apply through migration 027 and refresh tenant isolation as in
[the handoff guide](recovery-0.22.0.md). No new SQL schema is required.
Stop older writers before enabling continuity. They cannot enforce
inherited visit budgets or distinguish the original initiator on a
successor. Disabling new cuts preserves existing segments. Drain all
chains before downgrading. Keep old releases readable until drained.

## Operating the engine

Use the existing [OIDC recovery setup](recovery-0.11.0.md). Set
`TESSORA_WORKFLOW_RECOVERY=1` on every participating server. An
authenticated workflow operator other than the original initiator can
inspect and request changes. Studio draft versioning is independent.
Use POST on `/v1/namespaces/{namespace}/registry/runs/{id}/recovery`
with a fresh Idempotency-Key for each intent. Replay an identical command
with the same actor and key after a lost response. Do not substitute a
new key to resolve uncertainty. Cookie writes also require CSRF proof.

Start with `{"action":"status"}`. Use the returned revision and exact
pendingVisit for a wait or failedTask for an incident. These identifiers
locate the checkpoint. Eligibility is rechecked inside the transaction.
Choose one of the following [requests](../../contracts/workflow-recovery.schema.json)
and substitute the real values.

```json
{"action":"migrate","target":"VISIT","release":"RELEASE_ID","revision":3,"reason":"version_upgrade","reference":"OPS-23"}
```

```json
{"action":"continue","target":"VISIT","revision":3,"reason":"history_limit","reference":"OPS-24"}
```

```json
{"action":"retry","target":"TASK","revision":3,"reason":"transient_failure","reference":"OPS-25"}
```

The receipt identifies the old run's new revision, status and `next`.
Successor status includes `previous`, generation and retries. A reference
is an audit label, not an independent authorization. A conflict requires
a fresh status read. Check evidence incidents before any further action.

## Boundaries

* Only independent roots with pure catalog tasks, signal waits, ordinary
  all-of forks and joins, and ends qualify. No child, trigger-fired root,
  human work, effect series, pending compensation, native service or
  agent turn may switch. Preserve domain behavior in Domain Packs.
* A migration requires one live root signal wait, a matching case and
  revision, and a published active release of the same workflow with a
  strictly higher three-part numeric version. The start, required inputs,
  executed nodes, used pins, wait binding, deadline and outcome labels
  must agree. Only future edges and nodes can change. The replacement
  suffix cannot enter the executed prefix. Repeated visits to that wait
  preclude migration. Without a request the original pin remains.
* Same-release continuation also preserves the absolute timeout and
  correlation. A racing signal either reaches the successor or prevents
  the transfer from committing. Persisted history stays with its run.
  The new snapshot carries the input, latest node outputs, visit counts,
  retry budget and checkpoint. It omits older attempts, tokens, visits
  and event lists. The previous snapshot digest and successor budget link
  the adjacent histories. The database remains trusted.
* Set `TESSORA_CONTINUE_AFTER` to an event threshold from 4 through 4096
  on each server to enable automatic segmentation. The default is off.
  After a result, signal or timer advances, the next eligible solitary
  task before dispatch or newly opened signal wait starts a new segment.
  This threshold is a hint. A live parallel region or an ineligible graph
  can exceed it. Each workflow still has finite visit budgets. Historical
  rows remain for audit and the latest outputs still consume space.
  A failed checkpoint evidence check during automatic segmentation rolls
  back the transfer to a savepoint. The accepted result remains recorded,
  no successor is dispatched and the run opens a MISSING_EVIDENCE incident.
  Investigate the ledger before resuming operations. A manual request
  with inconsistent evidence leaves the run unchanged.
* At most 64 operator wait transfers and three targeted retries per
  chain. Automatic segmentation consumes neither allowance. Only a
  committed TASK_FAILED with a matching failed attempt permits retry.
  In a single-level fork, every sibling must already have arrived. Retry
  restores that barrier and binds the exact failed visit input to a fresh
  task. Other branches keep their results. Expiration, cancellation,
  uncertain outcomes and incomplete branches do not qualify. Existing
  child restart and external reconciliation retain their own protocols.

## Reproduce

With cached dependencies, Docker and nats-server installed, run

```sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestSegment'
```

The crash check terminates a test result consumer after commit but before
DoubleAck, rebuilds dispatch and verifies redelivery with a second consumer
connection. These are local service checks. Physical host failover and
production deployment are outside this milestone.
