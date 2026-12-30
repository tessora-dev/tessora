# Worker, broker and storage contracts

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## K03 worker lifecycle

The registry provisions deployment revisions from approved attestations. A Kubernetes controller starts an immutable image by digest. Handlers load packaged code locally. The attested Runtime verifies manifest and image and is the sole register caller. A workflow may never supply executable paths or dynamically install code. Multiple handlers may share a process only inside a single trust boundary. The registration may cover multiple implementation digests from that same attested image. Separate incompatible tenants, trust levels and egress profiles into distinct Pods and identities.

The legacy HTTP binding uses scoped paths, bearer identity and mTLS. The native Runtime uses the signed NATS mapping. Map the certificate to worker and immutable process instance. Verify attestation against the trusted workload inventory, image, namespace, CPU and memory limits, assigned GPUs, network and handler allowlist. An attestation digest addresses evidence in that inventory. Unknown evidence denies registration. Never trust a self-reported larger capacity. Deduplicate handlers by implementation. Each allowed handler maps to exactly one compatible deployment. The controller grants broker permissions only for approved bindings.

| Command | Guard | Commit |
|---|---|---|
| register | No live session for this scoped worker and instance, fresh enrollment, replica allowance | Issue fresh opaque session, sequence 0, ACTIVE for 45 seconds, no available handlers |
| advertise | Same live ACTIVE session, sequence exactly previous + 1 | Replace available subset, set expiry to database time plus 45 seconds |
| drain | Live owner, ACTIVE or DRAINING | Set DRAINING, clear availability, refuse new claims |
| claim | Active matching session, advertised handler, deployment and live capacity | Persist session, increment epoch, issue grant and lease |
| expiry | ACTIVE at or past expiry | Mark EXPIRED, stop claims, fence existing leases through the loss path |
| completion of drain | No live attempts | CLOSED, revoke broker binding and allow replacement |

Advertise every 15 seconds even when saturated. Expose only handlers with capacity. Empty availability is valid. A lost response retries the same key. Duplicate advertisements cannot extend expiry. New keys with stale or skipped sequence return 409 sequence_conflict. A worker identity mismatch returns 403 identity_mismatch. Fresh registration never inherits an old session. DRAINING permits existing grants only until the earlier of each hard attempt cutoff and the session drain cutoff 60 seconds from drain initiation. Return the session cutoff as expires. A repeated drain preserves it. At cutoff fence remaining attempts. Readiness requires an advertised eligible handler. On SIGTERM stop pulls, drain and relinquish safely before Pod termination. Set termination grace above drain plus final result publication margin. Kernel sweepers enforce deadlines independent of Pod health.

## JetStream profile

Use separate scope-isolated accounts or equivalent deny-by-default subject ACLs. Let P be ts.v1.{tenant}.{namespace}. Map the three stream families below to file-backed replicated streams. The controller owns stream configuration and durable pull consumers. Workers can pull approved consumers, reply to their delivery ACK subjects and publish to their exact result subject. Deny administration, broad inbox access and direct worker-to-worker business commands. Use a dedicated account-local reply prefix per identity. An internal RPC or progress hint cannot change committed state.

| Suffix under P | Publisher | Durable consumer and filter | Positive ACK boundary |
|---|---|---|---|
| work.{pool}.{class} | Kernel relay | One shared compatible group per pool and class | Worker observes result PubAck or durable terminal disposition |
| result.{worker}.{instance}.{session} | That worker only | Kernel group covering result.*.*.* | Inbox proposal, authenticated stale evidence or quarantine committed |
| effect.{effect} | Scoped effect relay | Kernel importer covering effect.* | Consecutive import committed or verified duplicate |

Use one prefix letter followed by unpadded lowercase RFC 4648 base32 of the first 16 SHA-256 bytes over RFC 8785 JSON, exactly 27 characters. For streams hash [tenant, namespace, family] using work/w, result/r, effect/e or cancel/x. For consumers hash the exact full filter string using work/c, result/d, effect/f or cancel/k. Use P.effect.* for import and P.result.*.*.* for results. Only the kernel may subscribe to those aggregate filters. Store the complete mapping and reject collisions. A work pool and class must have identical required handler sets across all consumers. Bind subject class via signed release execution and the persisted deployment. Require pool, executionClass, deploymentRevision, implementation digest and release in work. Compare every subject token to scoped state. A work envelope alone grants no secret or lease. Pull at most available slots and cap unacknowledged messages at twice provisioned slots per work consumer. Explicit ACK, AckWait 90 seconds and progress ACK every 30 seconds during active work are independent of database renewal. Use file storage, three independent replicas, discard-new on capacity, and no age eviction of outstanding messages. Provision at least 72 hours of measured peak traffic plus 30 percent margin. At 80 percent alert and throttle admission. At 90 percent stop fresh dispatch and preserve result capacity.

| Failure | Required recovery |
|---|---|
| Commit before publish or PubAck lost | Relay retries identical body and message ID. Set published only after PubAck. Repair stale QUEUED rows from SQL after stream loss |
| Redelivery during live ownership | Do not run a second handler. Delay NAK until next lease check. ACK obsolete dispatch only after authoritative closure |
| Capacity miss or transient DB failure | Delay NAK using 1, 2, 4, 8, 16 then 30 seconds. Do not consume a business retry |
| Invalid signature, subject or schema | Store digest, reason and isolated evidence reference under authenticated stream scope before terminal ACK. Never adopt an untrusted body scope |
| Result PubAck before worker crash | Retry delivery to inbox. If lease already lost, store only verified late evidence. Apply no stale output |
| Inbox commit before ACK | Return prior disposition on identical producer and message. Changed content quarantines. Repeat proposal under another ID cannot win twice |
| Permanent poison or repeated transient fault | Poison goes directly to quarantine. At ten transient failures page operations and keep retrying with capped delay. Never silently drop work |

