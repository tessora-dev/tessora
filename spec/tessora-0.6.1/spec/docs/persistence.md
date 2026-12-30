# Storage, transactions and operations

For 0.6.0 apply engineering/docs/execution.md and edition.json first. The five-file installation, scoped delegation tree and preparation rules override earlier deployment assumptions.

## Installation

Install storage/050-profile.sql once in a separate empty database as the migration owner. For 050 alone precreate eight distinct NOLOGIN, NOBYPASSRLS groups. Use a single transaction and roll back on any error. Never grant a service migration ownership or kernel database credentials. The frozen store can be absent during isolated M2 contract tests. No migration from previous installations is implied.

| Group | Owns | Must be denied |
|---|---|---|
| m2_directory | Scope routing metadata only | Business data and all writes |
| m2_registry | Signed release rows, immutable deployment and policy generations | Vote, tool and budget mutation |
| m2_case | Case state, tasks, votes, timers, waits, evaluations, bridge linkage | Raising caps, settling turns, changing registry metadata |
| m2_head | Trigger-only journal head maintenance | Login, membership by a service, unrelated writes |
| m2_funding | Scoped instance creation and authorized allocations | Posting spend or releasing reservations |
| m2_metering | Validated immutable postings and trigger-derived counters | Minting funds or direct counter edits |
| m2_agent | Sessions, turns, checkpoints and scoped agent journal inserts | Vote insertion, budget cap edit, arbitrary case state changes |
| m2_audit | Scoped journal and audit reads | All writes and bulk document access |

Authenticate service logins separately. The trusted server sets transaction-local m2.tenant and m2.ns after online membership resolution. Never expose an SQL connection to a user, model or workflow. Session settings are scope filters, not credentials. A compromised service able to choose settings is outside the isolation guarantee of row filters. Use independently restricted pools or per-tenant databases where that trust assumption is unacceptable. Reset all session state between leases. Except for directory routing metadata, require a denied read with no scope and a forbidden write under a foreign scope.

## Atomicity and ordering

Use READ COMMITTED, explicit locks and uniqueness. Acquire the ordered subset below with stable bytewise sorting inside each class. Use transaction-scoped advisory locks for nonexistent keys with the first two signed big-endian int32 words of H([domain,tenant,namespace,...parts]). Coalesce collisions. Re-evaluate guards after waiting. Retry serialization failures or deadlocks under the same durable key and bounded jitter. Never perform network I/O under these locks.

1. Caller command identity, then business-key or generation allocation. Use a separate domain prefix for each.
2. Scope policy and deployment barrier. Shared for admission and exclusive for revocation. Validate current directory authority via a short-lived verified snapshot and revision fence. Abort on any revision change or outage.
3. Case row, then task or wait, then seat, timer or delivery in deterministic order.
4. All budget ancestors root first, then session, turn and receipt evidence. A normal turn involves one path. For multiple paths sort by depth then ID.
5. Append journal, audit, bridge and outbox records and persist the command response. Observe one UTC value after locking. Commit the writer-owned projection with each event. The case reducer may lag the session journal under the explicit watermark contract in operations.md.

There is one aggregate journal per case. Lock the case head, allocate consecutive seq, compare previous to last_hash, append the canonical review event and update last_seq and last_hash atomically. Genesis uses null. Journal sequence changes need not increment the business object version. A rejection produces a restricted audit record and no business transition. Explicit PolicyDenied and SessionBlocked are durable policy outcomes. Persist failure audits in a separate authorized transaction after rolling back rejected mutations.

The application service enforces the transition relation, digest bindings, original actor versus delegate independence, no overlapping assignments, policy freshness, grant cardinality, vote evidence and contiguous checkpoints. Foreign keys and checks do not prove these facts. Store internal claim and veto data in seats, immutable activation and pending policy metadata in cases.body, typed request references and quote evidence in turns.reservation. Record session pause and cancellation markers as durable journal facts and derive them under the case lock before resuming. Use the append-only audit stream for decision provenance. SQL JSONB columns must be validated against the applicable contract at ingress. Do not compute H from a database's textual JSON serialization.

Outbox identity is H([tenant,namespace,caseId,seq,topic]). Publish only committed rows, retry until durable acknowledgement, and mark sent_at after acknowledgement. Duplicate delivery is normal. Store the command receipt before ACK. Use the existing trusted bridge for core messages. Every consumer compares original digest on replay. An unavailable broker delays delivery without changing the decision. A background sweeper repairs unpublished rows and overdue waits. Two leaders may scan the same candidate. Only a winner under current version and generation may mutate it.

## Recovery and evidence

Store immutable payload bytes outside the relational store with scoped encrypted access. Verify digest and retention before every restoration. A missing document blocks replay of any decision requiring it. Hold case and session evidence through open obligations, disputes and applicable retention. Use the same hold-versus-deletion serialization rule as the frozen core via the owning storage service. This profile grants no service role DELETE. Automated purge is outside the pilot.

Restore an isolated snapshot with external egress disabled. Verify release trust, journal chains, consumed nonce uniqueness, seat and vote projections, budget balances, active holds, all provider receipts and unresolved bridges. Reconstruct pending work before reopening dispatch. Require explicit operator authorization if post-snapshot effects might exist. Never use a restore to reset spending or regenerate business keys. Reconcile to external ledgers before advancing.

Pilot monitoring targets are design gates. Alert on timers over 60 seconds late, an outbox age over 120 seconds, a policy revocation barrier over 5 seconds, or an unresolved usage item older than 15 minutes. Treat stale policy as unavailable immediately regardless of alert delay. Sample at one-minute intervals. Use outcome, component and deployment class as bounded dimensions. Report throughput and tail latency for 100, 1000 and 10000 simultaneous cases with two independent service replicas, a hot parent budget and a directory outage. Release requires a report of observed values and all fault outcomes. No performance result is asserted here.

The seven foundation client groups are mutually exclusive. The remaining group owns only the head function. Use a privileged isolated migration owner for setup. The journal trigger advances the matching case head for an accepted insert. Service code verifies canonical hashes and permissions before insertion. Never grant service membership in the function owner. A non-superuser installer temporarily needs SET on m2_head as specified in integrity/docs/operations.md. See accounting.md for commit order and architecture.md for case_links. Loss of either acknowledgement requires receipt recovery before advancing.

The step 2 barrier and case serialization rules in operations.md are mandatory for all services. storage/column-authority.json records effective column grants. The scope directory has its own read policy. All business tables remain scoped. Installation requires PostgreSQL 16 or newer for this profile.
