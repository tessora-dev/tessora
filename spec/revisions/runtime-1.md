# Runtime revision 1

**Status: draft for owner review.** Decided in principle by the owner on
2026-12-30. This document amends the worker boundary of the v0.6.1
specification (ADR 042, `execution-plane.md` and the "Local worker SDK
contract" of `runtime-wire.md`). The v0.6.1 snapshot itself is not edited.
Nothing here is implemented yet. See item 2 of
[the work list](../../design/worklist.md).

## What changes from v0.6.1

| Subject | v0.6.1 | This revision |
|---|---|---|
| Direction of the local call | The Runtime calls the worker, which serves Health, Invoke, Inspect and Cancel | The worker calls the Runtime. The worker needs only an HTTP client |
| Embedded mode | Reserved, reject | Allowed for the Go SDK, which links the same Runtime code |
| Invoke contract | Required | Deferred. It may return later as a second local profile |
| Local transport | Private Unix socket | Loopback with a mounted token file by default. A Unix socket is supported |

Everything else in ADR 042 stands. NATS is the only path between a worker Pod
and the control plane. The control plane keeps authority: a message never
proves ownership, and every grant is fenced by epoch.

## Two packagings, one protocol

1. **Sidecar.** The Runtime runs as its own container in the worker Pod. The
   worker container speaks the local REST contract below. It receives no NATS
   credentials and has no route to the control API.
2. **Embedded.** The Go SDK links the Runtime as a library in the worker
   process. There is no local REST hop.

Both speak the same NATS protocol to the Controller, using the operations of
`contracts/nats-operations.json` unchanged. Claim and renew use request-reply.
Dispatch and results use JetStream. A Pod uses one packaging, never both.

## Local REST contract (sidecar)

Every request carries the token from the mounted token file. Bodies are JSON.

| Call | Request | Response |
|---|---|---|
| `GET /v1/health` | none | Runtime state (`active`, `paused`, `draining`, `disabled`) and whether the control plane is reachable |
| `POST /v1/tasks/next` | optional wait, at most 30 seconds | `200` with task ID, capability, input, deadline and a local task token, or `204` when there is no work or the Runtime is not active |
| `POST /v1/tasks/{id}/heartbeat` | task token, optional progress | whether the task was cancelled, and the current deadline |
| `POST /v1/tasks/{id}/complete` | task token, output | `200` only after the result is durably stored locally and acknowledged by JetStream |
| `POST /v1/tasks/{id}/fail` | task token, code, whether a retry may help | as for complete |

The task token is local. The grant, attempt, epoch and all broker credentials
stay inside the Runtime. Repeating complete or fail with the same token and
body returns the first answer. A different body under the same token is
rejected. A call with an unknown, expired or cancelled token returns `409`.

## What the Runtime does for the worker

- Registers, synchronizes the desired state and reports the observed state.
- Pulls dispatches, claims them, and returns a task from `next` only after an
  accepted claim.
- Renews every 20 seconds while the worker is alive. It stops renewing when
  the worker has sent no heartbeat for 15 seconds, so the task is redelivered.
- Stores a result before reporting success and republishes it under the same
  message ID after a reconnect.

## Control without the worker's cooperation

| Desired state | Runtime | Controller |
|---|---|---|
| Paused | Stops pulling. `next` returns `204`. Running tasks may finish | Refuses new claims from the session |
| Draining | As paused, and cancels unfinished tasks at the cutoff | Refuses new claims, closes the session afterwards |
| Disabled | Stops, cancels and discards credentials | Fences live grants |
| Lower concurrency | Limits tasks handed out at once | Enforces the cap on claims |
| Cancel one task | Stops renewing, drops a late result, reports cancellation on the next heartbeat | Fences the epoch |

The Controller enforces each control itself as well. The Runtime is an
enforcement and observation point, not the only safeguard. The Runtime cannot
stop worker code that ignores a cancellation. It can only keep that code's
result from being accepted. Stopping the process is left to the supervisor.

## Not decided here

Exact field names and schemas, the Python SDK's packaging, resource overhead of
the sidecar, and whether the deferred Invoke profile returns.
