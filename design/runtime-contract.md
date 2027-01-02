# Worker Runtime contract · draft 1

**Draft, 31 December 2026. Partly implemented.** This is the contract that
[ADR 005](release-gates/ADR-005-worker-runtime-modes.md) left to be written. It covers
the local REST interface between a worker and the Runtime, and the NATS protocol
between the Runtime and the Controller. It belongs to the running `wf/v1` line. The
owner's decisions on it are listed [at the end](#owner-decisions). Everything else is
the reading this draft chose, and it can be changed.

Implemented so far:

- The Controller's side of the [Runtime protocol](#runtime-protocol-over-nats), in
  [`internal/runtime`](../internal/runtime/wire.go), [`internal/transport/runtime.go`](../internal/transport/runtime.go)
  and [`internal/store/runtime.go`](../internal/store/runtime.go).
- The Runtime ([`runtime.go`](../internal/runtime/runtime.go)), its
  [local REST interface](#local-rest-interface) ([`local.go`](../internal/runtime/local.go))
  and the sidecar binary [`cmd/runtime`](../cmd/runtime/main.go), with the image target
  `runtime`.
- [Embedded mode](#embedded-mode) in the Go SDK ([`worker.go`](../sdk/go/worker.go)).
- The listener in both Controller binaries: `cmd/server`, and the `api` role of
  `cmd/control`. A host answers only while it is ready.
- The [operator route](#controlling-a-runtime) on the operator listener of
  `cmd/control` ([`runtimes.go`](../internal/store/runtimes.go)), and the setting
  `TESSORA_SIDECAR_ONLY_POOLS` in both Controller binaries.
- [Pool limits](#pool-limits): the lease, the task time and the slots of a pool, from
  the setting `TESSORA_POOL_LIMITS` in both Controller binaries
  ([`pools.go`](../internal/store/pools.go)).

- The [relay for agent workers](#agent-workers) ([`agent.go`](../internal/runtime/agent.go)),
  which the Python SDK calls, as [owner decision 4](#owner-decisions) says.

The control API has no route for a worker.
[ADR 007](release-gates/ADR-007-worker-http-retired.md) retired the four that it
had. Not built yet: no deployment runs a sidecar.

The machine-readable form of the local interface is
[`contracts/runtime-local.openapi.json`](../contracts/runtime-local.openapi.json). The
NATS envelope is defined by the tables below and by [`wire.go`](../internal/runtime/wire.go), which rejects unknown properties. Each pull request
of phase 2 updates this document, and [implementation status](../docs/implementation-status.md)
says which parts run.

## Terms

| Term | Meaning |
|---|---|
| Runtime | One body of code. It pulls dispatches, claims, renews, stores and publishes results, follows the Controller's desired state and reports what it observes |
| Sidecar | The Runtime as its own container in the worker pod, `cmd/runtime`. The worker reaches it over local REST |
| Embedded | The same Runtime code linked into the Go SDK. No local REST. The same NATS protocol |
| Worker | The application code that does the work |
| Controller | The control plane: `cmd/control`, and `cmd/server` in the lab |
| Pool | The worker pool of the `wf/v1` line: `echo`, `length`, or one pool for each task of the configured Domain Pack |

## Identity and addressing

A Runtime is addressed by five tokens. Each is one NATS subject token.

| Token | Value | Pattern |
|---|---|---|
| `tenant`, `namespace` | The cell | `^[a-z0-9][a-z0-9_-]{0,95}$`, which holds every tenant the `wf/v1` line accepts today |
| `worker` | The pool name. On the `wf/v1` line a worker identity is its pool: the broker user and certificate role are `worker-<pool>` | `^[a-z][a-z0-9_-]{0,95}$` |
| `instance` | One Runtime process. In Kubernetes the pod name, with every character outside `a-z0-9_-` replaced by `-` | `^[a-z0-9][a-z0-9_-]{0,62}$` |
| `session` | Issued by the Controller at registration. A restarted Runtime gets a new one. The literal `boot` is reserved for registration | `^[a-z][a-z0-9]{0,62}$`, never `boot` |

`P` below is `ts.v1.{tenant}.{namespace}`, as in the 0.6.1
[topology](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json).

| Subject | Transport | Use |
|---|---|---|
| `P.runtime.{worker}.{instance}.{sessionOrBoot}.rpc.{operation}` | Core request | Runtime to Controller. The Controller listens in one queue group |
| `P.runtime.{worker}.{instance}.{sessionOrBoot}.reply.{requestId}` | Core | The reply to exactly one request. The Controller answers on this subject and on no other, whatever reply subject the message names |
| `P.runtime.{worker}.desired` | Core | A hint that the desired state of the pool changed. It carries a generation number and no authority. Losing it is harmless |
| `cmd.v1.{tenant}.{pool}.pure`, stream `WORK` | JetStream | Dispatch, unchanged |
| `evt.v1.{tenant}.{pool}.result`, stream `RESULTS` | JetStream | Results, unchanged |

Broker permissions carry the identity. The user of role `worker-<pool>` may publish
only `P.runtime.<pool>.*.*.rpc.*` and subscribe only `P.runtime.<pool>.*.*.reply.*` and
`P.runtime.<pool>.desired`, next to the dispatch and result permissions it has today.
Only the Controller may publish on the reply and desired subjects. The Controller takes
the caller's pool from the subject and never from the message body. This is the rule
the result subject already follows.

Every Runtime of a pool has the same broker identity, as every worker of a pool has
today. The broker therefore separates pools and not the instances of one pool: an
instance could subscribe to the reply subject of another. The Controller's own rules
below bind a session to its instance and a renewal to the session that claimed, but
they cannot stop a process that holds the pool's credentials from reading. An identity
for each instance needs the signed manifests that this contract leaves out.

## Runtime protocol over NATS

Version `1` of the Runtime protocol of the `wf/v1` line. It takes its addressing,
operation names, envelope fields and desired and observed states from protocol 1.3 of
the 0.6.1 [Runtime wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md).
[What differs from 0.6.1](#what-differs-from-061) lists what it leaves out.

### Request and reply

A request is one UTF-8 JSON object of at most 64 KiB. Unknown properties are rejected.
A reply is as small, except the reply to `input`, which carries up to 256 KiB of an
object and is at most 384 KiB.

| Field | Meaning |
|---|---|
| `protocol` | `1` |
| `requestId` | Idempotency key of the operation, `^[a-z][a-z0-9]{0,62}$`. A retry repeats it |
| `tenant`, `namespace`, `worker`, `instance`, `session` | Must equal the tokens of the subject. `session` is `null` for `register` |
| `operation` | Must equal the last subject token |
| `issuedAt`, `expires` | RFC 3339 UTC. `0 < expires − issuedAt ≤ 15 s`. The Controller allows two seconds of clock difference and rejects an expired request with `408` |
| `traceparent` | Optional W3C trace context |
| `path` | Object of string parameters, exactly those the operation lists |
| `body` | Object, the operation's request |

A reply is one JSON object.

| Field | Meaning |
|---|---|
| `requestId` | Echo |
| `requestDigest` | `sha256:` over the RFC 8785 canonical form of the request. The Runtime rejects a reply whose digest differs |
| `status` | `200`, or an error status |
| `body` | The operation's response, or `{"code": …, "message": …}` for an error |
| `serverTime` | The Controller's time, RFC 3339 UTC |

The Runtime waits at most two seconds for a reply. No reply means the outcome is
unknown. It retries with the same `requestId` and body and fresh `issuedAt` and
`expires`, within the lease. The Controller answers a repeated `requestId` with the
first disposition, and answers the same `requestId` with a different body with
`409 KEY_REUSED`. A `503` does not prove that nothing was committed.

| Status | Code | Meaning |
|---|---|---|
| 403 | `ACCESS_DENIED` | The pool is unknown, or the session does not belong to this pool and instance |
| 404 | `HIDDEN_RESOURCE` | The task is not visible to this pool |
| 408 | `REQUEST_EXPIRED`, `REQUEST_NOT_YET_VALID` | Outside the time window |
| 409 | `STALE_LEASE` | The dispatch, attempt or epoch is no longer current |
| 409 | `KEY_REUSED` | Same `requestId`, different content |
| 409 | `RUNTIME_PAUSED` | The pool or the instance is not `ACTIVE`, or the session is draining. Claim only. Nothing was recorded, so the same `requestId` may be sent again |
| 409 | `RUNTIME_UNOBSERVED` | The session has been silent for more than 45 seconds. Claim only. `sync`, then send the request again |
| 409 | `RUNTIME_FULL` | The session already holds as many tasks as its `slots`. Claim only |
| 409 | `RUNTIME_DISABLED` | The pool or the instance is `DISABLED`. Claim and renew. `sync` and `observe` still answer, so the Runtime learns when it ends |
| 409 | `SESSION_CLOSED` | The session is unknown, replaced or drained past its cutoff. Register again |
| 409 | `SIDECAR_ONLY` | The pool accepts sidecar sessions only. Register only |
| 422 | `INVALID_SCHEMA` | The envelope or body is malformed |
| 503 | `UNAVAILABLE` | Try again with the same `requestId` |

### Operations

| Operation | Session | `path` | Request `body` | Response `body` |
|---|---|---|---|---|
| `register` | `boot` | none | `mode` (`sidecar` or `embedded`), `version`, `slots` | `session`, `desired`, `observeSeconds` (15), `leaseSeconds` (the pool's lease, 60 unless set), `renewSeconds` (a third of the lease, 20 unless set) |
| `sync` | current | none | empty | `desired` |
| `observe` | current | none | `sequence`, `state`, `slots`, `tasks`, `workerHeartbeatAt`, `observedAt`, `version` | `desired` |
| `claim` | current | `task` | `dispatch` | `attemptId`, `epoch`, `expiresAt`, `deadline` |
| `renew` | current | `task` | `attemptId`, `epoch` | `expiresAt` |
| `input` | current | `task`, `port` | `attemptId`, `epoch`, `offset` | `size`, `offset`, `data` |
| `drain` | current | none | `reason` | `cutoff` |

`desired` is `{"state", "generation", "slots"}`. `state` is `ACTIVE`, `PAUSED`,
`DRAINING` or `DISABLED`. It is the stricter of the pool's state and the instance's
state. `slots` is the most tasks this session may hold at once.

`observe` reports `state` as `STARTING`, `READY`, `PAUSED`, `DRAINING` or `STOPPED`,
and one entry in `tasks` for each task in hand: `task`, `attemptId`, `epoch`,
`claimedAt`, and `heartbeatAt` when the worker has sent a heartbeat. `sequence` rises
by one with each report, and the Controller ignores a report that is not newer than
the last one.

Rules the Controller enforces on its own side, whatever the Runtime does:

- **Register.** The pool must exist in the cell. A pool set to sidecar only refuses
  `mode: embedded`. Registering an instance closes every older session of the same
  instance. A closed session never opens again.
- **Claim.** The session must be open, its last `register`, `sync` or `observe` at most
  45 seconds old, the pool and the instance `ACTIVE`, and the session below its
  `slots`. Then the existing claim rules of the `wf/v1` line apply unchanged: the
  dispatch must be current, the task queued, the run running. The reply is the
  existing lease. `deadline` is the time at which the Runtime stops renewing a task
  that sends no heartbeat. It is the claim time plus the pool's task time, which is 45
  seconds unless the deployment sets another. See [pool limits](#pool-limits). The task
  time may be longer than one lease: the Runtime renews until the deadline.
- **Takeover.** A Runtime instance that restarts gets a new session, and its earlier
  session is closed. When the broker delivers a dispatch again that the earlier
  session had claimed, the new session's claim is answered with that attempt: the
  same attempt ID and epoch, and a new term of the pool's lease. The hold moves to the
  new session, which renews it from then on and counts it against its slots. This
  needs the same pool and instance, a session that is closed, the same dispatch, and a
  lease that has not ended. Otherwise the claim is `409 STALE_LEASE` as before, and the
  kernel dispatches the task again when the lease ends. Migration 038 lets the
  Controller's database role move a hold.
- **Full.** A task counts against the session's `slots` until the kernel has taken its
  result from the broker, which is a moment after the worker finished. A Runtime with
  one slot and work waiting therefore meets `409 RUNTIME_FULL` on most claims. It keeps
  the dispatch and asks again after 2 milliseconds, then 4, and so on while the wait is
  shorter than its tick of 500 milliseconds: eight more tries in about half a second. Only
  then does it give the dispatch back to the broker. The Controller counts the tasks in
  hand from the pool's running tasks, so the cost of a claim does not grow with the
  number of tasks that a session has finished. A task that has no result counts until
  its lease ends, whatever the Runtime does. An embedded worker that gives a task up,
  at the end of the task's time for one, sends no message about it. A Runtime whose
  renewal is refused, because the pool is `DISABLED` or the run is paused, lets the
  task go at once. In both cases the Controller counts the task until the lease that
  it granted ends. The Runtime counts it as long and claims nothing in its place (work
  item 41): a claim in that time would be refused as full until the dispatch had been
  delivered ten times, after which the broker hands it out no more. A refusal does not
  say whether the lease is over, so the Runtime also waits where the Controller has
  closed the attempt, as for a run that was cancelled: that slot is empty until the
  lease would have ended.
- **Renew.** Allowed while the session is open, also when it is `PAUSED` or `DRAINING`.
  Refused once the session is closed, or while the pool or instance is `DISABLED`. Only the
  session that claimed an attempt renews it. Another session gets `409 STALE_LEASE`.
  The attempt and epoch checks are unchanged.
- **Drain.** The session becomes `DRAINING` with a cutoff 60 seconds later. After the
  cutoff the session is closed, renewals are refused, and what is still in hand is
  dispatched again when its lease ends.
- **Results** are accepted by attempt, epoch and lease, as today, and not by session.
  A result that a restarted sidecar sends for its previous session is accepted while
  that attempt's lease is still valid.
- **Pause** set by an operator on a pool also refuses a claim that names no session.
  No route makes such a claim since ADR 007. The store keeps the rule for an attempt
  that was claimed before that change, and `DISABLED` refuses its renewals too.
- **Order.** A change of desired state waits for every claim that read the earlier
  state, and a claim that arrives during the change waits for it. Once a pause is
  recorded, no claim that saw `ACTIVE` can still commit.
- **Input objects.** A task's input holds, for a port that takes an object, only the
  descriptor `{"id", "media", "size", "sha256"}`. `input` reads the bytes. The
  Controller resolves `port` for the attempt that the session holds, so a request names
  no object and no storage. `data` is base64 of at most 256 KiB that start at `offset`,
  and `size` is the whole object, at most 1 MiB. The Runtime asks again from where the
  last piece ended, and hands the object over only when it has the size and the SHA-256
  of the descriptor in the dispatch. Every piece is a read of its own: the Controller
  checks the session, the lease, the grant and the stored digest again, and records it
  in the audit log. An `offset` outside the object gets `422` and is not recorded.
  Another session of the same pool gets `409 STALE_LEASE`, a port that takes no object
  `403`, and a task of another pool `404`. A paused pool still reads, as it still
  renews. A disabled pool does not. A read changes nothing, so a repeat is a new
  request with a new `requestId`.
- **Malformed requests.** A request whose `requestId` cannot be read, or which is over
  the size limit, gets no answer, because the reply subject is computed from that ID.

The Runtime renews at the period that `register` returned, which is every 20 seconds
unless the pool sets another lease. It reports every 15 seconds, and syncs after a
reconnect and after a desired-state hint.

### What differs from 0.6.1

Protocol 1.3 was specified for the specification line, which has signed Runtime
manifests, a registry and its own database schema. The `wf/v1` line has none of them.
This contract takes what the running line can enforce today.

| Subject | 0.6.1 protocol 1.3 | This contract |
|---|---|---|
| Subject templates for RPC, reply and desired hint | As above | Same |
| Request authentication | Broker identity and a detached JWS over the envelope, with a key bound to worker, instance and manifest | Broker identity and subject permissions only. The envelope is not signed |
| Task grant | A signed grant carried in every task operation | The `wf/v1` lease: attempt ID and epoch |
| Runtime manifest and registry | Required before registration | None. A pool exists because the deployment configuration or the Domain Pack names it |
| Dispatch and result subjects and message shapes | `P.work.{pool}.{class}`, `P.result.{worker}.{instance}.{session}`, signed result | The existing `cmd.v1` and `evt.v1` subjects and unsigned `message.schema.json` |
| Cancellation | JetStream command per session, `cancel_ack` | The Runtime learns of a cancelled or fenced task when a renewal is refused |
| Operations | 16 | 6: `register`, `sync`, `observe`, `claim`, `renew`, `drain`. `advertise` is folded into `observe`. `complete` stays a JetStream result. The rest are not built |
| Adapter call journal | `call_read`, `call_update` | Not built |
| Local interface | Runtime calls the worker | The worker calls the Runtime, by ADR 005 |

## Local REST interface

Only the sidecar serves it. The worker is the client and needs no server.

### Connection

- Default listener `127.0.0.1:7410`. A Unix socket is selected with
  `--listen unix:/path/runtime.sock`. The sidecar refuses to start on an address that
  is not loopback: the interface is for the containers of one pod. At a Unix socket
  path it replaces a socket that refuses a connection, as one that an earlier start
  left does. It refuses to start when the path holds anything else, a socket that
  answers or that it cannot try included. It opens the probe listener first, so a
  start that is refused for the probe address or port changes nothing at the path.
- Every request carries `Authorization: Bearer <token>`. The token is the content of a
  file that both containers mount, by default `/var/run/tessora/token`, without the
  white space around it. The file holds at most 4096 bytes and the token at least 16.
  The sidecar creates the file with a random token when it does not exist, and puts a
  new file in the place of an empty plain file. It leaves anything else at the path
  as it is. It reads the file at every request, so a rotation needs no restart. A
  wrong or missing token gets `401`, and so does every request while the path does
  not lead to a plain file with such a token.
- Requests and responses are JSON. A request body may be empty where every field is
  optional. A body over 64 KiB gets `413`.
- The worker holds this token and nothing else. Lease, epoch, attempt ID and broker
  credentials never leave the sidecar.

### Calls

| Call | Required | Request | Success |
|---|---|---|---|
| `POST /v1/tasks/next` | Yes | `{"waitSeconds": 30}`, optional, 0 to 30 | `200` with a task, or `204` |
| `POST /v1/tasks/{id}/complete` | Yes | `{"output": {…}}` | `200`, or `202` |
| `POST /v1/tasks/{id}/fail` | No | `{"retryable": false, "message": "…"}` | `200`, or `202` |
| `POST /v1/tasks/{id}/heartbeat` | No | `{"progress": …}`, optional | `200` `{"cancelled": false}` |
| `GET /v1/tasks/{id}/inputs/{port}` | No | | `200` with the bytes |
| `GET /v1/health` | No | | `200` |
| `GET /v1/metadata` | No | | `200` |
| `POST /v1/drain` | No | | `202` |

**`next`** is a long poll. It answers `204` when no task arrived within `waitSeconds`,
and at once when the Runtime does not hand out work. The header `Tessora-Runtime-State`
on a `204` says why: `active` (nothing arrived), `paused`, `draining`, `disabled`,
`disconnected` (no connection to NATS), `unreachable` (a claim got no answer from a
Controller, or `503`; this ends with the next successful `sync`) or `starting` (not
registered yet). The sidecar
claims a dispatch only when a `next` call is waiting for it, and answers only after
the Controller accepted the claim. One `next` call is served at a time, and a second
one waits its turn. A task:

```json
{
  "id": "k7c2r0p3v9m4x1q8",
  "input": {"text": "Tessora"},
  "deadline": "2026-12-31T08:00:45Z",
  "context": {
    "executionId": "…",
    "taskId": "…",
    "attempt": 1,
    "capability": "text.length@1.0.0",
    "traceparent": "00-…"
  }
}
```

`id` is a local handle. It is valid on this sidecar, for this attempt, and it is the
`{id}` of the other calls. The response also carries it in the header
`Tessora-Task-Id`, so that a shell worker can read it without a JSON parser. `deadline`
is when the sidecar stops renewing if the worker sends no heartbeat. `context` is
read-only information. See [owner decision 1](#owner-decisions).

**`complete`** hands over the output. The sidecar writes the result to its scratch
volume, publishes it to JetStream, and answers `200 {"delivered": true}` once the
broker acknowledged it. When the broker does not acknowledge within 10 seconds it
answers `202 {"delivered": false}`: the result is stored and the sidecar keeps sending
it, also after a restart. While it is stored the sidecar renews the task's lease, so
that the result still counts when the broker takes it, and stops at the task's
`deadline`, whether the worker sent heartbeats or not: the lease then ends one lease
after the last renewal, and the kernel dispatches the task again. Each renewal is
written to the stored result, so a sidecar that restarts sends it for as long as the
lease was renewed (work item 42). Either answer means the worker may go on. An output that
makes the result larger than 64 KiB gets `413`. Delivered means the broker has the
result. The kernel still applies its own checks, so a result whose lease has ended is
dropped there, as today.

**`fail`** reports a failure, and is stored and sent like a result. `retryable` goes
to the Controller in the result, which carries `"retryable": true` and is otherwise a
`failure` result as before. The Controller then queues the task again after a wait,
while the task has attempts left: see [failure and retry](#failure-and-retry). Without
`retryable`, which is the default, the failure is permanent and opens an incident at
once. Do not call a failure retryable after a write to an outside system whose outcome
is not known. `message` goes no further: a `wf/v1` result has no field for it, and the
sidecar does not log it, because it may quote the payload. A `message` over 1024 bytes
gets `400`. A repeat of the call must say the same about `retryable`, or it is
`409 KEY_REUSED`.

**`heartbeat`** is optional. A worker that never sends one for a task is renewed until
`deadline`. Once a worker has sent one, the sidecar stops renewing that task after 15
seconds without another. The reply `{"cancelled": true, "reason": …}` tells the worker
to stop. `reason` is `lease_lost` when the lease ended or the `id` is unknown, and
`deadline` when the sidecar stopped renewing. `progress` is accepted and not kept.

**`inputs`** reads the object that an input port refers to. The task's `input` has the
descriptor of the object at that port, with its `size` and `sha256`, and not the bytes.
The answer is `application/octet-stream`, at most 1 MiB, and is the object of that
descriptor or an error: the sidecar has checked size and digest. `404 NO_OBJECT` means
that the port is not an input of this task that refers to an object. `409 TASK_LOST`
means that the sidecar does not hold the task, or the lease is gone. `503` means that
the Controller did not answer or refused, and the worker may ask again.

**Without a connection.** A sidecar that loses NATS hands out no work and reports
`disconnected`. It keeps what it holds: `heartbeat` still answers from the sidecar's own
clock, and `complete` stores the result and answers `202`. When the connection returns
within the lease, the stored result is sent and counts. When it returns later, the
Controller has given the task to a new attempt, the late result is dropped by the
kernel, and the work is done again. The sidecar judges a lease by the time at which it
first sent the request that was granted, so its view never outlasts the Controller's.
The first send counts, and not the one whose reply arrived, because the Controller
answers a repeated request with the lease it granted the first time. This holds for a
claim that is repeated after the broker delivered its dispatch again. Once that time
is over the sidecar answers `409 TASK_LOST` and stores nothing. A grant that arrives
when its lease is already over by that count is not handed to the worker at all, also
where the pool's task time is longer than its lease.

**In another cluster.** The same holds for a Runtime whose own NATS server stays up
while the link to the Controller's cluster is cut, which is form C of
[ADR 006](release-gates/ADR-006-multi-site-deployment.md). The Runtime stays
`connected`, the result waits in the spool because the stream does not acknowledge it,
and the two outcomes above follow from the lease in the same way. This is tested with a
site that joins the Controller's cluster as a leaf node. A leaf connection does not
carry the plain JetStream API, so such a Runtime must ask for the streams under the
JetStream domain of the Controller's cluster. No binary has a setting for that domain
yet.

**Repeating a call.** `complete` or `fail` with the same `id` and the same body returns
the first answer. A different body under the same `id` gets `409 KEY_REUSED`. An `id`
that is unknown, expired or cancelled gets `409 TASK_LOST` on `complete` and `fail`.

**`health`** answers `200` whenever the sidecar process serves requests:

```json
{"live": true, "broker": "connected", "registered": true, "state": "active"}
```

`broker` is `connected` or `disconnected`. The two facts of ADR 005 decision 14 are two
fields of one call.

**`metadata`** reports the pool, the state the Controller asks for and the tasks in
hand:

```json
{
  "tenant": "northwind", "namespace": "pilot", "pool": "length",
  "instance": "length-7d9f-abcde", "session": "s4k2…", "mode": "sidecar",
  "version": "0.49.0",
  "desired": {"state": "ACTIVE", "generation": 3, "slots": 1},
  "tasks": [{"id": "k7c2…", "taskId": "…", "executionId": "…", "attempt": 1,
             "claimedAt": "…", "deadline": "…", "heartbeatAt": null}]
}
```

**`drain`** starts the shutdown drain of ADR 005 decision 15. The sidecar stops handing
out tasks, tells the Controller, keeps accepting `complete`, `fail` and `heartbeat`
for the drain time, and exits when the time is up or no task is left. The drain time
is `--drain-seconds`, default 30, at most 60.

### Errors

An error is `{"code": "…", "message": "…"}`.

| Status | Code | When |
|---|---|---|
| 400 | `INVALID_REQUEST` | Malformed JSON or an unknown field |
| 401 | `UNAUTHENTICATED` | Missing or wrong token |
| 404 | `NO_OBJECT` | `inputs`: the port refers to no object |
| 409 | `TASK_LOST` | The `id` is unknown, expired or cancelled |
| 409 | `KEY_REUSED` | A repeated `complete` or `fail` with another body |
| 413 | `LIMIT_EXCEEDED` | Request or result over 64 KiB |
| 503 | `UNAVAILABLE` | The scratch volume cannot be written. Nothing was stored. For `inputs`: the object could not be read |

### The smallest worker

```sh
token=$(cat /var/run/tessora/token)
api=http://127.0.0.1:7410/v1/tasks
while :; do
  id=$(curl -s -X POST -H "Authorization: Bearer $token" -D - -o /tmp/task "$api/next" |
       tr -d '\r' | sed -n 's/^[Tt]essora-[Tt]ask-[Ii]d: //p')
  [ -n "$id" ] || continue
  # Do the work on /tmp/task, write the output object to /tmp/out.
  curl -s -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
       --data-binary @/tmp/out "$api/$id/complete"
done
```

`/tmp/out` holds `{"output": {…}}`.

## In Kubernetes

- The sidecar is a native sidecar container: an init container with
  `restartPolicy: Always`. It starts before the worker and restarts on its own.
- **Probes.** Kubernetes cannot read the token file. The sidecar binary therefore has
  two commands, as `cmd/control` has: `runtime live` succeeds when the process serves
  requests, and `runtime ready` succeeds when it is registered and connected to NATS.
  They are `exec` probes. They call a second loopback listener, `127.0.0.1:7411`, that
  serves only these two answers and needs no token. The sidecar's startup probe is
  `runtime ready`, so the worker container starts after registration.
- **Scratch volume.** An `emptyDir` on disk, mounted only into the sidecar, holds
  results that are stored and not yet acknowledged. It survives a restart of the
  sidecar container and is lost with the pod.
- **Token volume.** An `emptyDir` in memory, mounted into the sidecar and the worker.
- **Credentials.** The identity Secret of role `worker-<pool>` is mounted into the
  sidecar only. The worker container mounts no Tessora identity.
- **Network.** A worker pod reaches the broker and nothing of the Controller. In
  [`deploy/kubernetes`](../deploy/kubernetes/workloads.yaml) the worker Deployments do
  not carry the label `api-client: allowed`, so the network policy does not admit them
  to the API on port 8443, and `tests/kubernetes.py` fails when one does. The Go SDK's
  `Worker` has no setting for an address or a session of the control API.
- **Shutdown.** Kubernetes signals a native sidecar only after the worker container
  has exited. The sidecar learns of the shutdown in one of three ways: the worker, or
  a `preStop` hook in the worker container, calls `POST /v1/drain`. Or an operator
  drains the instance through the Controller before deleting the pod. Or the sidecar
  receives `SIGTERM` itself, which is what happens in Compose and when it is not a
  native sidecar. The sidecar does not watch the Kubernetes API. Set
  `terminationGracePeriodSeconds` to at least 90.

## Failure and retry

Work item 3. The Controller decides this alone, when the kernel takes a result. No
Runtime or worker keeps a count.

- A task gets at most three claims without an operator: the first and two more. A
  claim that ends with a lost lease and a claim that ends with a retryable failure
  count alike. `context.attempt` of `next` is the number of the claim.
- After a retryable failure of claim 1 or 2 the task is queued again under a new
  dispatch, which the relay publishes after a wait of 1 second, then 2. The rule is
  `min(60, 2^(attempt-1))` seconds with no random part, as in the hardening chapter
  of the specification, so it is already defined for a larger allowance. The wait is
  the due time of the dispatch's row in the outbox, so it survives a restart of every
  process. The history gets `TASK_RETRY_SCHEDULED` with `taskId`, `epoch`,
  `delaySeconds` and `dueAt`, then `TASK_QUEUED`.
- A retryable failure of claim 3 is the task's failure. It opens the same
  `TASK_FAILED` incident as a permanent failure, so that an operator's retry and a
  workflow's compensation treat both alike.
- A permanent failure opens `TASK_FAILED` at once, on any claim. A result with the
  status `unknown` opens `UNKNOWN_OUTCOME` and is never retried.
- A lost lease is queued again at once, as before, up to the same three claims, and
  then opens `ATTEMPTS_EXHAUSTED`. Its wait was the rest of the lease.
- While its wait lasts the task is queued. A pause, a cancellation or an upgrade
  treats it as any queued task, and resuming a paused run dispatches it without the
  rest of the wait.

In the Go SDK a handler marks an error with `sdk.Retryable(err)`. Any other error, a
panic and an output that does not fit the contract are permanent.

Differences from the specification, recorded in
[implementation status](../docs/implementation-status.md): the allowance is fixed at
three and not a signed `maxAttempts` of the step, there is no `RETRY_WAIT` state, and
a lost lease waits no second time.

## Pool limits

Work item 12. A deployment sets the limits of a pool in `TESSORA_POOL_LIMITS`, a JSON
object with one entry for each pool that departs from the defaults:

```json
{"echo": {"leaseSeconds": 120, "taskSeconds": 600, "slots": 8}}
```

| Field | Meaning | Range | Default |
|---|---|---|---|
| `leaseSeconds` | The length of a claim and of each renewal. A Runtime learns it at `register` and renews at a third of it | 15 to 3600 | 60 |
| `taskSeconds` | The task time: how long a Runtime keeps renewing a task whose worker sends no heartbeat. `deadline` in the claim reply and in `next` is the claim time plus this | 1 to 86400 | 45 |
| `slots` | How many tasks the pool's Runtimes are meant to hold at once, all together. The pool's work consumer hands out at most twice as many dispatches that no Runtime has claimed yet | 1 to 512 | 1 |

- Both Controller binaries read the setting at startup. A field is left out or is a
  whole number in its range. An unknown field, a value out of range, which includes
  zero and `null`, an entry that sets nothing, a pool or a field named twice and a
  name that is not a pool of the cell stop the start. Every role of a cell must read the same value, so a
  change is a restart of the whole cell.
- `slots` sizes the broker's consumer. The lab server applies it when it sets the
  broker up. In a deployed cell the broker's operator creates the consumers and the
  Controller changes none, so the operator gives the pool's consumer a
  `max_ack_pending` of twice the slots, as step 3 of the
  [deployment guide](../deploy/kubernetes/README.md) says. It is not a cap that the
  Controller enforces on the pool. What a pool runs at once is the sum of the slots of its Runtimes: the
  `-slots` flag of a sidecar, `sdk.Worker.Slots` of an embedded worker, lowered by an
  operator's [`slots` action](#controlling-a-runtime) where one is set. A Runtime
  acknowledges a dispatch as soon as its claim is granted, so the consumer's limit does
  not count tasks in hand.
- A task whose time is over is not renewed again. Its lease ends, and the kernel
  queues it again as a lost lease, within the [allowance](#failure-and-retry) of three
  claims. A worker that sends heartbeats is not bound by the task time: its task is
  renewed while the heartbeat is at most 15 seconds old.
- A Runtime from before this setting drops a claim whose task time is longer than
  one lease. Upgrade the workers of a pool before raising its task time above its lease.

What differs from the specification is in the
[implementation status](../docs/implementation-status.md): the specification fixes the
lease at 60 seconds, gives each step an attempt time of 10 minutes by default, and
bounds a worker set by a signed `slotsPerInstance` and `maxTotalConcurrency`.

## Controlling a Runtime

An operator changes the desired state of a pool, or of one instance of it. The
Controller stores the change with a new generation and the operator's identity,
publishes the hint, and enforces it on claims from that moment. The Runtime follows it
at its next sync, at most 15 seconds later.

| Operator request | Scope | Effect |
|---|---|---|
| `pause`, `resume` | Pool or instance | Claims refused or accepted. Work in hand finishes |
| `drain` | Instance | As `pause`, and the session closes 60 seconds later |
| `disable` | Pool or instance | Claims and renewals refused at once |
| `slots` | Pool | The most tasks one session may hold |
| `list` | Pool | Sessions with mode, desired and observed state, tasks in hand, last report. A session silent for more than 45 seconds is `unknown` |

The route is one command route on the operator listener,
`POST /v1/namespaces/{namespace}/registry/runtimes`, for a member with the role
`workflow-operator`, as recovery and incident review are. Every change is audited.
The lab server does not mount it.

The request is `{"action", "pool"}` with `instance`, `slots` and `reason` where the
table allows them, and an `Idempotency-Key` header. Its schema is
[`workflow-runtimes.schema.json`](../contracts/workflow-runtimes.schema.json). A change
answers `{"action", "pool", "instance", "desired"}`, where `desired` is the state,
generation and slot limit that now govern that pool or instance. A repeat with the same
key returns the first answer and stores nothing. The same key with another request is
`409 KEY_REUSED`. A pool that the cell does not have is `404`.

- `resume` sets `ACTIVE`. It lifts a pause, a disable and the mark of a drain on the
  row it names. A pool and each of its instances have their own row, and the stricter
  one governs, so resuming a pool does not resume an instance that was paused by name.
  An instance that was drained stays `DRAINING` under its name, for a later session
  too, until it is resumed.
- `slots` changes the pool's limit and leaves its state as it is.
- `list` answers `{"pool", "runtimes"}` with at most 1000 open sessions. Each has
  `instance`, `session`, `mode`, `version`, `desired`, `observed`, `inHand`,
  `registeredAt`, `seenAt`, `drainCutoff` while it drains, and `report`, the last report
  as the Runtime sent it. `inHand` is counted from the leases, not from the report.

A pool is set to sidecar only in the deployment configuration, with the key
`TESSORA_SIDECAR_ONLY_POOLS`. The Controller then refuses to register an embedded
session for it. This catches a misconfigured worker. It does not stop a party that
holds the pool's broker credentials, because both modes use the same credentials. In a
sidecar-only pool the operator mounts those credentials into sidecar containers only.

## Embedded mode

The Go SDK links the Runtime. `sdk.Worker` keeps its handler interface. Claim, renew,
registration, desired state and reports go through the Runtime over NATS, with the
same subjects, checks and limits as the sidecar. An embedded Runtime has as many slots
as `sdk.Worker.Slots`, one unless set, and the worker runs that many handlers at once.
A worker started through `sdk/go/cell`, and the lab worker, read the count from
`TESSORA_WORKER_SLOTS`, 1 to 64. It keeps a result in memory until the broker has it.

- **What the worker cannot serve.** A dispatch for another capability, or with an input
  that does not fit the capability's schema, is terminated at the broker and never
  claimed.
- **Readiness.** A worker is ready when its Runtime is connected, registered and not
  `unreachable`. It does not ask the control API.
- **A lost lease.** A handler's context ends at the task's deadline, and within a
  second of the Runtime losing the task's lease, which a long task time can leave
  hours before the deadline. The worker sends no result for that task.
- **A task given up.** A task whose handler is stopped at the deadline, or because
  the Controller refused a renewal, keeps its slot in the Runtime until its lease
  ends, as it does at the Controller. The worker pulls no task for that slot until
  then. With the defaults that is at most 15 seconds: the
  task time is 45 seconds and the lease 60. A pool whose lease is much longer than
  its task time waits up to one lease.
- **Stopping.** A worker that is told to stop pulls no more and waits for its tasks in
  hand. A task that outlasts the Pod's termination grace is cut off with the Pod and
  is dispatched again when its lease ends.
- **Names.** Tenant, namespace, pool and instance are subject tokens and must match the
  patterns under [Identity and addressing](#identity-and-addressing). A worker whose namespace has an upper-case
  letter does not start.
- **Input objects.** `ReadInput` ([`dataflow.go`](../sdk/go/dataflow.go)) reads through
  the Runtime's `input` operation. The SDK keeps the digests of the descriptors from
  before the task's code runs and checks what it gets against them. The Go SDK makes no
  HTTP call to the control API, and [`tests/architecture.json`](../tests/architecture.json)
  enforces that. `Worker` has no field for the API's address, a session or an HTTP
  client. `cmd/pack-worker` no longer reads `TESSORA_PACK_API` and does not refuse a
  deployment that still sets it.

**Broker permissions.** A pool's identity publishes
`ts.v1.{tenant}.{namespace}.runtime.{pool}.*.*.rpc.*` and subscribes to
`ts.v1.{tenant}.{namespace}.runtime.{pool}.*.*.reply.*` and
`ts.v1.{tenant}.{namespace}.runtime.{pool}.desired`. The Controller's `api` identity
subscribes to `ts.v1.{tenant}.{namespace}.runtime.*.*.*.rpc.*` and publishes
`….runtime.*.*.*.reply.*` and `….runtime.*.desired`.

**Which Controller answers.** Controllers share a queue group, and a Controller leaves
it while it is not ready, for example when its Pack reader is retired. A claim that
still reaches such a Controller gets `503`, and the Runtime that sent it stops pulling
until a `sync` succeeds.

## Agent workers

An agent worker of the lab takes a turn and reports its result with two commands. Its
sidecar forwards them to the Controller over NATS, so that the worker holds no broker
credential and calls nothing outside its pod. The sidecar is the same binary, started
with `-agent NAME` in place of `-pool`. In this mode it is a relay and nothing more.

| Operation | Session | `path` | Request `body` | Response `body` |
|---|---|---|---|---|
| `agent_claim` | `boot` | none | `manifest` | The turn: `id`, `stage`, `lease`, `manifest`, `callId`, `capability`, `input`. Or `{"idle": true}` when no turn waits |
| `agent_complete` | `boot` | none | `id`, `lease`, `output` | `state` |

- **Identity.** The agent is the `worker` token of the subject, which the broker lets
  only that agent's identity publish. The Controller answers only the names it was
  started with, and never a name that is also a pool. No field of a request selects
  the agent. The identity may publish
  `ts.v1.{tenant}.{namespace}.runtime.{agent}.*.boot.rpc.agent_claim` and
  `….rpc.agent_complete`, subscribe to `….boot.reply.*`, and nothing else: it reads
  no stream.
- **No session.** A relay does not register. The session token is always `boot`, and
  a request that names a session is refused. The Controller therefore cannot pause,
  drain or list an agent worker, and a relay has no slots, spool or renewal. The
  Controller's lease on the turn, 30 seconds, is the only authority, as it was on the
  HTTP route that ADR 007 retired.
- **Rules of a turn.** They are unchanged. The Controller pulls the agent queue on the
  worker's behalf, for at most one second, and applies the same claim and completion
  rules as the retired HTTP route did.
- **Local interface.** `POST /v1/agent/claim` and `POST /v1/agent/complete` on the
  sidecar's loopback listener, with the pod's bearer token and an `Idempotency-Key`
  header. The body and the answer are those of the operation. An error is
  `{"code", "message"}` with the Controller's status, or `503 UNAVAILABLE` when no
  answer came. `GET /v1/health` and the two probes exist as for a pool's sidecar. The
  relay is ready while it reaches the broker.
- **Repeating.** The request ID is derived from the `Idempotency-Key`, so the same key
  is the same command. The relay sends each command once and does not retry: a claim
  that is repeated after a lost answer would take a second turn. The worker may repeat
  `complete` under its key. The Python SDK does so after a `503` and after a failed
  connection, three tries in all, and it never repeats a claim.
- **Only the lab server.** `cmd/server` answers these operations for `agent1` and
  `agent2` when its agent service is on. `cmd/control` has no agent workers.

## Owner decisions

1. **Context in `next`.** Decided 31 December 2026: `next` always returns the read-only `context`
   object shown above, with the execution ID, task ID, attempt number, capability and
   trace context. `deadline` is a top-level field. Metadata that the workflow author
   defines is left out for now, because a `wf/v1` workflow has no place to declare
   it. Adding one changes the workflow contract and would be a separate work item. The
   alternatives are no `context` at all, as the ADR's smallest reading, or doing the
   workflow change in phase 2.
2. **Unsigned envelopes.** Decided 31 December 2026: phase 2 authenticates a Runtime by its broker
   identity and subject permissions, as the result path does today, and does not sign
   the envelope. Signing as in 0.6.1 needs a key for each Runtime instance and a trust
   store that binds it, which the `wf/v1` line does not have. The difference is
   recorded in implementation status.
3. **Removing the HTTP routes.** Decided 31 December 2026: a new major profile, and
   all four routes removed. `tasks/{id}/claim`, `tasks/{id}/renew`, `agent/claim` and
   `agent/complete` are in no composition of the control API and answer 404.
   [ADR 007](release-gates/ADR-007-worker-http-retired.md) has the decision, the new
   `legacy-supported-v4` profile, the steps for a worker that still calls them and
   the rule for an attempt that was claimed before the change.

4. **Agent workers.** Decided 31 December 2026: the sidecar only forwards an agent
   worker's two commands. An agent's relay has no Runtime session, so an operator's
   pause and drain do not reach an agent worker. The alternatives were to register an
   agent's Runtime, which needs a pool-like identity that an agent does not have, or
   to keep the two HTTP routes as an exception until agents are rebuilt as a Pack
   plugin.

These are this draft's readings and not owner decisions. Say so if one should change:
exec probes with `runtime live` and `runtime ready`; no Kubernetes API watch for
shutdown; drain time default 30 seconds; the token file created by the sidecar;
sidecar-only pools set in deployment configuration; one operator route for pause,
drain and status; the task ID repeated in a response header.
