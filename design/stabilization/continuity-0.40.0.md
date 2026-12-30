# K05 / B03 · Workflow continuity 0.40.0

This additive wf/v1 extension builds on [lifecycle recovery](lifecycle-0.39.0.md).
Upgrade the API, schedulers and recovery readers together. Finish pending
pause drains and resume legacy paused trees before upgrading. Drain new
trees and mixed successors before reverting. No schema migration or new
operator role is needed. Domain assignments and external writes stay in
their own Packs and adapters.

## Automatic continuation

Enable TESSORA_WORKFLOW_RECOVERY=1, set TESSORA_CONTINUE_AFTER to an
event threshold from 4 through 4096 and set TESSORA_CONTINUE_MIXED=1.
The last flag defaults off. A scheduler checks the threshold at a settled
typed root call or Map window. A new generation requires at least one
newly completed item. It carries the ordered prefix, control frames,
initiator, verified compensation stack and original absolute deadline.
Historical children and their decisions stay with the closing generation.
The seal, timer transfer, successor and receipts commit together.

A live child, unresolved retry, multiple active branches, expired deadline
or human-task rows on the root prevent a cut. An ordinary ineligible
checkpoint continues under the original scheduler rules. Contradictory
evidence stops progress. No active human authority, external submission
or unverified outcome can move with the checkpoint.

## Inspect and upgrade

Use the scoped workflow operator session, CSRF and idempotency headers
from 0.39 at POST `/v1/namespaces/{namespace}/registry/runs/{id}/recovery`.
Use a root segment. Initiators, child targets and service targets remain
excluded. Fetch status for pendingVisit and revision. Supply a published
release ID in the same namespace.

```json
{"action":"previewUpgrade","target":"<pendingVisit>","revision":7,"release":"<release-id>"}
```

The response includes compatible, revision and the first issue. Examples
include input_schema, variables, node:first, boundary:review, capabilities,
prefix_reentry and unsafe_checkpoint. The probe rolls the actual transfer
back to a savepoint. Access auditing remains. A stale revision, missing
permission or corrupt evidence can still return an error. A positive
preview reserves nothing. Recheck status on conflict.

```json
{"action":"migrate","target":"<pendingVisit>","revision":7,"release":"<release-id>","reason":"version_upgrade","reference":"OPS-40"}
```

Only a higher three-part version of the same workflow can change the
unexecuted suffix. The input, executed nodes, checkpoint contract and edge
labels must agree. Controlled plans preserve variable declarations,
capability pins and the definitions of other calls, Maps, human tasks and
waits. The suffix cannot return to the executed prefix. Active loop frames,
fork branches and repeated checkpoints cannot migrate. Signal checkpoints
still require the segmentable profile. No arbitrary frame conversion occurs.
Use the same key and command after response loss.

## Pause and resume

Use the existing changeExecution actions pause, resume and cancel on the
current root with its revision. A tree operation holds parent locks before
child locks. Current live branches change together or roll back together.
Active leases in a child-bearing plan cause a conflict. Retry after they
settle. A simple run without child dependencies or waits can still drain
as PAUSING. The tree flags canPause and canResume indicate root status
only. They confer no authority and do not guarantee lease availability.

Time continues during a pause. No timer fires on a paused run. Human
mutations are blocked and signals are buffered. Resume checks ancestor
deadlines, processes eligible signals once by receipt time and rotates
queued dispatch IDs. Expired subtrees await cancellation by the ancestor
timeout without consuming buffered facts or reissuing their work.

## Cross-generation inspection

```json
{"action":"lineage","limit":2}
```

The [request schema](../../contracts/workflow-recovery.schema.json)
allows one through eight generations per page, optional from and through
bounds or a signed cursor. Trees correspond to segments in order and
carry the generation and root ID. Each tree retains the 0.39 scope,
metadata-only view and size limits. Each tree uses its own statement
snapshot. A concurrent root revision change can invalidate the page.
Restart the listing on a stale cursor. Use events for incremental reads.

## Reproduce

```sh
TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 6m -v -run '^Test(Continuity040|Lifecycle)'
```

The tests use disposable PostgreSQL and an S3 fixture. The compensation
case exits a subprocess after inserting the successor and releasing the
savepoint, before the outer COMMIT. It checks rollback, a fresh cut and
exactly one reversal on cancellation.
