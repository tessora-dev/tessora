# Operational contracts and release gates

## Retention and replay

| Class | Authoritative state | End of retention |
|---|---|---|
| Business | Operation identities, consumed grants, signed evidence | Never recycle an operation key. Follow the approved evidence schedule and holds. |
| Execution | Pinned release, ordered history, accepted outputs, terminal cause | Archive only after replay and restore proof. Preserve references through recovery. |
| Command | Durable receipts for non-periodic mutations | Respect replay-matrix cutoffs and permanent redaction tombstones. |
| Heartbeat | Latest accepted head plus 24 hours of pulses | Delete expired detail even for an open stream. Preserve the current fence. |
| Telemetry | Redacted traces, logs and bounded metrics | Suggested 7 days for diagnostic traces, 30 for aggregates. Apply approved policy. |

A heartbeat is exactly renew, advertise or observe. Exclude these operations from permanent receipts, the run log and business outbox. The request body carries sequence. The key is tenant, namespace, authenticated session, operation, streamKey and sequence. For renew use task + "/" + canonical base-ten epoch. Use literal session for each other operation. A fresh stream starts at one. Each stream permits one outstanding sequence. Keep its request ID and stable body across retries. lastHash is H(the canonical operation body). Keep the original request ID alongside the disposition in last_response as {requestId, body}. Neither message timestamps nor transport retries change this identity.

1. Authenticate, verify time and lock authority, live session and matching attempt first. Enforce revocation and all time bounds even for duplicates. Serialize the first head via a plain insert with transaction retry on a unique conflict and all subsequent writes via a locked head. No read of an old pulse can confer authority.
2. At equal sequence, require equal hash and original request ID. Return the recorded response with fresh signed transport time. A changed key or body returns 409 key_reuse. A lower value or gap returns 409 sequence_conflict. Never use requestId alone to renew. Close and re-enroll before integer overflow. A client without recoverable sequencing stops and re-enrolls. It cannot reset an existing head.
3. At exactly next sequence, update the relevant projection and head and insert one pulses row in the same transaction. Read database UTC once after locking. Store renew details as lease-entry fields. Store the observed document only for observe. The committed session sequence is the advertise high watermark. A crash before commit changes nothing. A crash after commit returns the same result on an authorized retry. Re-signing never extends expiry. The partition timestamp is server receipt time.
4. Retain the head while authority can be exercised. Closing an epoch or session permanently fences its stream, even if individual pulse rows are gone. Archive its final head with the closed parent after the recovery horizon. The reference installation retains one small head per stream. It bounds periodic detail, not population growth from newly created sessions or attempts.
5. Use the assigned login and exact bounded deletion statement in maintenance.md. Clean eligible rows hourly or more often. One batch removes at most 5,000 keys. Follow the 90-day partition horizon. No runtime role owns partitions.
6. Use independent targeted holds in maintenance.md. A command hold never implies heartbeat retention. Releasing one hold does not release another. Audit placement and release under the exclusive retention lock.

## Admission without a fleet pause

Persist generation for every accepted desired change. admissionGeneration starts at one. Compare canonical desired snapshots excluding only generation, admissionGeneration and replicas. If identical, carry the previous admissionGeneration. Otherwise set it to the new generation. The submitted value must equal the server derivation. A client cannot suppress a floor increase. The SQL trigger compares parsed snapshots and rejects a different floor. New fields are admission-sensitive by default.

A valid claim requires admissionGeneration ≤ observed.generation ≤ generation, report age strictly below 45 seconds and the normal online checks. Ignore delayed reports below the floor and reject generation regressions on one session. A report never restores a disabled handler. After a replica-only increase, already healthy instances may claim without receiving hints. On decrease choose specific sessions for drain, block their new claims and continue unaffected sessions. At zero close admission immediately. During a revision change apply the predecessor compatibility exception in execution.md, always respecting the new floor.

Lock the fleet head before membership changes. The AFTER session trigger counts ACTIVE and DRAINING, including unready instances. Terminal transitions decrement exactly once. A lower target can leave live above ceiling temporarily. Block all additions until below target. The trigger calculates a hard ceiling of replicas plus surge only while replacing a live predecessor at publication. At registration the kernel also checks the actual remaining predecessor and current target under lock. Do not use stale surge room once the predecessor exits. Reconcile counters to independent counts. On mismatch freeze additions and repair under audited exclusive lock. SQL guards ordinary session writes. Direct head edits by the trusted kernel role are outside the public command surface and require audit.

## Lock hierarchy

Use transaction-scoped locks only. A multi-resource operation takes the ordered subset below, sorting keys within each class. Distinguish transaction receipt serialization from scoped lock domains. Use the two-int32 advisory API for each domain, with the first two signed big-endian words of H([domain,tenant,namespace,...key]) after decoding the digest. On collision coalesce duplicate lock IDs and take the strongest required mode. Bound lock waits and retry aborted transactions under the original identity.

| Order | Shared | Exclusive |
|---|---|---|
| 1. Non-periodic receipt or heartbeat stream serializer | None | Scoped operation identity |
| 2. Retention | Purge or redact | Place or release hold |
| 3. Scope authority | Claim, renew, begin, isolated session change | Scope revocation or emergency disable |
| 4. WorkerSet | Claim, renew and begin | Admission-sensitive publication, enrollment or membership transition |
| 5. Session | Claim, renew and begin | Fence, close or replace one session |
| 6. Domain rows | Resource head for effect dispatch | Graph locks in distributed.md, then applicable effect and grant rows, session row, pulse head and capacity |

