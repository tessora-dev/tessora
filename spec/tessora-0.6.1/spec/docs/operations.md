# M2 operational architecture and recovery

**Decision 052-01.** M2 owns discovery. No kernel scope index, Bridge credential or broker subscription grants M2 authority. A directory scan locates work. Only the scoped owner can process it. All references below use the M2 database.

```mermaid
flowchart TD
    D["Scope heads"] --> S["Fair scheduler"]
    S --> Q["Scoped queue hint"]
    Q --> C["Case service"]
    Q --> A["Agent controller"]
    C --> J["Journal and outbox"]
    A --> J
    J --> P["Case reducer"]
    A --> M["Metering"]
    M --> R["Liability review"]
```

## Discovery, generations and scope ownership · D52-01–04

The registry creates the initial ACTIVE generation 1 under the existing tenant administration trust root. Require independent infrastructure enrollment, authenticated tenant membership, a scoped operator with fresh MFA, a reason and an evidence digest. Never infer enrollment from a wakeup. For first creation only, expectedGeneration 0 and verified provisioning authority substitute for existing membership in an active namespace. Missing authority is a denial. Return receipt.resource = namespace and version = committed generation. Reject concurrent first claims after one wins.

Only m2_directory enumerates routing metadata across tenants. It may see historical routing rows and MUST use scope_heads for live scheduling. Clients never receive this pool. All eight roles are NOLOGIN groups, including this read-only directory and the trigger-only head owner. The seven direct service roles must have isolated credentials. A supervisor passes an untrusted sweep-ticket to a separately authorized consumer. Validate scope, current generation, shard, queue, limit and database time before and after any wait. Tickets expire within five seconds and contain no user data. The directory reader cannot impersonate that consumer.

| Prior | Next | Prerequisite |
|---|---|---|
| Absent | ACTIVE | Provisioned operator and generation 1 |
| ACTIVE | ACTIVE or DRAINING | Rebalance or stop new admission |
| DRAINING | DRAINING or ACTIVE | Rebalance or independently approved reopening |
| DRAINING | DISABLED | Drain proof under exclusive scope barrier |
| DISABLED | ACTIVE | Fresh authorization, reconstruction and incident review |

Each append increments generation exactly once. Reject a no-op unless it is a receipt replay. A generation change fences new execution under old hints, including moves between shards. Never re-key an existing provider operation. DRAINING allows reads, cancellation, terminal receipts, reservation disposition, audit, review and recovery of previously authorized work. No new starts, model calls or effect sends are allowed. A due timer may record a timeout but cannot open paid work. A blocked continuation must be cancelled or explicitly reopened.

Before disabling, require zero unresolved cases, unconsumed live waits, actionable timers, pending outbox records, incomplete journal reductions, outstanding effects, unsettled holds and open liabilities. Retain routing tombstones through restore and legal hold. DISABLED permits authorized evidence preservation, reconciliation, review and read-only recovery scans only. A late receipt creates an incident and keeps admission shut. A directory outage suspends new admission. Preserve durable inbox evidence for later processing and page the operator. On restart enumerate all heads, including disabled ones, and recheck after restoring snapshots before allowing external I/O.

## Scheduling · D52-17

Partition by the recorded shard. Workers claim disjoint shard assignments where possible. Overlap after failover is safe because acceptance uses scoped receipts. Cycle lexically over (tenant, namespace) with a rotating start after the last completed scope. Enumerate current heads first, then filter by shard. Never pick the latest record within a historical shard. Persist the last served tuple and round in the scheduler's durable coordination store per shard, with CAS on leader term and round. A lost cursor forces a complete first pass. Cursor ownership never grants execution authority. Refresh membership on each round, admitting new members by the next round. A retry or a busy scope cannot consume a second quantum before every eligible scope has an opportunity.

One quantum visits at most 100 candidates or starts work for 50 ms, whichever comes first. Rotate all nine queues in sweep-ticket order within a scope. Use short per-item transactions and bounded lock waits. Back off contested items with jitter, retaining the oldest due key for retry. Never hold database locks across broker I/O. Scan unpublished rows by case_id, seq, id, rotating past failed rows with a retry index in the scheduler store. Never skip an earlier prerequisite of the same aggregate. Scan unfired timers by due, case_id, node, generation, kind. Use database UTC, strict scope predicates and matching partial indexes. Scan expired inputs and unknown usage by owner, retaining nonce tombstones. Only m2_case processes case, wait and Bridge repairs. Only m2_agent processes session repairs. Metering reconciles money independently under settlement.md. Each outbox producer republishes its own topics and records sent_at only after broker acknowledgement. Duplicates after a crash are normal. A reconciliation scan must also detect a missing consumer receipt after successful publication.

