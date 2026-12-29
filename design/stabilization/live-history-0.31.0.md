# Active workflow history 0.31.0

## ADR-021 · Store an active prefix with the restart state

The [event recovery API](dense-history-0.30.0.md) and
[wire contract](../../contracts/workflow-recovery.schema.json) keep the
same request and response fields. The change is internal to PostgreSQL
and the Go store. No worker or Domain Pack needs database access.

On an append, a chain-indexed root with at least 256 previous events can
switch to a compact restart image while running, waiting, pausing or
paused. Service runs and children stay inline. Conversion first compares
the inline event array with ordered history. The new image stores
`Events: null` and `Live` with a count and a rolling digest of the typed
events. All other reducer state remains in the image. There is no delta
queue to merge. History remains append-only, including the original rows.

Under the run lock the store checks the last committed sequence and proof.
It advances the restart state and revision, records new events and their
prefixes, and commits the command receipt in the same transaction.
Claim, pause and resume with no pending wait can append a single event
using only the current state and tail. Other transitions reconstruct the
typed events and verify the entire prefix before running the reducer.
A closed generation, incident or compensation transition stores the
full array again. Existing retention rules still govern closed generations.

## Catch up from a cursor

Keep the last successfully processed cursor and use a limit of 1–256.
A caught-up page can return a cursor with no events. Reuse that cursor
when more work arrives. A cold read verifies the frame and its neighbors.
An authenticated cursor in the same active generation can follow ordinary
appends using the indexed sequence range and the stored proof at the
cursor position. A restored copy can share both cursor keys and the
original epoch. Checking the position proof distinguishes two copies
that appended different events at identical sequence numbers.

The store compares views before and after each range read. A concurrent
change can return HTTP 409 with `REVISION_CONFLICT`. Retry with backoff
from the same cursor. Investigate persistent conflicts before proceeding.
A layout change or generation cut requires full verification again.
An old cursor can resume if its prefix still agrees. Missing or inconsistent
evidence stops progress. Preserve the ledger and investigate
`MISSING_EVIDENCE` before attempting recovery.

## Upgrade and rollback

1. Complete the [030 prerequisites](dense-history-0.30.0.md#upgrade).
   Finish handoffs, stop maintainers and drain old readers and writers
   in every scope. Back up the complete cell including cursor keys.
2. Apply [031](../../migrations/031_live.sql) once after 030 with a
   migration role that owns both tables and can create functions in
   `wf`. Schedule exclusive table access and time for the history
   constraint scan. Existing volumes require explicit migration.
   Fresh Compose installations run 031 before isolation and binding.
3. Keep the 030 triggers, row policies and the new `guard_live` trigger
   enabled. Check scoped login binding and recovery before opening traffic.
   No bulk conversion is required. The handoff seal excludes the derived
   live epoch and includes every non-null event prefix.
4. Avoid mixed versions. Older binaries cannot interpret an active
   reference. Before considering a binary rollback, quiesce the cell,
   check each authorized scope for `snapshot ? 'Live'` on `wf.runs`
   and reconcile outstanding handoffs and cursors. If references exist,
   retain the new reader and roll forward. Dropping the new columns or
   clearing the marker would discard required evidence.

## Reproduction

Use disposable local PostgreSQL, Go and nats-server with cached dependencies.

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLive'
TESSORA_LIVE_LARGE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 6m -v -run '^TestLiveLargeCancel$'
TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$'
```

The scale fixture seeds a synthetic 100,000-event prefix and performs
one conversion and 6,000 store operations with a 10 ms pacing delay.
A concurrent reader resets its connection pool after the first page,
checks every event in order and counts full frame reads. Snapshot bytes
measure PostgreSQL JSON text. They exclude indexes, WAL, the ledger,
command receipts and the dispatch outbox. The results do not establish
peak throughput or a latency guarantee.

Cold frame reads still have the 64 MiB recovery limit. Execution can
read past that limit by collecting ordered rows, with memory proportional
to history. Terminal writes still need a full PostgreSQL JSONB value.
Plan generation cuts before reaching those limits. The optimization
removes repeated event-array writes on eligible active runs. It does
not bound other reducer state, complex transitions or terminal storage.
