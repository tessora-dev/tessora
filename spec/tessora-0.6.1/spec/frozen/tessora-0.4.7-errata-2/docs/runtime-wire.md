# Native runtime protocol v1

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.

## NATS boundary

Use contracts/nats-topology.json for the subject templates. Use P = ts.v1.{tenant}.{namespace}. Use literal boot only for registration and reserve it against session allocation. Otherwise sessionOrBoot is the current session, including the original fenced session for the narrow cancel_ack exception. Every substituted token follows identifiers.schema.json. Core RPC requests use P.runtime.{worker}.{instance}.{sessionOrBoot}.rpc.{operation}. A kernel queue group receives requests. Allow a Runtime to publish only its exact authorized operations. Responses use one private reply subject P.runtime.{worker}.{instance}.{sessionOrBoot}.reply.{requestId}. Restrict subscriptions to the assigned identity, permit only the kernel responder to publish replies and reject any reply destination outside that exact format. No tenant-wide wildcard for a Runtime.

| Subject suffix | Transport | Direction and durability |
|---|---|---|
| runtime.{worker}.{instance}.{sessionOrBoot}.rpc.{operation} | Core request/reply | Runtime to authoritative service, durable mutation by receipt or pulse projection |
| runtime.{worker}.desired | Core hint | Kernel publishes generation only, Runtime performs sync |
| runtime.{worker}.{instance}.{session}.cancel | JetStream | Kernel outbox to exact durable session consumer, runtime-cancel payload |
| runtime.{worker}.{instance}.{session}.progress | Core | Best-effort hint containing task, epoch and progress ordinal, no authority |
| work.{pool}.{class} | JetStream | Existing durable work filter and controller-issued binding |
| result.{worker}.{instance}.{session} | JetStream | Existing signed-result contract with Runtime as holder |
| effect.{effect} | JetStream | Kernel importer only, no Runtime subscription |

One cancellation durable per session filters its exact subject. Use the k prefix with the short-name rule in transport.md. The desired multicast contains a generation number only. Retire session ACLs after fencing, preserving only the specific authorized late acknowledgement during grace. Provision the durable before admission. Reuse the command ID on republish. ACK after committed cancel_ack or authenticated stale disposition. cancel_ack echoes the command to record receipt only. Maintain an outstanding call as CANCEL_PENDING until local exit or fence is verified. Kernel timers close unresolved attempts independently.

## RPC encoding

Use UTF-8 canonical JSON and the inherited detached JWS convention with protected typ runtime-rpc or runtime-reply. The deployment trust store binds the signing key to scope, worker, instance, manifest and purpose. Authenticate the broker connection separately. Never derive caller identity from an unverified header. Check exact signed subject components, reply destination and scope. Apply the two-second future allowance in runtime-controls.md and check issuedAt and expires against database time, require 0 < expires − issuedAt ≤ 15 seconds and reject expired requests. Maximum wire envelope is 256 KiB. Reject unknown properties. Never use unsigned broker metadata to extend a deadline.

contracts/nats-operations.json is the allowlist. Resolve #/components pointers against contracts/openapi.json. Its worker routes define the logical body, path parameters, permissions and response shapes. In native mode do not send those operations over HTTP. External human and service routes stay on HTTP. Broker identity plus verified envelope substitutes for the HTTP authentication binding only on the native listener. No credential downgrade or automatic HTTP fallback. Large-object transfer is a separate data-plane exception.

For register, session is null. Otherwise require the current session unless a documented cancellation acknowledgement is being checked against a fenced session under the 60-second rule in runtime-controls.md. Verify the outer worker and instance against the registration. Require exactly the listed path fields and no others. Empty means {}. Validate body against the named schema, compare duplicated session, epoch and worker fields and enforce the taskGrant flag. When true, carry the complete signed task grant in grant and apply the same live checks as the HTTP boundary. Otherwise grant is null. requestId is the operation idempotency key. For custom call operations it is distinct from invocation identity.

Wait at most two seconds per request. On no responder, timeout or transport loss the outcome is unknown. Retry with the same requestId, target and logical payload, refreshed timestamps and signature, bounded by the live lease and hard deadline. For heartbeats the stream and sequence rules of operations.md replace the command receipt. For other operations the receipt digest covers the stable envelope excluding issuedAt, expires and traceparent. Handle receipt replay only after current authorization. An identical registration replay returns its original registration without extending expiry. For reads return current state. Changed logical content under a mutating key returns 409 key_reuse. Reply requestDigest covers the exact current request payload including fresh timestamps. Verify service signature, requestId, requestDigest and response shape before accepting. Sign a fresh reply around a replayed disposition. Never store cleartext signing keys or credentials in logs.

