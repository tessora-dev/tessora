# Workflow execution and terminal history 0.32.0

## ADR-022 · Keep the event ledger authoritative after closure

A long workflow can pause thousands of times between two tasks. Rebuilding
every pause event to apply one result made the closing transaction the
most expensive write in that workflow. This change extends the
[active history format](live-history-0.31.0.md). The [recovery
contract](../../contracts/workflow-recovery.schema.json), worker protocol
and Domain Pack interface are unchanged.

### Execution

The store locks the run, then checks the tail in a fresh statement so
a waiter sees the events committed by the previous lock holder. For
eligible live roots it selects the fields needed from prior task
successes, wait openings and missing-reader notices in sequence order.
The partial index excludes routine pause and resume events. The store
numbers new events from the committed count, extends the prefix proof
and commits the resulting image, ledger delta and command receipt together.
The proof uses PostgreSQL's representation of numeric zero.

This path covers ordinary task results, cancellation, signals, timers,
lease expiration and human decisions. Over 4,096 projected events, a
carried barrier or a transition requiring full evidence can still require
loading the complete ledger. An actual automatic generation cut verifies
all events after checking eligibility. Initial conversion from an inline
image still compares the full array. Visits, tasks, outputs and other
reducer data retain their own size limits.

### Terminal references

A chain-indexed root with a live prefix, or an eligible inline root
appending after at least 256 events, can finish as `COMPLETED`,
`CANCELLED` or `REJECTED` with `Events: null` and a `Closed` reference.
The reference identifies tenant, namespace, chain root, run, generation,
end sequence and rolling proof. All events remain in `wf.history`.
The closing transaction fixes the end sequence before inserting its
suffix. A trigger serializes inserts against the run and rejects later
sequences. The primary key protects occupied positions. Once committed,
the terminal image is frozen. The existing history invalidation triggers
also prevent edits that would invalidate this image.

Service and child runs retain their existing formats. Incidents and
manual failure closure keep the full evidence needed for signed review.
The reference grants no new permission to read a run.

### Reading while writers advance

Use the last processed events cursor with a limit of 1–256. For a verified
cursor on the latest live generation, the page describes the committed
range at the first view. The store checks the view again before returning.
If the same active prefix grew during the read, the response still uses
the first view's revision, status and continuation flag. An empty page or
`more=false` can therefore be followed by more events. Poll with the
returned cursor. Process each sequence once.

A generation change, layout change or a different prefix can still require
revalidation or HTTP 409. On `REVISION_CONFLICT`, retry with backoff from
the last accepted cursor. On `MISSING_EVIDENCE`, stop and investigate the
stored ledger and image. Do not clear the reference to force progress.

For a standalone closed root, a cold events request streams ordered rows
and verifies the full proof before returning the page. The initial scan
takes time proportional to history. Subsequent verified pages read a
range. Cold active reads, legacy cursor conversions and full-frame paths
such as chain tracing and multi-generation recovery still have the 64 MiB
frame limit. Schedule generation cuts before that limit.

## Upgrade and rollback

1. Complete the [031 upgrade](live-history-0.31.0.md#upgrade-and-rollback).
   Finish handoffs, drain all readers, writers and maintainers, and back
   up the entire cell with its cursor keys. Keep 030 and 031 guards enabled.
2. Apply [032](../../migrations/032_closed.sql) once as the migration
   owner with rights on both tables and permission to create functions
   in `wf`. Reserve a maintenance window for index creation and table
   locks. Existing volumes require explicit migration. Fresh Compose
   installations apply 032 before isolation and login binding.
3. Check the index, both triggers, scoped binding and recovery before
   reopening traffic. Existing inline images need no bulk rewrite.
4. Do not mix binary versions. Older readers cannot interpret `Closed`.
   For rollback, quiesce all scopes and check `wf.runs` for
   `snapshot ? 'Closed'` under each authorized identity. If any exist,
   retain a compatible reader and roll forward. Preserve all ledger rows
   and proofs, including those covered by handoff seals.

## Reproduction

Use disposable local PostgreSQL with the integration dependencies cached.

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^Test(Stream|Live)'
TESSORA_LIVE_LARGE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 6m -v -run '^TestLiveLargeCancel$'
TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$'
TESSORA_LOAD=segments TESSORA_STREAM_SCALE=1 sh tests/integration.sh -race -timeout 6m -v -run '^TestStreamClose$'
```

The two scale tests seed synthetic histories and exercise real store
operations. Closing allocation is the change in Go process TotalAlloc
during one successful Apply. It excludes setup and measures neither peak
RSS nor database memory. Snapshot sizes use PostgreSQL JSON text and
exclude history, indexes, receipts and WAL. See the [evidence
record](../backlog.md) for timing and test boundaries.
