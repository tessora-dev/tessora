# Worker Runtime and execution plane · 0.4.7

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.

## ADR 042 · accepted for design

Tessora owns orchestration. A Go Runtime owns the execution session. The application implements handlers. One Runtime instance serves one scoped worker identity and one trust domain. Mandatory NATS connects this instance to the control plane. HTTP and gRPC are local application transports. Large bytes move over authenticated data-plane HTTP. A Temporal connector can also use outbound native SDK traffic to a configured Temporal Service. Neither the worker nor its adapter has SQL credentials.

This edition changes the worker boundary without changing graph semantics. Keep interpreter 0.4.1, source tessora.io/v1alpha3, revision 3 history, existing canonical release hashes and signed fixtures. Runtime manifests have their own runtime.tessora.io/v1alpha1 identity and signature. Protocol 1.3 must be selected explicitly at deployment. Reject unsupported combinations before registration. The present chapter, the runtime wire contract and the adapter profiles supersede older assumptions about worker HTTP calls and process identity. Earlier operation permissions, fencing, protected safety and receipt rules remain mandatory.

| Logical plane | Decision owner | Failure rule |
|---|---|---|
| Control | Kernel, scheduler, controller and registry | No authority from a disconnected cache |
| Execution | Runtime, local handler or external connector | No new local launch without an accepted claim |
| Messaging | Core NATS and JetStream | Message delivery never proves ownership |
| Data | PostgreSQL, artifact gateway and object store | Missing evidence blocks promotion |
| Governance | Identity, policy, budget and audit services | Runtime may narrow authority only |

```mermaid
flowchart TD
  A[Operator] --> K[Kernel]
  K --> D[(PostgreSQL)]
  K <--> N[Core NATS]
  K <--> J[JetStream]
  N <--> R[Runtime]
  J <--> R
  R --> H[Local HTTP or gRPC handler]
  C[Conductor poller] --> R
  R --> T[Temporal Service]
  T <--> W[Temporal Activity Worker]
  R --> G[Artifact gateway]
```

## Packaging and authority

The registry verifies the publisher's detached Ed25519 signature with typ runtime-manifest over canonical payload using the inherited signing convention. The manifest reference is the canonical payload digest. Bind approved manifest, controller assignment, attested runtimeImage and workerImage, deployment revision, credentials and scope. Resolve implementation against the immutable capability bundle. The handler's input and output schemas come from its pinned types and manifest. Reject duplicate implementation or handler names, inconsistent images, exceeded quotas, dynamic executable paths, arbitrary remote URLs and undocumented profiles. A runtimeImage change needs a new signed manifest and drained session. The optional standalone connector pins its own packaged adapter as workerImage and separately verifies the intended remote worker build.

The attested worker principal on the wire denotes the Runtime acting for this deployment. The controller verifies both containers or the signed standalone bundle before accepting registration. The application receives no broker credentials, controller token, protected provider key, signing key, raw task grant or database access. Register all approved handlers in one trust domain, advertise healthy ones only and reserve the sum of handler resources. Apply the lowest of signed limits, deployment ceilings, desired slots, measured availability and handler concurrency. An operator cannot increase a signed maximum. The Runtime's overhead is reserved separately from advertised worker capacity.

| Mode | Scope | Gate |
|---|---|---|
| Sidecar | Paired application and Runtime, one Pod, private local transport | Required |
| Standalone | Dedicated Runtime beside an isolated VM service or native Temporal connector | Required |
| Embedded | Future Go library with the same fencing obligations | Reserved, reject |
| Process | Future supervised CLI with exit, I/O and secret rules | Reserved, reject |

## Managed lifecycle

Controller provisions signed runtime_manifests and worker_sets rows according to execution.md. An authorized operator applies generation 1 with expectedGeneration 0 to runtime_apply. Serialize initial creation under scope lock, then lock the current generation for subsequent changes. Require generation = expectedGeneration + 1, exact scoped worker, known manifest, monotonic credentialRevision and capacity within enrollment. Persist immutable runtime_generations, operator identity, idempotency receipt and admin audit in one transaction. Generation rows are the durable desired-state log. A relay can publish scoped generation hints after commit. Loss of every hint must be harmless.

An instance starts from an assigned manifest and an attested bootstrap identity. It registers before pulling, receives an inactive-for-pulling session, performs sync, verifies desired state, checks the handler and advertises. A startup session may claim only after all checks. Observe every 15 seconds and sync on reconnect or hint. Persist the server receipt time with each report. Use the most recent report for each current session for runtime_describe. Missing or older than 45 seconds is unknown and must not authorize a claim. Accept only reports within the admission interval in operations.md. On gaps read the full latest snapshot. Return an empty observed array before the first report, then one current report per live session. Recheck authoritative desired state during claim even when an old Runtime is still advertising.

