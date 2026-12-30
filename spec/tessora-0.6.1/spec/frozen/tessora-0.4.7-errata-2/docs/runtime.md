# F06, F07 and F10 | Runtime and wire semantics

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Transactions and order

For graph transitions follow execution.md for authority locks and operational exceptions. Capture one database UTC instant after acquiring locks. Supply it explicitly to every history row in the transition. Sequence numbers distinguish simultaneous events. Order all applicable locks by case, run, task, attempt, adapter call, subject binding, effect, grant, incident, worker session, dispatch, scheduling, capacity and holds. Follow contract-corrections.md for shared run locking and first creation. All state, history, request receipt and outbox records for a transition commit together. Retry serialization failures with the same identity. Perform no provider I/O while holding locks. Commit no more than 64 pure transitions at once, then enqueue continuation.

Run states are ACTIVE, WAITING, SUSPENDING, SUSPENDED, COMPLETED, FAILED and CANCELLED. WAITING holds only durable waits. A matching event resumes it. Suspension blocks new claims, drains attempts and freezes advancement until explicit resume. Cancellation fences attempts and retains outstanding effect investigations. Terminal runs admit evidence and annotations only.

Task path is BLOCKED → READY → QUEUED → RUNNING → RESULT_PENDING → SUCCEEDED. CANCELLED fences further task activity. RETRY_WAIT returns to READY through a durable timer. Exhaustion opens INCIDENT. Under the run lock, consume one token per incoming edge, item and generation. Record expected fork branches before dispatch. Join once after all accepted outputs. A failed branch prevents advancement until resolution. Reject choice and rework nodes in M1.

## Admission and routing

Select only workers authorized for the exact capability and image, tenant, namespace, network, trust zone and region. No implicit fallback. Show waiting reason on no match. Advertise every 15 seconds and exclude registrations after 45 seconds. Drain by stopping pulls and finishing or relinquishing current leases. Registration cannot renew an attempt.

Within each scheduling round add positive tenant and namespace weights to their respective deficits, capped at twice the largest eligible slot charge. Visit in rotating order. Among eligible tasks use priority 0–7 aged one step per minute to seven, then FIFO. Skip requests exceeding deficit or capacity. Charge both deficits only after successful reservation. Track oldest feasible wait and compare weighted shares under steady equal-cost load. No starvation guarantee is possible for jobs that never fit. Alert on permanently infeasible resource requests.

At dispatch reserve namespace and pool slots once. At claim retain the slot reservations and separately charge worker CPU, bytes, GPUs, slots and handler concurrency once. A miss leaves the dispatch available to compatible peers. Release unclaimed reservations at queue deadline after recheck. Never reserve twice on redelivery. Rolling 60-second provider windows count actual requests and reserved token upper bounds. Retrying consumes new request capacity. Human and timer waits hold no worker slots.

Map accepts at most 10,000 unique stable keys with at most 32 in flight. Snapshot key, digest and ordinal before starting. Empty input yields an empty result. Duplicate keys in source fail. Duplicate completion of the same key is idempotent. Above 65,536 canonical UTF-8 bytes use a digest-pinned manifest of ordered pages. Validate each page's digest, contiguous ordinal range and element schema. Read incrementally. Return ordered immutable result pages with count and aggregate digest. Consumers see the same logical array. Record summary per child shard if contention warrants it.

## Dispatch and results

1. The relay publishes work.schema.json on ts.v1.{tenant}.{namespace}.work.{pool}.{class}. Durable pull consumers share a compatible pool. Retry until PubAck using the original message ID.
2. The claim operation verifies workload identity, current dispatch, release, image and admission. The winner increments epoch. Return signed task grant, lease, projected input and hard deadline. Task grants are required for protected worker calls using the signed RPC grant field, the authenticated holder and effective server-side grant lookup. A body cannot supply a replacement worker identity.
3. The stage operation allocates an epoch-scoped upload URL. The complete operation verifies actual bytes, digest, length and schema, then yields immutable staged reference. A mismatch quarantines the bytes. A relinquished lease invalidates unused upload authority. A task without application output stages a validated empty object.
4. Publish signed-result.schema.json on ts.v1.{tenant}.{namespace}.result.{worker}.{instance}.{session}. A worker may ACK work after durable result PubAck. The result consumer verifies subject, signing identity, binding, expiry, schema and referenced bytes. Persist proposal and RESULT_PENDING together before ACKing the result. Duplicate same message and digest returns prior disposition. Reused identity with changed content is quarantined. Invalid signatures are never accepted as late evidence.
5. A recoverable applier validates disposition and commits output, promotion, reservations, receipt, history and successor tokens once. A protected result additionally requires the authoritative CONFIRMED operation. RESULT_PENDING is exempt from lease reclamation. A supervisor retries abandoned pending rows. Late results after fencing are evidence only. Cancellation still blocks propagation.
6. Do not rely on broker deduplication windows. For the pilot use file-backed storage, three replicas on independent hosts, explicit ACKs, limits that reject new messages rather than evicting unprocessed work and monitored capacity. Size retention beyond the certified outage window. Preserve unsent outbox records, recover missing dispatches from the database and quarantine poison messages before terminal ACK.