Export oldest work age, eligible scopes skipped per round, queue lag, projection gap, revocation latency, stale-ticket count and open liability age. Use bounded labels for queue, result, region and shard. Keep tenant and case IDs in access-controlled traces. Alert after two skipped rounds or on the existing lateness limits. Broker failure must never erase work.

## Revocation and lock ordering · D52-08

At step 2 of persistence.md compute the first eight bytes of H(["m2.scope.barrier",tenant,namespace]) as two signed big-endian int32 values in order. Use pg_advisory_xact_lock_shared(k1,k2) for admission, sending intent, funding, reconciliation and state reduction. Use pg_advisory_xact_lock(k1,k2) for policy, deployment, release lifecycle, scope change, route quarantine or reopening. Acquire the strongest needed lock first. Never upgrade. One scope per transaction. Set lock timeout to two seconds, abort and retry at most three times with jitter under the original command identity. Return authority_unavailable when authority cannot be established. A hash collision may serialize scopes but may never merge data.

Acquire the lock in its own statement at READ COMMITTED. In subsequent statements re-read the current scope head, directory revision, policy version and deployment generation. Read append-only heads with ordinary SELECT. No row update privilege is required for this barrier. Use the same barrier for every writer, including administrative repair. Case and Agent writers additionally serialize on the same exclusive transaction advisory key H(["m2.case",tenant,namespace,caseId]) at step 3 before reading a predecessor or locking mutable rows. m2_agent uses plain SELECT on cases. Only m2_case takes case row locks. The head trigger verifies the predecessor. Services without budget UPDATE rights take an ordered advisory key per ancestor H(["m2.budget",tenant,namespace,budgetId]) at step 4 with all funding and metering writers following that same order. Only metering locks budget rows for posting.

Do not wait on network responses inside the barrier. Persist the authorized dispatch intent, its generation and receipt before sending. The gateway must revalidate authority at its final dispatch fence. Revocation before that fence denies the send. Revocation after it treats that operation as potentially in flight, even if the network reply has not arrived. Preserve the hold and reconcile without a blind retry. The barrier does not retract bytes already sent.

## Case and Agent protocol · D52-09–10

1. Under the case lock, m2_case writes WAITING, appends SessionRequested and enqueues topic agent with a protected session-handoff reference. The activation key is H([tenant,namespace,caseId,revision,node,generation]). Persist the assigned session ID once. An input change under the same activation is a conflict. Commit the request and its watermark together.
2. m2_agent authenticates the relay, resolves and verifies the original journal event and content, then checks live scope, activation, revision and policy. Bind a receipt to the operation, acting service, canonical resource and activation key. A retry returns its original session. Insert session, receipt and SessionOpened in one transaction. Acknowledge only after commit. A cancelled or obsolete request produces a terminal nonexecution receipt.
3. Finalize accounting first. Commit the session disposition, journal entry, immutable result reference and reconcile outbox message together. Use H([activation,session,epoch,terminalKind]) as the delivery identity. Duplicates with changed contents are incidents. SessionBlocked leaves the case blocked pending a new authorized disposition.
4. m2_case reads the journal sequentially from appliedSeq+1. Check the original activation, result schema, content digest, epoch and cancellation fence against authoritative evidence. Persist AgentResult and advance only once. Superseded results append ResultDiscarded with a reason and receipt. Never reopen a cancelled case. Keep money reconciliation independent of result admission. Publish no follow-up if the scope has stopped new work.
5. Each consumed journal position, including ignored facts and reducer-generated events, adds one consecutive watermarks row in the same transaction as its effect on the case. No self-generated event can recursively start a second reduction. Before a local synchronous command reduce earlier rows or reject stale state. A crash after commit reuses its receipt. A crash before commit replays from the last contiguous position.

Expose appliedSeq = coalesce(max(applied),0) and lastSeq = cases.last_seq from the same snapshot. Enforce 0 ≤ appliedSeq ≤ lastSeq. A gap is visible lag. Never infer approval from a leading head. Reading a case or its timeline cannot authorize execution. Commands always re-evaluate live state. DDL guards shape, writer and sequence. Service transactions enforce correlation, freshness, scope lifecycle and legal state transitions across aggregates.
