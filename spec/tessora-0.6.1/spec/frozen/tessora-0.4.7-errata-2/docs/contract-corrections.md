# Contract decisions for 0.3.3

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


These rules govern new releases. Keep the prior interpreter and signed bytes for active releases. Recompile and sign new releases from verified sources. Refuse an unknown interpreter. Never edit a published digest in place.

## Transport and authority

NATS JetStream is required for durable work, results and effect notifications. There is no polling transport profile. The native Runtime uses authenticated NATS RPC. External operators use HTTP. Core NATS may carry lossy progress hints only. Losing all hints must leave leases, deadlines, approvals, budget, business outcomes and recovery unchanged. PostgreSQL owns committed state. A broker ACK cannot confer execution authority.

| Stream of facts | Only application writer | Order and deduplication | Reader |
|---|---|---|---|
| Run history | Kernel | tenant, namespace, run, seq | Recovery and projections |
| Effect history | Effect service via the ledger trigger | tenant, namespace, effect, version | Relay, recovery and kernel importer |
| Confirmation | Effect service via the same trigger | One terminal row per scoped effect | Kernel applier |
| Import receipt | Kernel | One scoped effect version maps to one run sequence | Repair scan |

For each kernel graph transition lock the run FOR UPDATE, allocate consecutive seq starting at 1 from the last committed history row, and append in transition order. A rollback consumes no sequence. Do not use run.version as seq. Store kind, revision 3, body and the captured UTC instant. An import uses EffectObserved with the exact effect-event body. IncidentOpened, IncidentClaimed and IncidentResolved carry the entire resulting incident. A terminal run may receive audit events without advancing tokens. No total order across runs is implied.

Each effect insert or transition supplies changed_at from the locked transaction clock. Its append-only effect_history row doubles as a transactional outbox. The kernel operates the relay under its scoped read grants and a dedicated publish identity. The relay reads committed rows under the verified owner scope and publishes effect-event.schema.json on ts.v1.{tenant}.{namespace}.effect.{effect}. Only the effect relay may publish. Only the kernel importer consumes this durable pull subscription. Use tenant/namespace/effect/version as Nats-Msg-Id. Reuse it through PubAck and recovery. The general runtime outbox and relay checkpoints are defined by 002. In addition, the required repair algorithm scans each scope for committed rows without an import receipt. Recheck after restart and at least every 30 seconds while healthy. Page by effect ID and version, restart scans from the beginning and back off repeated unacknowledged sends. PubAck alone cannot retire a row.

On delivery, verify subject, scope and schema. Compare the canonical body with the immutable SQL row, mapping ns to namespace, effect_id to effect, snake case to camel case, omitting null receipt and formatting recordedAt in UTC. Quarantine mismatches. Import versions consecutively from 1. Defer and repair missing predecessors from SQL. When retries cross runs, route each version to its recorded task's run and check the predecessor receipt across the scoped effect. Never hold two run locks during repair. Commit history and effect_imports together before ACK. A matching duplicate is ACKed without a new sequence. A conflicting duplicate never replaces the original. Retain rows through the entire audit and restore horizon.

## Lock protocol and first creation

Acquire only relevant resources, in this order. Within a class sort by the complete scoped key in ascending UTF-8 byte order. Restart on deadlock or serialization failure with the same command identity. Never upgrade a shared lock in place.

1. Case, then run, then task, then attempt. The kernel takes write locks for changes. Effect begin takes FOR SHARE on the run and FOR UPDATE on the task. Recheck ACTIVE, task.run, RUNNING, holder, lease, epoch, grant, admission and deadlines after locking. The task projection is authoritative for this check.
2. Lock the resource head as required by operations.md and read the immutable subject authority in the same transaction. Issuance inserts once under its unique key. A competing issuer re-reads on conflict using a fresh snapshot. Deny invisible or conflicting ownership. Missing ownership never triggers implicit issuance.
3. Lock the existing effect for update. For a missing operation use INSERT ON CONFLICT DO NOTHING then re-read and lock the winner under READ COMMITTED. On an invisible winner deny without details. Require equal document, action, operation unit, intent and approval binding for reuse. A reservation conflict cannot authorize a replacement. Then take grant, incident, worker session, dispatch, scheduling, capacity and hold locks in that order.
4. Capture time, repeat all time-sensitive guards and commit receipts, state and owned history together. A conflicting receipt rolls back the losing transaction. Call providers only after commit.

Cancellation or suspension winning first prevents begin. Begin winning first leaves an obligation to reconcile even after cancellation. A sweeper locks only the effect and writes its own history. It never calls back into the kernel under that lock. The importer opens any required incident under the normal kernel lock order. Reconciliation reads grant history only in the owner namespace. It issues commands to the effect service and cannot update the ledger directly.

## Confirmation and uncertainty

