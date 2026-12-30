# Persistence, recovery and effect adapters

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Installation contract

Use 001 then 002 then 003 then 004 then 005 then 006 then 007 under the same migration owner with the four group roles in 001 plus tessora_controller and tessora_directory in 002. Add tessora_retention in 006. Wrap all seven scripts in one transaction for a greenfield installation. 002 acquires an exclusive run lock and temporarily removes forced owner filtering inside that transaction to reject a populated run store. The owner must be the table owner. Roll back on any failure. Test owner filtering after commit. No service may use that migration role. A live 0.1 migration is deliberately outside this edition.

The database enforces scope, foreign keys, uniqueness and selected checks. The application must additionally validate every JSON document, transition, receipt and grant. The kernel owns runtime projections and live scheduling counters. The controller provisions policy and capacity. The directory service writes scan evidence. Deployment, scheduling policy, adapter and capacity rows are pre-provisioned by the trusted controller under a dedicated administrative transaction. It may never change rows during uncoordinated admission. No worker has a SQL role.

| Mutation | Tables in the same transaction | Durable evidence |
|---|---|---|
| Start | cases, case_events, runs, run_values, tasks, tokens, receipts | RunStarted and initial edge events |
| Dispatch | scheduling, capacity, holds, dispatches, tasks, outbox | TaskQueued with seq linked to outbox |
| Register, advertise, drain | worker_sessions, receipts | Scoped operation receipt with original session response |
| Claim or renew | attempts, tasks, worker_sessions lock, dispatches, holds, capacity, receipts | AttemptClaimed on claim only. Renewal uses pulses without a graph event |
| Stage and access | artifacts or read_tickets, receipts | Authenticated descriptor and disposition |
| Result | inbox, attempts, dispatches, tasks, holds, capacity | ResultAccepted or quarantine evidence |
| Promotion | outputs, artifacts, inbox, joins, tokens, tasks | TaskSucceeded and downstream events |
| Retry and wake | timers, tasks and closed attempt | AttemptLost or RetryScheduled, TimerArmed, TimerFired and RetryDue |
| Map | map_items, map_pages, runs, outbox when needed | MapFrozen through MapCompleted |
| Effect | Existing effect tables, effect_history and confirmations | Kernel imports once via effect_imports |
| Failure | quarantine or incidents, receipts when applicable | Preserved evidence and incident history |

Retain immutable dispatch, attempt, policy, authority and effect rows for the entire run recovery and audit horizon. Use partition archival only after validating scoped foreign keys and recovery from an archive. An inbox duplicate compares the canonical signed envelope digest. A dispatch uses its reserved slot cost as charge. A successful admission records cluster round, increasing order within round and remaining tenant deficit. Persist namespace deficit and round in scheduling. Recover the latest tenant decision across opaque scoped projections ordered by (admitted_round, round_order). No charge occurs until commit. Restart a partially visited round from the last committed position. Empty rounds with no commits can be recomputed. Capture first_ready for overall timeout and age. A capacity slice change requires a new scheduling epoch after a complete drain and an audited reset of deficits.

Inside 002, attempts is historical ownership evidence, while tasks is the current fencing projection. The applier closes an attempt by setting closed_at if still open and never sets it back to null. The signed grant hash is the canonical wrapper digest. Retain the signed bytes through the protected claim receipt. Preserve the original authority context for recovery. Record page descriptor objects in map_pages.manifest. Administrative configuration snapshots and repair cursors are never trusted to reconstruct missing approvals.

Before opening admission after a restore, isolate all old workers and credentials, compare checkpoint positions with the object store and JetStream, fence old sessions and reconcile every nonterminal effect. Validate referenced bytes, attempt state, counters against unreleased holds and each scoped history sequence. Quarantine any mismatch. Reapply committed inbox proposals before reclaiming lost executions. Rebuild only still-eligible outbox messages with original IDs. Resume the importer from missing SQL receipts. Do not infer external absence from a database rollback.

The corrected 007 contains guard_lookup_slot. Apply the complete file exactly once on an empty store. The caller omits reserved_at and consumes the value generated after lock acquisition. See contract-integrity.md for SQLSTATE precedence and rollback probes.