Use the scoped messageId as the work or result deduplication ID with a family prefix. For results include the worker ID. For effects follow the inherited versioned ID. Broker deduplication is an optimization. The outbox ID is stable across all publication attempts. Claim outbox rows in short transactions and perform network I/O outside locks. Concurrent publications must be byte-identical. Relay cursors are scan hints only. Periodically rescan from the beginning. Each scope has its own restricted kernel transaction. ResultAccepted closes execution capacity even if verification or promotion remains pending. The applier compares the immutable proposal again before applying.

## Artifact access

A worker reads only promoted immutable descriptors projected into its resolved task input. The digest must occur in the signed grant and the exact ref, revision, digest, size, mediaType and classification must match that projection and stored descriptor. Another ref with identical bytes grants no access. Validate X-Tessora-Task-Grant, epoch, session, live holder, task, scope, read permission and classification before issuing a ticket. The task must be RUNNING. Capture a ticket expiry at min(now + 60 seconds, lease, grant, hard deadline). Fail closed at equality.

POST artifact-access returns an opaque ticket for the authenticated storage gateway. Resolve the endpoint from trusted deployment configuration. Pass the ticket in X-Tessora-Read-Ticket with the same worker credentials to GET /v1/artifacts/{ref}/revisions/{revision} on that gateway. Return exact bytes with the recorded media type and length only after rechecking live authority. Return 404 for invisible resources, 403 for denied access and 409 for expired authority. Refuse redirects and ranges. Recheck before every subsequent request. Never log bearer values, ticket bytes or URLs. A replay cannot refresh a ticket. Use a new request key after renewing a valid lease. Verify the content digest locally before use. A mismatch quarantines the object and blocks promotion. The gateway is an external adapter boundary defined in contracts/gateway.openapi.json. Its GET is separate from the control-plane API.

## Capacity and fairness

Reserve namespace, pool and per-release node slots under dispatch ID. Under claim also reserve session CPU in millicores, memory in bytes, GPU units, worker slots and handler concurrency. Sum across all handlers. Fail if any charge exceeds free capacity. Lock all affected capacity rows by full key. Record each positive dimension once. On close, decrement only rows whose released timestamp changes from null. A new attempt has a fresh dispatch. Result acceptance, queue timeout, loss and cancellation all use the same release primitive. Provider usage holds survive task closure until the 60-second window ends. Lock the provider dimension to expire old holds and admit new calls. Keep the original upper bound for the entire window. A caller timeout never returns quota early.

Use hierarchical weighted deficit round robin. Each scope exposes only opaque scope ID, class, feasible demand, oldest ready instant, weights and committed charge totals to the trusted scheduler. No payload, grant or document crosses scopes. Provision a fixed non-overlapping capacity slice per namespace for shared tenant, pool and provider limits. The controller verifies sum of slices never exceeds the parent ceiling. Freeze admission and drain affected holds before moving a slice. Independent controllers cannot edit slices concurrently. This conservative M1 design may strand idle capacity. Shared elastic lending is disabled.

Elect one scheduling leader per cluster using a database session lock. Rebuild tenant deficits from committed per-scope charge records and last completed rounds before resuming. Persist each scheduling decision in the scoped dispatch transaction. Stop admission on leader connection loss. Weight is positive and the unit cost is requested slots. Add weight once per round, cap at twice largest feasible charge and cycle eligible tenants then namespaces, repeatedly serving while both deficits and capacity permit. Skip a blocked candidate without deducting. Use aged priority, ready time and task ID as tie breakers. At equal cost with weights 1 and 2, a saturated evaluation over 3,000 admissions must be within five percentage points of the 1:2 target. Test with both tenants having adequate slices and no provider limit. Record infeasible demand separately.

## Observability and recovery

Carry valid W3C traceparent through API, broker and handler. Use linked spans across queue redelivery and child runs. Persist run, task, epoch, dispatch, message, event sequence, scoped actor and decision digest in protected audit correlation records. Never include raw inputs, prompts, provider secrets or signed URLs in telemetry. Allow only bounded labels for operation, outcome, pool, class and reason. Use protected scoped queries for per-tenant detail.

| Instrument | Alert or evidence |
|---|---|
| oldest_outbox_seconds, oldest_inbox_seconds | Above 60 for 5 minutes, inspect relay and applier lag separately |
| pending_effect_seconds, overdue_execution_total | Any overdue execution surviving two sweeps, stop affected adapter admission |
| lease_loss_total, renew_total | More than 1 percent losses in ten minutes with at least 100 claims |
| ready_age_seconds, infeasible_total | Feasible age above queue limit or unchanged infeasibility for 5 minutes |
| quarantine_total, import_gap_seconds | Any signature conflict or gap beyond two repair intervals |
| renewal_sql_writes_total | Report writes per renewal, lock wait p95 and WAL bytes at 100, 1,000 and 10,000 concurrent leases |

At 10,000 live attempts and a 20-second renewal period expect roughly 500 renewal requests per second before retries. Measure actual transactions and row writes separately. A renewal changes attempt and task projection plus one pulse and its watermark. Benchmark burst recovery and database failover. No throughput target is certified by this estimate.
