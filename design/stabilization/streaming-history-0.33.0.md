# Streaming workflow history 0.33.0

## ADR-023 · Verify one generation in ledger order

A small page could fail with HTTP 409 when the **combined** restart image
and events exceeded 64 MiB. The old reader reconstructed the full JSON
array before checking a single link. This version streams the ledger to
the verifier. It keeps the [0.32 storage formats](terminal-history-0.32.0.md),
[recovery commands](../../contracts/workflow-recovery.schema.json), cursor
keys, worker interface and Domain Pack boundary.

### Reading a history

An ordered statement reads the requested generations and adjacent links
under the caller's tenant and namespace. Each generation provides one
header, the restart state without its event array, and consecutive rows
from `wf.history`. The reader checks the registered release, input, run
identity, state and sequence. It keeps the link endpoints, digest state
and requested page. No event payloads appear in the page.

| Stored representation | Evidence checked on a full read |
| --- | --- |
| Inline | Exact JSONB event objects at the same ordinals, including null data, and equal length |
| Live | Active image, count and rolling proof recomputed over every row |
| Closed | Scope, position, terminal state, count, tail and recomputed proof |
| HistoryRef | Continued state, absent inline array and recomputed checkpoint matching the reference |

The checkpoint remains the SHA-256 of the canonical typed state. The
reader finds the top-level `Events` field structurally, hashes the
canonical bytes before the array, appends each canonical event with its
JSON separators, then hashes the suffix. A similarly streamed tuple
supports old event cursors. Valid prior cursors and checkpoints need
no rewrite. A page stays private until the entire required span passes.
A bad last event can therefore reject a request for just the first event
with `MISSING_EVIDENCE` and no cursor.

A first page of the latest live generation can follow an ordinary append.
Its status, revision and sequence range come from the same ordered read.
The store rechecks the run, epoch, adjacency and chain head. A change
that invalidates the view can still require a retry with the original
cursor. A verified cursor on an unchanged layout keeps the indexed
prefix path. That path trusts the database mutation guards and does not
rescan off-page rows. After an out-of-band restore, complete the existing
integrity checks before admitting traffic.

### Moving the checkpoint

Under the run lock, a live cut verifies the committed sequence and proof
before adding tentative events. It keeps the opener and the fields needed
from task successes, wait openings, missing-reader notices and collection
receipts. The bound is one opener plus four receipts per admitted visit,
using the tree budget of 8,192 visits. Map and call validation reads the
original wait evidence directly from the ledger. A new suffix starts at
the committed count plus one. The transaction writes the continued
image, checks its checkpoint and binds the successor to it. Existing
timer, lease, approval and child completion checks still apply.

Compaction and restoration continue to require the existing authorization
and retention conditions. A rebuilt generation must have the same
checkpoint before the batch can commit. A batch failure rolls back that
transaction. Earlier committed batches keep their existing receipts.

### Capacity and rollout

- The frame reader checks 64 MiB per encoded header or individual
  event payload after the driver reads it. The sum of all events no
  longer trips that check. Ordinary input and dispatch limits still apply.
- Cold verification takes time proportional to the scanned ledger.
  The non-event reducer state, individual values and page still occupy
  memory. PostgreSQL can sort or materialize rows and expand inline JSONB.
  A continued inline write or restoration still builds the duplicate
  array in PostgreSQL. Budget memory, temporary space and lock time there.
- Initial conversion, incidents, full-evidence operations and ordinary
  execution with more than 4,096 projected events may still load complete
  histories. Keep using bounded generations. Use `segments` and `events`
  for chains beyond the 4,096-generation `trace` limit.
- Follow the [032 prerequisites](terminal-history-0.32.0.md#upgrade-and-rollback)
  and retain database guards, scoped roles and cursor keys. There is no
  new migration. Drain and replace readers and writers together. A return
  to 0.32 restores the old aggregate read limit on existing large histories.

## Reproduction

Run in disposable PostgreSQL and JetStream fixtures. The large test
samples Go heap growth every 5 ms relative to a post-GC baseline. It
can miss peaks and excludes PostgreSQL and the filesystem cache.
The seed is synthetic. See the [evidence record](../backlog.md) for
test counts, negative controls and the separate sustained mixed run.

```sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 TESSORA_CHAIN_SCALE=1 sh tests/integration.sh -race -timeout 20m -v -run '^Test(Wide|Stream|Live|Dense|Chain|DataflowMigration|Barrier|Segment)'
TESSORA_LIVE_LARGE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 6m -v -run '^Test(LiveLargeCancel|Wide.*)$'
TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$'
```
