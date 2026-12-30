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

## Decision

1. **One Runtime, two packagings.** The Runtime is one body of code. It runs as a sidecar
   for any language, or embedded in the Go SDK. Both speak the same NATS protocol to the
   Controller. There is no separate protocol for a direct connection.
2. **Embedded mode becomes allowed.** This replaces "Reserved, reject" in the execution
   plane's mode table. The embedded Runtime carries the same fencing, lease, desired
   state and observation obligations as the sidecar.
3. **One path per pod.** In a pod that has a sidecar, the worker container receives no
   NATS credentials.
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
in the sidecar.

## Control through the sidecar

The Controller's desired state and the Runtime's observation report are those of 0.6.1.
They work without help from the worker because the sidecar owns pulling, claiming,
renewing and publishing.

| Controller request | Sidecar action |
|---|---|
| Stop dispatch | Stops pulling. `next` returns nothing. Work in progress may finish |
| Resume | Pulls again |
| Drain | Stops pulling, waits for work in progress, cancels at the cutoff |
| Read status | Reports state, tasks in progress, capacity, last worker heartbeat and version on a schedule |
| Change concurrency | Limits how many tasks it hands out at once |
| Cancel a task | Stops renewing, discards a late result, tells the worker on its next heartbeat |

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

- A machine-readable contract for the local REST interface.
- An edition descriptor, acceptance vectors or verifier support for the revision.
- A revised mode table, admission rule and credential rule as contract files.
- Any code. On `main` there is no sidecar and no embedded Runtime, and the SDK calls the
  control plane over HTTP to claim and renew. See
  [implementation status](../../docs/implementation-status.md).
