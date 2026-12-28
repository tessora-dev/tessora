# Subworkflow checkpoints and continuation 0.27.0

## ADR-017 · Continue at a settled child barrier

The [typed composition profile](composition-0.26.0.md) now supports
same-release continuation of a root at a solitary call or Map wait.
This extends [workflow continuity](continuity-0.23.0.md). It keeps the
current worker protocol, recovery API and migrations through 028.

The unit of progress is one complete batch. For example, the
[batch workflow](../../examples/ordered-batch.yaml) has a window of two.
Suppose positions 1 and 0 finish in that order. A checkpoint can carry
positions 0 and 1 to a new run. Its next scheduler tick launches positions
2 and 3. The original deadline still applies. After the last batch a
successor can finish the aggregation without launching any more children.
An empty Map completes immediately.

Existing child IDs, attempts, generations and receipts stay with their
original parent segment. A live lease continues there until it settles
or the normal deadline or cancellation path fences it. A failed item must
be handled on the current segment using the [restart rules](recovery-0.11.0.md).
An unknown result cannot become a successful checkpoint. The same applies
to a barrier awaiting an operator restart. No successful ordinal is sent
to a worker again because of a cut.

## Operating the engine

1. Upgrade all schedulers and writers together. Enable
   `TESSORA_WORKFLOW_RECOVERY=1` with the existing OIDC and operator
   configuration. Leave `TESSORA_CONTINUE_AFTER` unset for manual cuts.
   Values 4–4096 request automatic cuts once the segment has at least
   that many history events and reaches an eligible barrier.
2. For a manual cut, request `{"action":"status"}` on
   `POST /v1/namespaces/{namespace}/registry/runs/{id}/recovery`.
   Use the current root run, an authenticated workflow operator distinct
   from the initiator, and a fresh Idempotency-Key for each intent.
3. Send the [recovery command](../../contracts/workflow-recovery.schema.json)
   below with the returned pendingVisit, current revision and your ticket.
   A manual cut is possible only before the scheduler advances the batch.
   On revision conflict read status again. If the response was lost,
   repeat the identical request with its original key.
4. Follow `next` from the old run and `previous` from the successor. Send
   later commands, including cancellation, to the active run with its
   current revision. A continued segment is terminal. Its successor
   may already be further along by the time the response arrives.

```json
{
  "action": "continue",
  "target": "<pendingVisit>",
  "revision": 3,
  "reason": "history_limit",
  "reference": "OPS-27"
}
```

## Failure and recovery

One PostgreSQL transaction holds the parent lock, checks the visit,
child results and outstanding work, writes the close and start records,
and transfers the child timer. Manual command receipts commit with the
transition. The new snapshot carries the frozen visit input, absolute
cursor, ordered successful results, execution identity, control state and
visit budgets. The digest of the successor segment, including its barrier,
is stored in the predecessor's `SEGMENT_CLOSED` event. The successor's
`SEGMENT_STARTED` links back to the closed snapshot. Its `WAIT_OPENED`
records the number of carried positions. The engine verifies these links,
the inherited input and the deadline before consuming a carried prefix.

A crash before commit leaves the old barrier intact. After commit the
successor's timer is eligible without waiting for its deadline because
there are no live children yet. The next tick consumes the prefix before
another cut is possible. Rebuild and redelivery preserve the original
dispatch identities. An inconsistent checkpoint stops progress with
`MISSING_EVIDENCE`. A partial Map whose deadline has arrived cannot start
another window. The 64 KiB aggregate limit applies across segments.

This is an opt-in root operation. Open fork branches, child runs, trigger
roots, external writes, human approvals and cross-release changes are
outside this transfer path. At most 64 manual continuations are allowed
per chain. An automatic threshold is checked only at safe boundaries.
History can exceed it. Keep the predecessor snapshots, history and
pinned readers available. Drain all such chains before downgrade.

## Reproduction

Run with local Docker and nats-server. The fixture uses disposable services.

```sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -count=1 -timeout 4m -v -run '^TestBarrier'
```

The [tests](../../internal/transport/barrier_test.go) stop a scheduler
subprocess before PostgreSQL COMMIT and a separate consumer after storing
a result but before acknowledging JetStream. They also exercise concurrent
requests, competing ticks, cancellation, expiration, tampered evidence,
open forks and a single child restart between two cuts.
