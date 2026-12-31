# ADR 005 · Worker Runtime modes and the local worker interface

**Accepted by the owner, 30 December 2026. Not implemented. Contracts not yet written.**
This record revises the 0.6.1 specification. It does not edit the
[0.6.1 snapshot](../../spec/README.md). Until a new edition carries these changes as
contracts, this record governs the points it names and the snapshot governs the rest.

## Context

The owner's intent for the worker plane has two purposes that the 0.6.1 text serves only
in part.

- A language with no SDK must be able to act as a worker through one simple channel.
- The Controller must be able to control a worker, for example stop dispatch and read
  its status, even when the worker program supports none of that itself.

The 0.6.1 specification already requires a Runtime sidecar in the worker pod and NATS as
the only path to the control plane ([execution plane, ADR 042](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md)).
It differs from the intent in two places. The Runtime calls the worker, so the worker
must run a server that implements Health, Invoke, Inspect and Cancel
([Runtime wire](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md)).
And the embedded mode is listed as "Reserved, reject", so an SDK may not reach NATS.

## What changes from 0.6.1

| Subject | 0.6.1 | This revision |
|---|---|---|
| Direction of the local call | The Runtime calls the worker, which serves Health, Invoke, Inspect and Cancel | The worker calls the Runtime. The worker needs only an HTTP client |
| Embedded mode | Reserved, reject | Allowed for the Go SDK, which links the same Runtime code |
| Invoke contract | Required | Deferred. It may return later as a second local profile |
| Local transport | Private Unix socket | Loopback with a mounted token file by default. A Unix socket is supported |

Everything else in ADR 042 stands. The control plane keeps authority, every grant is
fenced by epoch, and the operations of `nats-operations.json` are unchanged.

## Decision

1. **One Runtime, two packagings.** The Runtime is one body of code. It runs as a sidecar
   for any language, or embedded in the Go SDK. Both speak the same NATS protocol to the
   Controller. There is no separate protocol for a direct connection.
2. **Embedded mode becomes allowed.** This replaces "Reserved, reject" in the execution
   plane's mode table. The embedded Runtime carries the same fencing, lease, desired
   state and observation obligations as the sidecar.
3. **One packaging per pod.** A pod uses the sidecar or the embedded Runtime, never
   both. In a pod that has a sidecar, the worker container receives no Tessora NATS
   credentials. A worker that uses NATS for its own business gets credentials for a
   separate account, and neither account can see the other.
4. **The worker calls the sidecar.** The local interface is REST, with the worker as
   client. A worker needs an HTTP client and no server. The Runtime-calls-handler
   interface of 0.6.1 (Health, Invoke, Inspect, Cancel in `local.openapi.json` and
   `local.proto`) is deferred. It is not removed, and it is not to be built now.
5. **Local connection.** The default is loopback inside the pod with a mounted token
   file. A Unix domain socket is also supported.
6. **Liveness, heartbeat optional.** A worker that never sends a heartbeat for a task
   is renewed by the sidecar until the pool's per-task time limit. Once a worker has
   sent a heartbeat for a task, 15 seconds without another one stops renewal, so the
   task can be dispatched again. A worker that sends heartbeats also learns of
   cancellation. A worker that sends none and crashes is redispatched only at the time
   limit.
7. **Smallest worker.** `next` and `complete` are enough. `fail`, `heartbeat` and
   `health` are optional.
8. **Long poll, claim on demand.** `next` is a long poll. The sidecar may pull a
   dispatch ahead of time, but claims it only when a worker is waiting.
9. **Sidecar lifecycle.** The sidecar is a Kubernetes native sidecar container. It
   starts before the worker and restarts on its own. While it is unhealthy the pod is
   not ready. A finished result is stored on the pod's scratch volume before it is
   sent, and sending resumes after a restart. Work in progress when the sidecar
   restarts is dispatched again, which presupposes a retry policy.
10. **Embedded mode is the weaker isolation level.** Its credentials are limited to the
    worker's own pool and reply inbox, are short-lived and are bound to the session. The
    Controller still refuses claims from a paused session. A pool can be set to accept
    sidecar workers only.
11. **Large data.** Task input and output carry references. The sidecar offers optional
    upload and download calls that relay to object storage, using the existing
    `artifact_access` operation.
12. **Transport split, unchanged from 0.6.1.** Claim and renew use NATS request and
   reply. Results use JetStream.
13. **Status query.** `GET /v1/metadata` reports the worker's pool, the state the
    Controller currently asks for (active, paused, draining) and the tasks in hand.
14. **Two health checks.** "The sidecar is alive" and "the sidecar is connected to NATS"
    are reported separately, so the worker and Kubernetes can tell them apart. A
    Kubernetes HTTP probe calls the pod address and cannot read the token file, so how
    Kubernetes reaches the two checks is settled with the contract.
15. **Grace period before shutdown.** When the pod starts to shut down, the sidecar
    stops handing out new tasks. For a configurable time it still accepts `complete`,
    `fail` and `heartbeat`. It exits when the time is up, or earlier when no task is
    left in hand. This is the drain that 0.6.1 requires on SIGTERM
    ([transport](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md),
    K03), in which the Controller fences what is left 60 seconds after the drain
    starts. Two points are settled with the contract. Kubernetes signals a native
    sidecar container (decision 9) only after the worker container has exited, so the
    sidecar must learn of the shutdown another way. And the configurable time stays
    within the 60-second cutoff unless that cutoff becomes configurable too.

