# Workflow chain inspection and checkpoint retention 0.28.0

## ADR-018 · Compact duplicate history only

A [continued workflow](continuity-0.23.0.md) can span several releases and
[many child batches](barriers-0.27.0.md). Operators need to follow it from a
run ID without exposing worker inputs or editing the workflow ledger.

Keep every checkpoint, visit, result, child generation, release, object pin
and authoritative history row. A completed chain can replace the duplicate
`Events` array in older predecessor snapshots with `HistoryRef`, the
canonical SHA-256 digest of the complete kernel state. Reconstruct the
array from the scoped history in sequence order. Check the digest against
both the marker and the successor seal during chain inspection. Restoring
the full array preserves JSONB equality. Storage changes leave workflow
revisions and event sequences intact.

This is a manual storage policy. There is no timed deletion job. Keeping
only a recent window of **full copies** has no effect on event availability.
PostgreSQL may still need vacuum and normal maintenance to reuse space.
The size of the JSON representation does not predict disk savings.

## Operator procedure

Upgrade the readers and writers together. No migration beyond 028 is
required. Use the existing [recovery configuration](recovery-0.11.0.md)
with OIDC and `TESSORA_WORKFLOW_RECOVERY=1`. Only a workflow operator
other than the original initiator may use these actions. The namespace
is bound by the authenticated session. Child and service runs are excluded.

Send both [commands](../../contracts/workflow-recovery.schema.json) to
`POST /v1/namespaces/{namespace}/registry/runs/{id}/recovery`.
Include an Idempotency-Key. Use a fresh key per intent and reuse the
identical command and key after a lost response.

1. Send `{"action":"trace"}` to any generation of the root. Read
   `root`, `latest`, `status`, `revision`, `retentionRevision`,
   `fingerprint` and the ordered `segments`. Each entry gives its ID,
   generation, release ID, status, revision, event count, snapshot digest,
   storage form and direct child counts. Counts include only the newest
   generation per visit and ordinal. The optional action describes entry
   into the segment. For a transferred child barrier, `carried` counts
   inherited successes and `dueMicros` gives the original Unix deadline.
   Counts describe each segment separately. Adding carried values across
   generations would count the same items more than once.
2. To retain full copies of the two newest predecessors, send the following
   body to **latest**, replacing the illustrative target and revision with
   the exact fingerprint and revision from step 1. Supply your own ticket.

```json
{
  "action": "compact",
  "target": "0000000000000000000000000000000000000000000000000000000000000000",
  "revision": 3,
  "keep": 2,
  "reason": "history_limit",
  "reference": "OPS-28"
}
```

3. Check the receipt for `compacted`, `restored` and the new
   `retentionRevision`. Trace again before changing the policy. The latest
   snapshot always remains full. A keep value of 0 compacts all predecessors.
   A value of 4096 restores all copies on a supported chain. Restore full
   copies and verify every segment before downgrading any reader.
4. If the command returns 409, refresh the trace and check the eligibility
   rules below. Investigate MISSING_EVIDENCE before further changes. A
   mismatched command under an existing key is rejected. An identical
   retry returns the original receipt after authorization.

## Integrity and limits

Trace reads committed state without locking the active workflow row. It
checks the tail revision and the retention revision again before returning.
It walks at most 4096 segments and admits at most 64 MiB per reconstructed
snapshot. A limit violation returns a conflict. Use single-run status and
history for larger chains. Traversal reads each segment and checks reverse
edges in the scoped history. It is intended for on-demand inspection.

The engine checks root ownership, release digests, event continuity,
matching business keys and inputs, checkpoint and budget seals, generation
order, final output and both edge directions. Extra links are rejected.
The database and its append-only history and audit privileges are trusted.
This check does not attest the authenticity of an administrator's backup.

Compaction requires PostgreSQL READ COMMITTED so each decision sees the
previous lock holder's audit entry. It locks the completed tail and validates and locks the entire
root chain in the same transaction. A chain must have at least one
predecessor. All child generations must have completed. A superseded child
incident still prevents compaction. The engine also excludes live timers,
open or unknown attempts, outstanding work, human tasks, external effects,
approvals, reconciliation records and compensation state. Restore uses the
same eligibility rules. A storage change never replays a worker request.

The engine rereads each changed snapshot and checks its logical digest
before committing. The receipt and a separate append-only audit record
bind the decision to the operator and command digest. Each accepted
decision advances a root-specific retention revision derived from those
audit rows. Preserve them across backups and restores. A previous trace
cannot authorize another change after a compact/restore round trip.

## Reproduction

Run from the checkout with local Docker and nats-server.

```sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -count=1 -timeout 5m -v -run '^Test(Chain|DataflowMigration|Barrier|Segment)'
```

[Chain tests](../../internal/transport/chain_test.go) cover automatic and
manual continuation, a held active row, a failed audit write, concurrent
receipt replay, authorization, stale fingerprints and inconsistent evidence.
[Dataflow migration](../../internal/transport/dataflow_test.go) verifies that
all three object pins still refer to the original bytes after compaction.