Begin sets execute_by to the earlier of the hard attempt deadline and captured time plus 60 seconds. Deny an elapsed cutoff. Clear execute_by on exit from EXECUTING. Every 10 seconds inspect due rows in deadline and ID order. Recheck version and state under lock. At now >= execute_by advance an unchanged EXECUTING to UNKNOWN exactly once. Record the prior execution version, deadline and observation time in the recovery audit using the execution and timeout rows and the pinned attempt deadline. This internal timeout supplies no provider proof. Never manufacture a refusal or send again. Start lookup by stable key through the authorized reconciliation path. A late definitive reply must use the same path after timeout. If no decisive evidence is available, retain uncertainty and escalate to manual review. Provider references must contain 1–256 Unicode scalar values without truncation. Preserve case and exact bytes.

Use effects.md for the canonical intent and argument digests. The applier reads confirmations within the owner scope. Use confirmation.schema.json as the projected contract, excluding the SQL timestamp. Require exact tenant, namespace, run, task, accepted epoch, effect ID, operation key, intent digest, confirmed version and receipt. Derive those fields from trusted dispatch, approval, the latest consecutive imported event and staged effect output. Verify bytes and signed output digest separately. A worker receipt by itself has no authority. There is no public confirmation lookup. The kernel has no ledger write or raw proof access.

A missing import or confirmation holds RESULT_PENDING. Schedule a durable recheck after 5 seconds. At 60 seconds from proposal acceptance open one projection_lag incident and continue repair without new dispatch. An open or claimed blocking incident prevents promotion until an authorized resume. A conflicting receipt or binding opens invalid_evidence and quarantines the proposal. A valid confirmation for an older epoch may settle the business operation through recovery but cannot promote the stale worker result. Require a separately authorized audited recovery decision before advancing that run. An UNKNOWN import opens ambiguous_effect even when the worker has disappeared. Track pending age, oldest unimported version age, overdue execution count and incident age per namespace. Put effect IDs and trace IDs in protected logs, never metric labels.

## Incident commands

Use POST /v1/tenants/{tenant}/namespaces/{namespace}/incidents/{incident}/commands with the documented human identity, tessora.incident_command, current case access, Idempotency-Key and incident-command.schema.json. The actor comes from verified identity. Creation is internal, OPEN v1, unique per active task and reason. Lock the run, task and incident. Authenticate and authorize before replay. A matching receipt returns its original response. A changed body under that key returns 409 key_reuse. For a new command compare expectedVersion before transition, returning 409 stale_version on mismatch.

| Input | Guard | Atomic outcome |
|---|---|---|
| claim | OPEN, eligible responder | CLAIMED, owner set to actor |
| resolve retry | Owner, retry_exhausted, remaining approved recovery allowance, safe read-only task | Schedule one durable retry |
| resolve resume | Owner, original blocker cleared, all normal guards satisfied | Re-evaluate pending work once |
| resolve cancel | Owner with run cancellation authority | Apply ordinary cancellation and keep unresolved protected obligations |
| resolve acknowledge | Owner, terminal run with independently settled obligation or obsolete alert | Record evidence only |

Each success increments version once, records a receipt and appends one incident event. Resolve requires CLAIMED and a digest of accessible immutable evidence bound to the incident, version, decision and actor. Persist RESOLVED with owner, decision and evidence. Reject inadequate evidence with 422 invalid_evidence, disallowed actors with 403 permission_denied and illegal transitions with 409 invalid_transition. Never reopen a resolved ID. Remind after 24 hours and escalate after 48 hours from opening without changing authority. If the owner becomes ineligible, freeze and escalate to operations pending an authorized reassignment contract. No command grants effect permission, certifies absence or bypasses separation of duties. Reject retry where no recovery allowance is defined.

## Validation and dependencies

Load documentSchema from each index entry independently of phase. Validate its positiveControl against that same schema before testing the mutation. Run structural checks without format plugins. Require the first expected rejection in the specified layer and its exact JSON Pointer. Record the context, clock, tool version and digest. A control failing the selected layer invalidates the test. Sort simultaneous diagnostics by phase precedence in acceptance/oracles.md, then escaped pointer bytes, then code bytes. Use validationDiagnostics for internal codes. A null responseReason stays internal. Return only reasons listed for the operation and status. Broker quarantine has no HTTP response.

Use ASCII character classes, anchors and bounded repetitions common to Go regexp and Rust regex. No lookaround or backreferences. Apply lexical patterns to the entire string with multiline disabled, reject trailing line breaks and use schema exclusions for zero year and zero trace or span identifiers. Check Gregorian validity separately. Require the same verdicts for both engines before F12 closes.



## Frozen core addendum

The adoption command in recovery.md extends the human table above. The only internal exception is the atomic system claim and resume in that chapter. It uses the same two version increments. A human resolve command cannot replace the adoption action.