Decisions 13 to 15 were added on 30 December 2026 after a comparison with the Dapr 1.19
documentation, and belong to phase 2 of the development plan. The comparison changed
nothing in decisions 1 to 12.

Nothing in a worker pod calls the Controller over HTTP, in either mode.

## Local interface

The calls below are decided as a set. Only `next` and `complete` are required of a
worker. Paths and field names are a proposal and may
change when the contract is written.

| Call | The worker uses it to | The sidecar does |
|---|---|---|
| `GET /v1/health` | Learn whether the sidecar is alive and, separately, whether it is connected to NATS. Whether that is one path or two is settled with the contract | Keeps the connection and registers |
| `GET /v1/metadata` | Read its pool, the state the Controller asks for (active, paused, draining) and the tasks in hand | Follows the Controller's desired state |
| `POST /v1/tasks/next` | Long-poll for the next task. Receives input, deadline and a local token | Pulls dispatch from NATS, claims with the Controller, holds the lease and epoch |
| `POST /v1/tasks/{id}/heartbeat` | Report liveness and optional progress. The reply says whether the task was cancelled | Renews the lease. Stops renewing when heartbeats, once started, stop for 15 seconds |
| `POST /v1/tasks/{id}/complete` | Hand over the output | Stores it durably, publishes to NATS, answers success only after acknowledgement, resends after a disconnect |
| `POST /v1/tasks/{id}/fail` | Report failure and whether it is retryable | Same as complete |

The worker holds only the local token. The lease, the epoch and the NATS credentials stay
in the sidecar. The sidecar renews every 20 seconds, and returns a task from `next` only
after the Controller accepted the claim.

Proposed details, to be settled with the contract: every request carries the token from
the mounted file. `next` waits at most 30 seconds and answers `204` when there is no
work or the Runtime is not active. Repeating complete or fail with the same token and
body returns the first answer, and a different body under the same token is rejected. An
unknown, expired or cancelled token gets `409`.

## Control through the sidecar

The Controller's desired state and the Runtime's observation report are those of 0.6.1.
They work without help from the worker because the sidecar owns pulling, claiming,
renewing and publishing.

| Controller request | Sidecar | Controller, on its own side |
|---|---|---|
| Stop dispatch (paused) | Stops pulling. `next` returns nothing. Work in progress may finish | Refuses new claims from the session |
| Resume | Pulls again | Accepts claims again |
| Drain | Stops pulling, waits for work in progress, cancels at the cutoff | Refuses new claims, closes the session afterwards |
| Disable | Stops, cancels and discards credentials | Fences live grants |
| Read status | Reports state, tasks in progress, capacity, last worker heartbeat and version on a schedule | Treats a missing report as unknown |
| Change concurrency | Limits how many tasks it hands out at once | Enforces the cap on claims |
| Cancel a task | Stops renewing, discards a late result, tells the worker on its next heartbeat | Fences the epoch |

Two limits apply.

- The sidecar cannot stop code that ignores cancellation. It can only make sure that
  code's result is not accepted. Ending the process is the job of Kubernetes.
- The sidecar may be disconnected or altered. The Controller enforces each control on
  its own side as well, for example by refusing a claim from a paused worker. The
  sidecar is an enforcement and observation point. It is not the only defence.

## Considered and not adopted

- Using Dapr itself as the sidecar. It has no lease or epoch to prevent double execution, and it cannot let the Controller pause or drain one worker.
- A CloudEvents envelope, general state and binding components, a cluster component that injects the sidecar, and a second, gRPC, local interface.
- A token in an environment variable. The token stays a mounted file, so that rotation does not need a pod restart.

Deferred: an optional probe of the worker by the sidecar, which would stop dispatch and
release work early when the worker stops answering.

## Decided later, after measurement

The direction of both items is agreed. Whether and when to build them depends on
measurement.

- `complete` returning the next task in its reply, to save a round trip.
- The upload and download calls of decision 11.
- The latency the local hop adds. It has not been measured.

## Consequences

- A compromised embedded worker can pull work from its own pool. Sensitive pools should
  be set to sidecar only.

- A local trust question from 0.6.1 stays open in the default configuration: any
  container in the pod can reach loopback. The token file is the mitigation. A pod that
  needs stronger isolation uses the Unix socket.
- Cancellation reaches the worker at its next heartbeat, which is slower than a call
  from the Runtime would be.
- Every pod in sidecar mode runs one more container. Its resource cost has not been
  measured.
- Sidecar and Controller versions will differ during a rollout and must interoperate.

## What this record does not yet provide

- A machine-readable contract for the local REST interface, with exact field names and schemas.
- The packaging of the Python SDK, and whether the deferred Invoke profile returns.
- An edition descriptor, acceptance vectors or verifier support for the revision.
- A revised mode table, admission rule and credential rule as contract files.
- Any code. On `main` there is no sidecar and no embedded Runtime, and the SDK calls the
  control plane over HTTP to claim and renew. See
  [implementation status](../../docs/implementation-status.md).