## Timing

| Clock | Starts | Default and consequence |
|---|---|---|
| Overall | first READY | 30 min, includes queues and retries |
| Queue | each QUEUED | 5 min, work.deadline is earliest queue, overall or run cutoff |
| Attempt | successful claim | 10 min, claim.deadline is earliest attempt, overall or run cutoff |
| Lease | claim or valid renew | 60 s capped by claim.deadline, renew every 20 s |
| Progress | last strictly increased progress | 90 s on progress-reporting tasks, independent of renewal |
| Broker | work delivery | 90 s AckWait with independent progress ACKs |
| Human | assigned revision | B02 reminder at half the assigned SLA, escalation at expiry, no automatic approval |

Use UTC instants with Z. At equality the deadline has passed. A missed renewal at second 20 permits renewal at 40 before the original expiry at 60. A lease renewed near a hard deadline ends at that deadline. Worker clocks schedule early renewal only. DB time authorizes transitions. A late pending result cannot reopen a closed run. Review measured clock skew before rollout.

## API replay and error registry

The schema declares request shape and allowed principal classes. Verify actor, membership and current operation rights before exposing any receipt. Scope is tenant, namespace, effective actor, operationId, canonical target and Idempotency-Key. Create uses a collection target. Hash canonical body. A changed body under a used key yields 409. Persist receipt with the change. Check both request identity and event identity before consuming a signal.

| Operation | Replay rule |
|---|---|
| create_case, start, command | Same authorized receipt before stale version checks. Never repeat creation or attachment |
| query, effect_status | Read live redacted state, no command receipt or workflow transition |
| signal, assertion | Deduplicate by scoped source and event ID. A second key for identical run, name, correlation and payload returns the same receipt. Expired assertions grant no new rights |
| decide | Only an authorized historical receipt. No repeated vote or grant issuance |
| claim, renew | Recheck holder, epoch, scope and expiry. Expired lease gives 409. A replay never extends time. Use the sliding heartbeat window |
| stage, complete, release | No URL beyond expiry or renewed authority from a replay. A repeated release may return acknowledgement only |
| reconcile, retry, resolution | Recheck role, return prior receipt only. Never repeat lookup, reservation or human authorization |
| begin, record | Reconcile against authoritative effect version and provider proof. Never reissue on transport retry |

HTTP 400 malformed, 401 invalid identity, 403 denied visible action, 404 invisible resource, 409 conflict, 422 invalid semantic input, 429 capacity, 503 unavailable. Only the last two allow transport retry with the original key. Workers use contracts/error-registry.json. Reject inconsistent code/class pairs. Transient follows the signed claim budget and deterministic task delay in hardening.md. Overall time may permit fewer attempts. Business errors follow declared edges or open incidents. Permission, internal and invalid input open incidents. Unknown effect overrides all retry decisions.

## Response semantics and validation · 0.3.3

start, command and query expose the same run view. outcome is mandatory. Only COMPLETED permits SUCCEEDED or REJECTED and requires one of them. Every other state carries explicit null. FAILED is a technical failure. A rejected proposal completes with REJECTED. A rejected bid is an excluded child result, not a failure of the parent. Preserve prior decisions in the case timeline.

Keep code as the coarse status family. Return reason, message, traceId and retryable on every error. See contracts/error-registry.json for the full machine vocabulary. Classify before responding and redact resource existence. Never inspect stale protected data merely to provide a more precise reason.

| HTTP / reason | Required client behavior |
|---|---|
| 409 stale_version | Reload the run or human task and review current revision |
| 409 stale_effect_version | Query authoritative effect status, never resubmit effect |
| 409 key_reuse | Reject changed body, investigate caller identity and intent |
| 409 lease_expired or epoch_fenced | Stop work, discard execution authority, report evidence only |
| 409 grant_consumed or target_changed | Recover existing operation or request a new decision after review |
| 409 invalid_transition | Inspect current state. Do not force state changes |
| 422 invalid_binding or invalid_payload | Correct input against the locked schema |
| 422 unsupported_profile or unsupported_assertion | Require a supported contract, no fallback to ordinary signal |
| 422 invalid_evidence | Obtain certified provider evidence |
| 422 invalid_time | Correct calendar date and UTC syntax |

A non-UTC string, invalid Gregorian date or out-of-range time fails input validation. Wire timestamps require year 0001–9999, UTC Z, seconds 00–59 and at most six fractional digits. Reject leap seconds, offsets and trailing whitespace. Require format assertion plus a real calendar validator at every import, API, signature, message and fixture boundary. Never normalize an impossible date into a different day. Validating lexical syntax alone is insufficient. The canonical signed timestamp string is preserved verbatim.

Reserve each approved assertion name against ordinary signals. Reject unknown assertion names and unapproved schemas before consumption.
