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
   both. In a pod that has a sidecar, the worker container receives no NATS credentials.
4. **The worker calls the sidecar.** The local interface is REST, with the worker as
   client. A worker needs an HTTP client and no server. The Runtime-calls-handler
   interface of 0.6.1 (Health, Invoke, Inspect, Cancel in `local.openapi.json` and
   `local.proto`) is deferred. It is not removed, and it is not to be built now.
5. **Local connection.** The default is loopback inside the pod with a mounted token
   file. A Unix domain socket is also supported.
6. **Liveness.** When the worker has sent no heartbeat for a task for 15 seconds, the
   sidecar stops renewing that task's lease, so the task can be dispatched again.
7. **Transport split, unchanged from 0.6.1.** Claim and renew use NATS request and
   reply. Results use JetStream.

Nothing in a worker pod calls the Controller over HTTP, in either mode.

## Local interface

The five calls below are decided as a set. Paths and field names are a proposal and may
change when the contract is written.

| Call | The worker uses it to | The sidecar does |
|---|---|---|
| `GET /v1/health` | Read the sidecar's state (active, paused, draining) and whether NATS is connected | Keeps the connection, registers, follows the Controller's desired state |
| `POST /v1/tasks/next` | Long-poll for the next task. Receives input, deadline and a local token | Pulls dispatch from NATS, claims with the Controller, holds the lease and epoch |
| `POST /v1/tasks/{id}/heartbeat` | Report liveness and optional progress. The reply says whether the task was cancelled | Renews the lease. Stops renewing when heartbeats stop |
| `POST /v1/tasks/{id}/complete` | Hand over the output | Stores it durably, publishes to NATS, answers success only after acknowledgement, resends after a disconnect |
| `POST /v1/tasks/{id}/fail` | Report failure and whether it is retryable | Same as complete |

The worker holds only the local token. The lease, the epoch and the NATS credentials stay
in the sidecar. The sidecar renews every 20 seconds while the worker is alive, and
returns a task from `next` only after the Controller accepted the claim.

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

## Consequences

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