Replica-only publication uses the fleet row CAS and no exclusive scope authority lock. Scope directory locking for generation allocation remains separate from authority locks. A session fence takes shared set authority and exclusive session authority. Perform eventual membership close in a separate ordered transaction. A renewal uses task, attempt, session and pulse head without the run. Lock the resource head before the effect row, including before an update that invokes its guard. Publication locks the same resource head for update. Never acquire a graph lock from a retention job or perform provider I/O inside a transaction.

## Broker session and reconciliation

Bootstrap grants only registration and its exact private reply. The Runtime generates a fresh local key pair. Use the enrolled certificate and proof of possession to redeem a one-use issuer challenge through the protected enrollment channel. The issuer binds the public key to scope, instance, assigned session, manifest, exact ACL digest, expiration and credential revision. The registration receipt contains the session, never a private secret. The issuer locates the record by authenticated session ID. Credential references are opaque. This credential provisioning interface cannot carry business commands. The kernel and Runtime use NATS for all native worker operations.

| State | Required action | Failure rule |
|---|---|---|
| PROVISIONING | Controller installs exact session subject permissions and creates the cancellation durable. Verify full filter and short-name mapping. | No pulls until both read back correctly. Fail after 30 seconds and fence. |
| READY | Connect again with session credentials. Verify private sync, report and advertisement. Close bootstrap connection. | Reject wildcard session grants. No downgrade during controller outage. |
| FENCED | Commit denial first. Stop new work, remove broad execution authority, retain only exact cancellation acknowledgement if eligible. | Grace ends at the earlier of command deadline and fence plus 60 seconds. |
| RETIRING | Revoke issuer access and close connections. Resolve pending command evidence through the kernel. | Never discard unclassified commands or assume stop from an ACK. |
| REMOVED | Delete only this session's cancellation consumer after final disposition and grace. Verify absence and retain audit. | Shared work and import consumers are never session cleanup targets. |

Follow the credential-policy and outage matrix in maintenance.md. The proposed lifetime is 1,800 seconds with jittered rotation. Keep the 45-second live session and 60-second lease independent. A controller outage never creates new authority.

Every 15 seconds and after restart compare committed bindings, issuer state, consumer configuration, fleet counts and supervisor inventory. Use version CAS on broker_sessions. The kernel alone decides fencing. The controller applies desired broker state. Retry idempotently with bounded backoff and no automatic adoption. A matching name with a different full digest is quarantined. Allow at most 2 × (maxInstances + maxSurge) outstanding cancellation consumers per set, including pending deletion. Stop new enrollment at this limit. Alert on unverified deletion after 300 seconds. Keep unresolved evidence even when this reduces availability. Maintain one consumer per compatible work filter regardless of replica count.

## Load, observability and sizing

Let A be running attempts, S active sessions, B measured indexed bytes per renewal, D and O indexed bytes per advertise and observe. Average pulse rate is A/20 + 2S/15. Daily bytes = 86400 × (AB/20 + S(D+O)/15). At A=1000 and S=50 expect 4,320,000 renewals and 576,000 session pulses per day. At an illustrative B=500 bytes renewals alone contribute 2.16 GB/day. Measure the new combined layout independently. Add journal-free graph events, head cardinality, hold age, peak bursts, object retention, index bloat, WAL, replication and backup copies separately. Provision at least 30% headroom beyond the measured high-water footprint.

| Proposed acceptance objective | Measurement |
|---|---|
| p99 enrollment to first eligible claim ≤ 30 s | Healthy issuer, available compatible backlog and pre-pulled images. Measure cold image pulls separately. |
| p99 recommendation to new ready capacity ≤ 60 s | From committed target to authenticated observation. Report supervisor delay separately. |
| No replica-only admission blackout | Drop all hints and check uninterrupted eligible claims on existing replicas. |
| Renewal p99 < 5 s and zero false expiries | 100, 1,000 and 10,000 active leases, shared and independent runs. Include session churn and lock wait. |
| Cleanup lag ≤ 1 h beyond TTL | Exclude holds. At constant population, unheld online row count stays below 25 hours of measured arrivals plus one batch per active cleaner. |
| Orphan cleanup ≤ 300 s | Measure from final disposition and end of grace under healthy dependencies. Track blocked exceptions separately. |

Run a real 48-hour constant-population soak and a separate seven-day simulated-clock run with partition rotation, legal holds, repeated deployments, cancellation, credential expiry, broker restart, database failover and controller outage. Compare high-water marks, oldest eligible pulse, consumer counts, WAL, CPU, lock latency and recovery time. Record attempted and successful operations separately. One duplicate external effect, stale promotion or cross-scope read fails the gate regardless of throughput. These targets are proposed acceptance thresholds, not measured results.


## Frozen core addendum

Reserve lookup slots and audit decisions under the lock order above. Targeted cleanup and hold placement share the exact lock identity and fresh-snapshot protocol in maintenance.md. Track blocked cleanup age separately from unheld backlog.
