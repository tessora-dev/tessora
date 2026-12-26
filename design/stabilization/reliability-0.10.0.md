# 0.10.0 workflow reliability and bounded execution

This is an additive wf/v1 backend extension. The [0.9.0 rules for joins,
aliases and pinned releases](orchestration-0.9.0.md) still apply. Publish
the child workflows first and use the digests returned for the same tenant
and namespace. These fragments use placeholders for those digests.

## Run a map in windows

```yaml
- id: collect
  kind: map
  uses: "release:<child-digest>"
  deadline: P7D
  bind: {items: $input.items, limit: 128, window: 8}
  edges: {ok: done}
- id: done
  kind: end
  outcome: COMPLETED
  bind: {list: $nodes.collect.output.results}
  edges: {}
```

The compiler takes both optional integer settings from the graph. They
are included in its digest and removed from the inputs delivered to the
child. The limit is 1–256. The window is 1–16 and cannot exceed the limit.
Omit both for the previous 16-item single batch. The lab aliases retain
their old limit. The root still has a 64 KiB extended input cap. Admission
charges the full declared fan-out, nested invocations and loop counts
against eight levels, 512 descendants and 8,192 visits. Windowing bounds
direct children per batch, not the total number of nested runs created
within one transaction.

All input items must pass the child start contract before the first batch.
An empty array returns an empty result. Each checkpoint commits the
parent visit cursor, child ordinals, initial state, history and outgoing
work together. A failed transaction leaves the previous cursor. The
scheduler opens a new batch only after the previous one succeeds. It
locks that batch at intermediate checkpoints and verifies the complete
sequence at the final barrier. Completion order does not change output
order. A single SQL timer covers every batch. Expiry with unstarted
items opens MAP_DEADLINE if the current batch has settled successfully.
A failed or timed-out child stops progression. Cancellation recursively
closes live descendants. No deadline is extended by a process restart.

## Register a compensating workflow

```yaml
- id: prepare
  kind: call
  uses: "release:<forward-digest>"
  deadline: 1h
  bind: {input: $input, compensate: "release:<cleanup-digest>"}
  edges: {ok: next}
```

Only sequential calls in a root workflow can register compensation. The
forward and cleanup workflows must be distinct. Both releases and their
dependencies are checked on publication and start. A cleanup visit counts
against the parent's visit budget. The child's normal workflow restrictions
also apply to cleanup. For example, an approval that starts outside work
is unavailable in a child. A completed forward call registers only when
the parent accepts its result. Design the cleanup input to accept that
result object. The parent case and revision rules still apply.

Explicit failure, rejection, cancellation, TASK_FAILED or a confirmed
child rejection can enter COMPENSATING. Each registered call gets one
cleanup operation in reverse registration order. The run lock serializes
selection. A queued timer and its synthetic visit identify the operation.
The original call duration bounds that cleanup from queue time. A child
can use normal pure-task leases. The scheduler never repeats a failed
cleanup workflow. Inspect COMPENSATION_REGISTERED, COMPENSATION_QUEUED,
COMPENSATION_STARTED and COMPENSATION_COMPLETED in history. After the
stack empties, COMPENSATION_FINISHED records the original outcome.
An incident stays an incident even after cleanup.

A workflow summary is not an external receipt. UNKNOWN_OUTCOME, ambiguous
child incidents and lease exhaustion do not initiate automatic cleanup.
A failed or expired handler stops the chain for investigation. If the
initial child reader is unavailable, the initiating transaction fails.
Keep the pinned reader installed. The scheduler can defer later map
windows and queued cleanup for a compatible reader. No operator
override, automatic retry of a failed subtree or payment reversal is
provided. The application effect ledger and its reconciliation rules
remain authoritative for external writes.

## Scheduling and deployment

The server and control scheduler call Store.Drain with a per-queue limit
of 32. The API accepts 1–64. It tries one aged unmatched signal, then
alternates timer and expired-lease work until the budget runs out or each
queue has no further eligible work. Each item commits separately under
the reader and recovery fences. A failed timer remains eligible next poll.
Its ID is skipped for the rest of the current sweep and the error is
returned alongside counts of successful work. The skip list provides no
fairness guarantee if an entire budget is consumed by failing rows.
Store.Tick and Store.Expire remain single-item entry points.

Use schema through 014. Deploy readers and schedulers before publishing
graphs using these settings. Clients must handle COMPENSATING as
nonterminal. Keep compatible readers until these runs and their pending
compensations drain. Rolling back to an older reader mid-run can leave
work waiting. No data rewrite or new public route is required.

## Reproduce

Use the ephemeral PostgreSQL 16, local JetStream and object fixture
described in [the integration script](../../tests/integration.sh).

```sh
go test -race -count=1 ./internal/compiler -run 'TestRecoveryBudget'
sh tests/integration.sh -timeout 5m -v -run 'TestReliability|TestOrchestration'
sh tests/load.sh smoke
```

To repeat the contention, process-loss and batch checks against a
single isolated service instance, run

```sh
sh tests/integration.sh -timeout 5m -v -count=3 -run '^TestReliability(Scale|CancelCrash|Replay|NestedDrain|WindowLocks|PoisonTimer) only run inside the parent tests. A fresh process
rebuilds eligible outbox entries using runtime credentials. The long
wait uses an injected clock. The replay test exits the consumer after
SQL commit and before DoubleAck, shortens the test consumer AckWait to
one second, checks the delivery sequence, then replays while a human
decision and signal are blocked on the run. The scale test exercises
the SQL scheduler with immediate children. T35 separately measures
single-task dispatch through the broker. Neither workload estimates
production capacity. See [the evidence record](../backlog.md) for the
tested commit and exclusions.
```

The restart helpers only run inside the parent tests. A fresh process
rebuilds eligible outbox entries using runtime credentials. The long
wait uses an injected clock. The replay test exits the consumer after
SQL commit and before DoubleAck, shortens the test consumer AckWait to
one second, checks the delivery sequence, then replays while a human
decision and signal are blocked on the run. The scale test exercises
the SQL scheduler with immediate children. T35 separately measures
single-task dispatch through the broker. Neither workload estimates
production capacity. See [the evidence record](../backlog.md) for the
tested commit and exclusions.