| Desired action | Local effect | Control-plane enforcement |
|---|---|---|
| ACTIVE | Start or resume healthy pulls | Only an admission-eligible report and active session permit claims |
| PAUSED | Stop new pulls and advertise empty | Existing attempts may complete and renew within deadline |
| DRAINING | Invoke drain, cancel unfinished work at cutoff | No new claims, close after completion or fencing |
| DISABLED | Stop, cancel and discard credentials | Immediately deny new calls and fence live grants except audit and cancellation acknowledgements |
| Lower slots or disable a handler | Stop excess pulls and let admitted work finish | Enforce new cap immediately on claims |
| Rotate credential or replace manifest | Drain old assignment, attest a new instance | Do not hot-load code or silently swap an adapter |

Re-enabling after drain or disable requires a fresh session. Diagnostics return redacted health, metrics and observed state. No management operation executes arbitrary shell commands. K8s and VM supervisors own process restarts. Control commands govern execution eligibility.

## Runtime failure and cancellation

Readiness requires broker, registry sync, valid trust bundle, handler health and capacity. Loss of capacity alone does not fail process liveness. Check local health every 5 seconds with a 2-second timeout. Inspect each running invocation at least every 10 seconds. A different process instance, missing invocation or two consecutive failed inspections suppress renewal and start cancellation. A status older than 15 seconds is insufficient to renew. A healthy container alone is insufficient. Keep the earlier hard deadline, progress timeout, 20-second lease renewal and broker ACK clocks independent.

Cancel the authoritative task first under lock. Persist the cancellation event and durable outbox notification targeting worker, instance, session, task and epoch. Deliver via JetStream. On match stop output publication, request cooperative cancellation, wait up to five seconds within the remaining deadline, then isolate or terminate the supervised worker if supported. Record actual local stop separately from receipt of the command. A stale session cannot cancel a replacement. If stop cannot be proven, retain FENCED, stop admission and escalate. Never equate a lost ACK with successful termination.

A restarting Runtime never inherits an old grant. For recovery of the same workload incarnation stop pulls until its old session is fenced. Independent replicas continue. Keep local invocations and results keyed by invocation and epoch. If an old handler survives, isolate it before re-enrollment. Recover committed inbox results through the kernel. Evidence left only in local storage is untrusted until revalidated. An ambiguous write always follows the protected recovery rules. External connector recovery may inspect a known remote handle under separate reconciler authority but cannot issue a fresh submission.

## Deployment and operator guide

For Kubernetes use a paired Pod with separate non-root identities, immutable images, read-only roots, dropped capabilities, bounded scratch and explicit CPU and memory requests and limits. Use a shared emptyDir for the UDS path with narrowly scoped group access. Keep signing material in a Runtime-only projected volume. Disable default token automount. Issue workload-bound short-lived credentials. Start the Runtime's local listener before the polling worker and defer registration readiness until health checks pass. Avoid a circular startup probe that requires the application before it can start. Initiate managed drain before deletion. Set termination grace at least 90 seconds for the 60-second drain and result margin. Abrupt termination must remain safe without hooks.

Treat all containers sharing a Pod network as potentially able to reach local TCP. A Pod-level allowlist alone cannot establish per-container egress isolation. Where the local trust model requires independent isolation, use separate protected execution domains or enforce process-level network controls and peer identity. Refuse an untrusted poller on an unauthenticated shared loopback. Standalone local transports require the same UDS ownership or a separately certified authenticated tunnel. Restrict outbound endpoints to assigned NATS, artifact gateway, identity bootstrap and explicitly approved connector services. Secret references select registry-approved logical names only. Resolve them through mounted short-lived credentials, never through broker payloads. Fail closed on expiry or unknown scope.

Artifact input projection uses a verified Runtime fetch and a private read-only per-invocation directory. Output files are staged by the Runtime after digest and schema verification. Reject symbolic links, traversal, overwritten inputs and size excess. Revoke mounts and delete scratch on termination. External profiles in this edition accept inline, non-sensitive JSON only. No local path, secret, ticket or unrestricted URL crosses an adapter.

Measure active and desired generation lag, blocked admissions, handler liveness age, cancellation latency, RPC timeouts, duplicate suppression, orphan count, remote uncertainty and rejected stale results. Label by bounded profile, operation, status and class only. Link instance, session, remote handle and epoch in restricted traces. Alert on any unresolved external call after cutoff, two missed sync intervals or a fence violation. Measure idle RSS, CPU, connection count, dispatch p50/p95/p99 and 1 KiB, 64 KiB and staged 16 MiB transfers at 1, 16 and 128 slots against the same direct handler. Publish results per mode before approving a default sizing recommendation.
