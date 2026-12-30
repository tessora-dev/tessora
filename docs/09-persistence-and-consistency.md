# Persistence and consistency

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [persistence](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/persistence.md), [storage](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/storage.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

PostgreSQL owns committed work. The first implementation serializes a single execution while allowing independent executions to advance concurrently. The schema in design/kernel.sql defines the minimum M1 constraints. Use composite tenant keys in every join.

## Transaction recipe
1. Validate envelope and caller. Insert inbox identity and body digest. A matching duplicate returns the prior disposition. A conflicting digest is quarantined.
2. Acquire locks in tenant, budget root, case, execution, task order. Sort equal-level IDs. Verify state, epoch, input revision and authorization. Retry a serialization failure using the same command ID.
3. Commit accepted outputs, ledger adjustments, transitions, event sequence and outbox together. ACK an inbound fact only after commit. Reject stale results durably.
4. Publishers claim short batches with SKIP LOCKED and expiring ownership, commit, publish, await broker confirmation and mark delivered by owner. After an uncertain confirmation, resend the same message ID.

## Event and wait correlation
Queue external facts even if the wait does not exist. Store source, event ID, case, correlation type, business reference and revision. Creating a wait and inserting a fact both lock the same correlation key and scan for a match. Consume exactly one fact per single-use wait. Wrong tenant, unmatched revision and expired facts cannot advance work. Alert on aged unmatched facts.

## Recovery boundaries
Use unique operation IDs and check resource versions even after inbox compaction. Keep inbox entries for at least the longest broker retry and replay window. Permanent effect receipts outlive retries. Rebuild dispatch from committed pending tasks, never by blindly replaying all commands. Outbox publication order is not proof of causal order. Buffer future sequence numbers, fetch missing facts from history and raise an incident if the gap persists.