Map OpenAPI status and response bodies directly. A bodyless success uses {}. For custom operations success is 200 with the declared body. Signed 408 uses runtime-time-error only. For other errors use the same code, reason, message, traceId and retryable as the control API, with per-operation reasons in error-registry. Reject unauthenticated traffic without disclosing state. A transient 503 does not prove absence of a commit.

## Attempt journal

Apply 003-execution.sql after 002 in the same greenfield transaction. Use the seven roles. The kernel writes one adapter_calls row during successful claim using the current deployment manifest. Choose a namespace-unique invocation ID and freeze the canonical local invocation hash. The Runtime obtains its ID by call_read with the claimed task and grant. Reconstruct the invocation from admitted input, task epoch, claim deadline, handler and dispatch trace. Use the stored dispatch trace even when a request span changes. Only after reservation may the Runtime contact a handler or poller.

call_update uses adapter-call-update with expectedVersion. The response uses adapter-call. Under scoped run, task, attempt and adapter row locks check current session, epoch, invocation and version. Lock the adapter row immediately after attempt in the global order. First assignment of remoteRef or remoteRun is immutable thereafter. Commit version +1 and receipt together. The trusted kernel may fence or close a row after revocation without relying on a live Runtime. A disconnected Runtime cannot manufacture that permission.

| From | Permitted next | Guard |
|---|---|---|
| RESERVED | ACTIVE, UNCERTAIN, CANCEL_PENDING, FENCED | Persist remote identity before external start. Mark ambiguous delivery for investigation |
| ACTIVE | ACTIVE, UNCERTAIN, CANCEL_PENDING, CLOSED, FENCED | Same phase permitted once to attach native run ID. Only kernel closes after durable result acceptance |
| UNCERTAIN | ACTIVE, CANCEL_PENDING, FENCED | Original execution positively identified or quarantined |
| CANCEL_PENDING | FENCED | Cancel observed or cutoff reached. Keep actual exit evidence separate |
| CLOSED, FENCED | None | Terminal |

Use the same signed result and message ID on publication retry. The Runtime must durably spool immutable result bytes before claiming success to a local poller. Wait for JetStream PubAck before successful callback response and work ACK. Only the kernel may set CLOSED with the accepted envelope digest. Expired result evidence cannot advance a run. Reconcile a lost callback response by consulting the recorded callback receipt or the durable result. If a partial launch cannot be resolved, record uncertainty and block unsafe reuse.

## Local worker SDK contract

contracts/local.openapi.json and local.proto expose equivalent health, invoke, inspect and cancel commands. For HTTP use a private UDS listener. Supply epoch on every inspect or cancel query. Reject a missing epoch. For gRPC bind Key to invocation and epoch. Map input_jcs and succeeded_output_jcs to canonical JSON objects. Every required proto scalar must pass the same semantic validation even if its transport default is present. Exactly one disposition is required. cancelled must equal true. Translate malformed, forbidden, missing, conflicting, unsupported and unavailable to INVALID_ARGUMENT, PERMISSION_DENIED, NOT_FOUND, FAILED_PRECONDITION, UNIMPLEMENTED and UNAVAILABLE respectively. A handler failure is a status body, not a transport error.

SDK authors implement Health, Invoke, Inspect and Cancel. Health returns a stable process instance until restart. Invoke atomically reserves the key and returns a running or terminal status within two seconds. Delegate long operations asynchronously. Same key and canonical input returns current status. Changed input under the same key must fail without execution. Inspect never launches work. Cancel is idempotent and may return RUNNING until stopped. Track progress monotonically. Persist terminal status through the attempt deadline plus the configured redelivery window. Keep handler errors inside the registered code vocabulary. The Runtime derives error class, validates output, stages it, measures usage, signs and publishes. The application never chooses a different task, capability or retry policy.

The count example receives {"text":"Tessora"} and returns {"count":7}. Follow examples/local-invocation.json and local-status.json. For an existing synchronous REST endpoint, wrap it with a private adapter that implements invocation identity, status and cancellation. Simply proxying a POST without those guarantees fails conformance.
