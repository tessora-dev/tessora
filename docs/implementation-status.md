# Implementation status against the specification

Reviewed 30 December 2026 at `main` `a18c84d` (release 0.48.0) against the
[v0.6.1 Consolidated Edition](../spec/README.md).

The specification is the design baseline and is itself under architecture review. A
"Diverges" verdict states a difference. It does not decide which side is right.

**Method.** Source reading, `go list -deps` on every binary and a comparison with the
frozen contracts. `go test ./internal/native ./sdk/go` passed. No database, broker or
integration suite was run for this review, so runtime behaviour is taken from the code,
not observed. Rows marked *not compared* were not examined and carry no verdict.

## Summary

The server, control plane and workers run the **`wf/v1` line**, which grew out of the 0.1
baseline. The frozen kernel, Bridge, native NATS Runtime and 0.6.0 profiles exist as a
**specification line** that was built and tested in isolation during Phases 2 to 6 and
was never connected to a running binary. Releases 0.7.0 to 0.48.0 extended the `wf/v1`
line only.

The most visible consequence is the worker plane. The specification makes NATS the
mandatory and only control path between a worker Runtime and the control plane
([ADR 042](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md)).
On `main`, dispatch and results use JetStream, and claim, renewal and agent work use HTTP.

| Verdict | Meaning |
|---|---|
| Conforms | `main` runs what the specification describes |
| Partial | The right mechanism with named differences |
| Diverges | `main` runs something else |
| Isolated only | Implemented on the specification line, unused by any server or worker |
| Missing | Not found on either line |
| Not compared | Not examined in this review |

**Decided 30 December 2026.** The running line is the base. `internal/shadow` and
`internal/m2` are removed. `internal/dataflow` is to be retired and is still in the tree,
so an "Isolated only" verdict that rests on it does not mean the isolated code is the way
forward. See
[scope decisions](architecture.md#scope-decisions-of-30-december-2026).

## What each binary links

From `go list -deps ./cmd/<name>`.

| Binary | `wf/v1` packages | Specification packages |
|---|---|---|
| `cmd/server` (lab) | `internal/kernel`, `internal/store`, `internal/transport`, `examples/procurement` | none |
| `cmd/control` (Kubernetes) | `internal/kernel`, `internal/store`, `internal/transport` | none |
| `cmd/worker`, `cmd/pack-worker` | `sdk/go` | none |
| `cmd/runtime` (sidecar) | `internal/runtime`, `internal/workload` | none |
| `cmd/tessora` | compiler and validation | `internal/verify`, `internal/native`, used by `verify` and `check-history-profile` |

## Worker and control-plane transport

Target: [execution plane](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md),
[Runtime wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md),
[transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md),
[`nats-topology.json`](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json).
Runtime wire states that in native mode the worker operations are not sent over HTTP and
that there is no automatic HTTP fallback.

**Owner's decision, 30 December 2026.** NATS is the only path between a worker pod and
the Controller. A worker reaches it in one of two ways.

- Sidecar mode: the worker calls a Runtime sidecar in its pod over REST, and only the
  sidecar holds NATS credentials. A language without an SDK needs only an HTTP client,
  and the Controller can pause dispatch, drain and read status through the sidecar
  without help from the worker.
- Embedded mode: the Go SDK embeds the same Runtime code and speaks the same protocol
  over NATS.

Measured against that, `main` has embedded mode for Go workers: the Go SDK claims and
renews through the Runtime over NATS. The sidecar exists and runs in tests. One of them is the deployed end-to-end test,
which puts it in a pod on Kubernetes beside a worker that has only `curl`. The manifests
in `deploy/kubernetes` have no sidecar pod. The Go SDK makes no HTTP call to the control plane: it reads a
flow object through the Runtime too. An agent worker, which is the Python SDK, calls a
sidecar that only forwards its two commands. Nothing in a worker pod of the repository
calls the control plane over HTTP, and the control API has no route for a worker:
[ADR 007](../design/release-gates/ADR-007-worker-http-retired.md) retired the four that
it had, with the new API profile `legacy-supported-v4`.

The decision departs from the 0.6.1 text in two places, so the "Specification" column
below is not the final target for them: the specification has the Runtime call a handler
that the worker serves, and it does not allow embedded mode. [ADR 005](../design/release-gates/ADR-005-worker-runtime-modes.md)
records the revision. Its contract is [`design/runtime-contract.md`](../design/runtime-contract.md). The owner
decided on 31 December 2026 that it does not sign the RPC envelope and that the local
`next` call carries a read-only context. It keeps the `wf/v1` dispatch and result
messages, and lists each difference from protocol 1.3.

Of that contract, the Controller's side of the six Runtime operations is implemented
([`runtime.go`](../internal/transport/runtime.go), [`wire.go`](../internal/runtime/wire.go),
[store](../internal/store/runtime.go), migrations 037 and 038) and tested against PostgreSQL and
NATS. The Runtime, its local REST interface and the sidecar binary exist too
([`runtime.go`](../internal/runtime/runtime.go), [`local.go`](../internal/runtime/local.go),
[`cmd/runtime`](../cmd/runtime/main.go)) and are tested the same way, including a worker
that is a shell loop with `curl`, a sidecar cut off from NATS, a Runtime whose site
reaches the Controller's cluster through a leaf node that is cut in the middle of a
task, and a restart with a result in hand. The leaf node case needs the Controller's
JetStream domain, and no binary has a setting for it: only the test sets it. Both Controller binaries answer the protocol and the Go SDK uses it. The
deployed end-to-end test ([`deployed.py`](../tests/staging/deployed.py)) replaces the custom pool's Go worker with a
sidecar and a `curl` loop: the loop completes a run, an operator's pause holds the next
run's task in the queue, and a resume lets it complete. `deploy/kubernetes` itself has no
sidecar pod. The Python SDK claims and completes agent turns through
a relay mode of the sidecar ([`agent.go`](../internal/runtime/agent.go)). The relay does
not register, so pause and drain do not reach an agent worker. An operator pauses, drains, disables and lists Runtimes through
`POST .../registry/runtimes` on the operator listener of `cmd/control`
([`runtimes.go`](../internal/store/runtimes.go)).

| Subject | Specification | `main` | Verdict |
|---|---|---|---|
| Work dispatch | JetStream, `ts.v1.{tenant}.{namespace}.work.{pool}.{class}`, hashed stream and consumer names, MaxAckPending twice the slots | JetStream stream `WORK`, `cmd.v1.{tenant}.{pool}.pure`, no namespace token, MaxAckPending twice the pool's `slots` in `TESSORA_POOL_LIMITS`, which is 2 unless set. The lab server applies it ([`broker.go`](../internal/transport/broker.go)). In a deployed cell the broker's operator creates the consumer with that size | Partial |
| Result | JetStream, `result.{worker}.{instance}.{session}`, signed result envelope, no age eviction of outstanding messages | JetStream stream `RESULTS`, `evt.v1.{tenant}.{pool}.result`, unsigned JSON, 24-hour MaxAge ([`worker.go`](../sdk/go/worker.go)) | Partial |
| Claim | Signed NATS RPC | Unsigned NATS RPC `claim`, answered by `cmd/server` and the `api` role of `cmd/control` ([`runtime.go`](../internal/transport/runtime.go)) and used by the Go SDK. The HTTP route `POST /v1/namespaces/{ns}/tasks/{id}/claim` is retired and answers 404 (ADR 007). The lease rules are in [`leases.go`](../internal/store/leases.go) | Partial. Unsigned |
| Renew | Signed NATS RPC with sequenced pulses | Unsigned NATS RPC `renew` at a third of the pool's lease, which is every 20 seconds unless set, used by the Go SDK. It lets only the session that claimed an attempt renew it. The HTTP route `POST .../tasks/{id}/renew` is retired and answers 404 (ADR 007) | Partial. Unsigned, no pulses |
| Cancellation | JetStream durable per session, `cancel_ack` RPC, `CANCEL_PENDING` until stop is proven | No cancellation message. A worker learns of it when the next renewal is refused | Missing |
| Progress | Core NATS hint | None | Missing |
| Desired state | Core NATS generation hint plus `sync` and `observe` RPC | Stored per pool and per Runtime instance with a generation counter, and enforced at claim and renewal on the Controller's side. `register`, `sync`, `observe` and `drain` are answered by both Controller binaries and used by the Go SDK. An operator sets it through `POST .../registry/runtimes` on the operator listener of `cmd/control`. The lab server has no such route | Partial. Unsigned |
| Register, advertise, drain | Signed NATS RPC, 15-second advertisement, 45-second expiry | Unsigned `register`, `observe` every 15 seconds and `drain`. A session that is silent for 45 seconds claims nothing. A worker is identified by its broker identity | Partial |
| Release, stage, complete, begin, effect_status, artifact_access | Signed NATS RPC | Not compared in detail. No NATS RPC exists for them | Diverges or missing |
| Adapter call journal | `call_read`, `call_update` | None | Missing. Only the message format is in `internal/native` |
| Agent workers | Same Runtime boundary | The worker calls its sidecar, which forwards `agent_claim` and `agent_complete` over NATS without a session. The Controller pulls JetStream on the worker's behalf ([`agents.go`](../internal/transport/agents.go), [`agent.go`](../internal/runtime/agent.go), [`tessora.py`](../sdk/python/tessora.py)). Only the lab server answers them. The HTTP routes `POST .../agent/claim` and `.../agent/complete` are retired and answer 404 (ADR 007) | Partial. No session, so no pause or drain |
| Broker identity | Per-identity subject ACLs and private reply subjects | Not compared | Not compared |
| Large bytes | Authenticated data-plane HTTP is allowed | The Runtime operation `input` over NATS, in pieces of 256 KiB, for an object of at most 1 MiB ([`dataflow.go`](../internal/store/dataflow.go), [contract](../design/runtime-contract.md#operations)). A sidecar's worker reads `GET /v1/tasks/{id}/inputs/{port}` on loopback. The control API has no read route. Only the lab server has flow objects | Stricter than the specification allows. No data plane and no tickets. An object over 1 MiB has no path |
| Local handler | Runtime calls the application over a private UDS with HTTP or gRPC | Handlers are Go functions in the worker process | Diverges. Isolated only in [`sdk/go/native`](../sdk/go/native) |

Of the 16 operations in
[`nats-operations.json`](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json),
`internal/native` defines the message format of six: `sync`, `claim`, `renew`,
`call_read`, `call_update` and `cancel_ack`. See [Phase 3](../design/phase3/Execution.md).

**No Controller side exists for them.** The only listener was a test harness in
`internal/shadow`. It accepted one fixed task and read the frozen schema, not the `wf`
schema that the server writes. It was removed on 30 December 2026. With it went the only
tests of the worker half in [`sdk/go/native`](../sdk/go/native), which phase 2 starts
from. Moving `main` to NATS means building the server side against the live store.

## Kernel, state and storage

| Subject | Specification | `main` | Verdict |
|---|---|---|---|
| Workflow source | `tessora.io/v1alpha3`, interpreter 0.4.1 | `wf/v1` ([`workflow.schema.json`](../contracts/workflow.schema.json)) | Diverges. No `v1alpha3` reader |
| Diagnostics of a source | "Sources and diagnostics" in [authoring](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md): every invalid input yields a stable code, a JSON pointer, an explanation and an optional source range, and the codes are listed by phase. The snapshot reports "the first error by validation phase and then escaped pointer and diagnostic code". [ADR 009](../design/release-gates/ADR-009-diagnostic-list.md), decided by the owner on 2027-01-02, replaces that sentence: every error in a field of a node's `bind` is reported at its field, up to 100, then the error of another kind that ended validation, then a `LIMIT` diagnostic at `/nodes` if the list was cut, in the same order by phase, pointer and code | The `wf/v1` compiler has its own five codes (`INVALID_SCHEMA`, `UNKNOWN_PORT`, `PATH_UNAVAILABLE`, `UNRESOLVED_CAPABILITY`, `LIMIT_EXCEEDED`), a pointer and a message, and no source range. Its order is its own: nodes by ID, or along the flow for a graph without extensions, and fields by name. Since item 47 of the [work list](../design/worklist.md) one compilation returns every problem it finds in a node's `bind`, each at its field, up to 100, and not the first alone ([`source.go`](../internal/compiler/source.go)). The first entry is the problem the compiler reported before that change, at its field where a control step, a loop's limit or a `project` path used to be reported at the whole `bind`. A problem of another kind still ends the check and comes after them, and a list that was cut ends with a `LIMIT_EXCEEDED` at `/nodes`. A field name in a pointer is escaped. A control step with the wrong edges, and a `wait` or `human` node of a typed flow without `caseId` and `revision`, are reported at the whole `bind` and end the check. `tessora validate` and a draft patch in Studio return the list, and publishing a release still answers with one code. `internal/dataflow`, isolated and to be retired, returns one error | The list matches ADR 009: which problems are listed, the limit of 100 and where the ending problem comes. Diverges in the codes, the order and the missing source range, which were never the specification's |
| History | Revision 3 event catalog (`TaskSucceeded`, `RetryScheduled` and so on) | `wf/v1` events (`TASK_CLAIMED`, `INCIDENT_OPENED` and so on) | Diverges |
| History hash chain | No section in the snapshot. Owner decision D9 in the [work list](../design/worklist.md) requires an append-only history with a hash chain for each event, and drops outside witnessing and an offline verifier | Every event of every run, a root, a child or a service run, carries a proof from its first event: the SHA-256 of the proof before it and of the event as JSON, in `wf.history.live_prefix` ([`live.go`](../internal/store/live.go), [`persist.go`](../internal/store/persist.go)). Each append checks that the chain continues from the proof that the ledger holds last. The operator's reader verifies every proof when it reads a root run from its first event ([`frame.go`](../internal/store/frame.go)), and `Store.VerifyHistory` checks one run of any kind ([`history_chain.go`](../internal/store/history_chain.go)). A run whose first event carries a proof must carry one for every event. A run whose first event carries none was written before work item 19, when only a root run past 256 events had proofs and the events that closed a segment as continued had none: its stored proofs are compared, its other events are counted as unproven, and there is no backfill. Limits: a proof covers an event's id, type, sequence and data, and not the actor, time or trace of its row, although the actor of the first event names who started a run. A reader that continues from a cursor ([`dense.go`](../internal/store/dense.go)) holds each event of its page to the stored proof of the event before it, and so does not see a change to an event before its page, which a reader from the first event sees; in a run from before work item 19 it passes an event that has no proof and the event after it. The head is held apart from the ledger only for a root run past 256 events, in its restart image, and not at all once a closed segment's events are archived. No route offers `VerifyHistory` to an operator. No key signs the chain, so a party that can rewrite the database can rewrite the proofs too, or remove every proof of a run so that it reads as a run from before | Partial |
| Retryable failure | `RESULT_PENDING` to `RETRY_WAIT`, durable timer, back to `READY`, incident on exhaustion. Signed `maxAttempts` of 1 to 16 for each step, and a wait of `min(60, 2^(e-1))` seconds after a transient failure or a retryable lease loss at epoch `e` ([hardening](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/hardening.md)) | A result may carry `retryable`. A retryable failure queues the task again under a new dispatch whose row in the outbox is due after `min(60, 2^(e-1))` seconds, and the history records `TASK_RETRY_SCHEDULED` ([`leases.go`](../internal/store/leases.go), [contract](../design/runtime-contract.md#failure-and-retry)). A permanent failure opens an incident at once. The allowance is three claims for every task, shared with lease expiry ([`recovery.go`](../internal/store/recovery.go)). A task that an operator's retry starts again is a new task with three claims of its own, where the specification gives an authorized recovery a single claim. The task is queued while it waits: there is no `RETRY_WAIT` state and no timer row. A lost lease is queued again at once. The last retryable failure opens `TASK_FAILED`, not a `retry_exhausted` incident. A handler that runs in a Pack's container (`cmd/pack-worker`) has no way to say retryable yet | Partial |
| Lease length, task time and concurrency | A lease of 60 seconds capped by `claim.deadline`, renewed every 20 seconds. An attempt time of 10 minutes by default, from the successful claim ([runtime](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md)). A worker set signed with `slotsPerInstance` and `maxTotalConcurrency` ([execution](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution.md)) | A deployment setting for each pool, `TESSORA_POOL_LIMITS`, read by both Controller binaries: the lease (15 to 3600 seconds, default 60), the task time for a worker that sends no heartbeat (up to 24 hours, default 45 seconds) and the slots that size the pool's work consumer ([`pools.go`](../internal/store/pools.go), [contract](../design/runtime-contract.md#pool-limits)). A Go SDK worker runs `Slots` handlers at once, one unless set. The lease length departs from the specification's fixed 60 seconds because work item 12 asks for it. The setting is not signed and not part of a release. There is no `maxTotalConcurrency`: nothing caps a pool as a whole, and `slots` is not enforced at claim. A renewed lease is not capped by the deadline. From work item 42 a result that waits for the broker is renewed until the task's deadline and no longer, so its lease ends at most one lease after the deadline, where the specification ends every lease at the deadline. A Go SDK worker stops a handler at the task's deadline and within a second of its Runtime losing the lease ([`worker.go`](../sdk/go/worker.go)). A task that a worker gives up at the end of its time, or whose renewal the Controller refuses, counts against the session's slots until its lease ends, at the Controller and, from work item 41 in the [work list](../design/worklist.md), in the Runtime too, which claims nothing in its place. For a task given up at the end of its time that is up to 15 seconds with the defaults, and up to one lease where the lease is set far longer than the task time. The Runtime waits as long after a refused renewal of a run that was cancelled, where the Controller has freed the slot. Not changed by that item: a claim that stays refused as full for another reason still spends one of the dispatch's ten deliveries, and a dispatch with none left is not handed out again | Diverges |
| Waiting for an outside answer | "Durable input matching" in [business](../spec/tessora-0.6.1/spec/docs/business.md): a signal or an assertion is matched by tenant, namespace, case, node, source, generation, name and correlation. An early signal for a known future wait is buffered. At or after the deadline it loses to expiry | Two forms. A `wait` on a correlation is matched by a case and the signal source of a built-in Pack, as before. A `wait` with `reply` ([ADR 008](../design/release-gates/ADR-008-layering.md), section 8, item 36) needs no case. Its answer names the run and the visit that waits, so nothing is matched by a correlation and an early answer is refused, not buffered. A continuation gives the wait a new run and visit, and the old address answers `409`. The flow names the roles that may answer and their outcomes, and the answer is checked against the fields the flow declares ([`replies.go`](../internal/store/replies.go)). At or after the deadline the answer loses. The caller is a development credential in the lab, and in a deployed cell a certificate of the cell with a role that `TESSORA_REPLY_ROLES` lists. `tests/staging/deployed.py` answers a wait that way on a cluster, with a certificate that the test issues itself. No manifest issues that certificate, and a member's session does not answer a wait | Diverges by ADR 008. Partial in the deployed composition: the operator issues the certificate by hand |
| Core database | DDL 001 to 007 in one empty-store transaction, seven role groups | `design/kernel.sql` plus migrations 002 to 037 in schema `wf` | Diverges. Frozen DDL used by isolated tests only |
| Bridge | Six routes, gates BR01 to BR06 | Not mounted | Missing. The isolated version was removed ([Phase 4 record](../design/phase4/Integrity.md)) |
| Closing an incident | Not in the snapshot. The route list of phase 1 has `resolveIncident`, which is absent on `main` and a known exception of `tests/parity.py` | Two ways, by [ADR 008](../design/release-gates/ADR-008-layering.md), section 5 (item 37). With the process management module, two people and a signed statement close an incident, as before. With the core alone, one operator closes an incident as failed with the recovery command `close` when no compensation is outstanding, no proposal exists on the run and the scope has no row in `wf.incident_policy` ([`operator.go`](../internal/store/operator.go)). The database refuses the event in such a scope (`migrations/040_incident_close.sql`). The build of `cmd/control` with the tag `core`, the image `core`, is the core alone, and `tests/staging/deployed.py` closes an incident with it on a cluster. The default build of `cmd/control` and `cmd/server` install the module and refuse the close by one operator. The role that recovers a run and the rule that the person who started a run cannot recover it are in the policy (`IncidentPolicy`), and `TESSORA_RECOVER_OWN_RUN=1` turns the rule off in `cmd/control`. The role name is still written in `runtimes.go`, `runtime.go`, `trigger_control.go`, `trigger_governance.go` and `auto_upgrade.go`, which are not about incidents, and the review by two people keeps its own rule against the initiator | Extends `wf/v1`. Runs in both deployed compositions |
| Domain neutrality, ADR 045 | No business entities in the kernel | `internal/*` no longer imports `examples/`. `cmd/server` links `examples/procurement`. Fixture pools `echo` and `length` are named in [`leases.go`](../internal/store/leases.go) and the Go SDK. `internal/kernel` has no business entity, but `internal/store` holds purchase commands and agent turns in the same package as orchestration, and `internal/domainpack` names `procurement.purchase`. [ADR 008](../design/release-gates/ADR-008-layering.md) lists them and decides the separation. Started: human tasks, cases, the review of an incident by two people and the review of an external write are in `internal/bpm`, which a binary registers on the store (item 35), and `tests/check_architecture.py` guards the imports and lists the 23 core files that still name a table of a module (item 34). A `wait` node with `reply` needs no case and is answered by an outside system through one entry of the core (item 36). Agent turns, purchase commands and the tables are not moved | Partial |
| Scheduling and fairness | Hierarchical weighted deficit round robin, one leader by database session lock | Weighted tenant dispatch from 0.45.0 and 0.48.0 | Not compared |

## 0.6.0 profiles

| Subject | `main` | Verdict |
|---|---|---|
| M2 case, human and decision services | The server runs its own `wf/v1` human tasks and cases. The isolated specification version (`internal/m2`) was removed. Its capabilities are work items. Human tasks and cases are mounted by the lab server only. Under [ADR 008](../design/release-gates/ADR-008-layering.md) they become an optional module above the core, in the same process and not behind the Bridge | Diverges |
| Hierarchical budgets | Two fixed levels, namespace and case ([`budget.go`](../internal/store/budget.go)) | Diverges |
| Host preparation and lifecycle | Not in the server | Missing |
| Typed dataflow, `dataflow-1` | The server has a separate dataflow from 0.24.0. `internal/dataflow` is not linked into it | Diverges. Isolated only |
| Registry, dynamic and integrity profiles | Not in the server | Missing. `internal/verify` still checks their fixtures offline |
| Release verifier | `tessora verify`, seven suites | Partial. The offline checks work. `database`, `authority`, `integration` and the live part of `histories` report `driver_retired`, because they ran `internal/m2` and `internal/shadow` |

## Deployment

| Subject | `main` | Verdict |
|---|---|---|
| Kubernetes composition | `cmd/control` takes its tenant, namespace, worker pools and signed Domain Pack from deployment configuration ([`config.go`](../cmd/control/config.go), [guide](../deploy/kubernetes/README.md)). It mounts execution, claim and renew for workloads ([`http.go`](../internal/transport/http.go)) and, for signed-in members, workflow status, basic recovery and incident review ([`operator.go`](../internal/transport/operator.go)). A Pack declares routes through one generic mechanism ([`routes.go`](../internal/domainpack/routes.go)). `cmd/control` registers no application for them, so a data-only bundle serves none. `tests/staging/deployed.py` runs this on a cluster. Changing the active Pack edition at run time, Studio, webhooks, triggers, object storage and multi-tenant dispatch exist only in the lab server `cmd/server`. This is the `wf/v1` line: incident review is its own mechanism, not the specification's incident API | Partial |
| Runtime sidecar and standalone modes | The sidecar exists ([`cmd/runtime`](../cmd/runtime/main.go)) and passes its tests against the Runtime listener that `cmd/server` and the `api` role of `cmd/control` mount. The broker grants a pool's identity its Runtime subjects, and the Go SDK embeds the same Runtime. No deployment manifest runs a sidecar yet, and its image has been built only as a binary in tests. No code names a standalone mode | Partial |
| Several sites ([ADR 006](../design/release-gates/ADR-006-multi-site-deployment.md), accepted) | A cell is self-contained, so one site can run without another. There is no site identifier, no cross-site exchange, no remote call and no global status view. The workload trust domain is fixed and carries no site ([`workload.go`](../internal/workload/workload.go)). One test attaches a worker site's NATS without JetStream as a leaf node, which is form C. Another, `TestSiteBehindLeaf`, attaches two sites that have a JetStream domain each and bind a separate account to the leaf connection: a run inside one site completes while its link is cut, and nothing that Tessora publishes there arrives in the other site or at the hub. That is configuration of NATS only | Missing |
| Production deployment | No record claims one | Missing |

## Why the drift happened

1. The specification was distributed as an attachment to issue #1 and was never in the
   repository. `AGENTS.md` did not mention it.
2. [`design/protocol.md`](../design/protocol.md) said "Claim and renewal use HTTP" and
   chapter 10 of the 0.1 design kit described the legacy subjects, with nothing marking
   them as superseded.
3. Phase 3 deliberately kept the native listener inside tests and issue #1 left
   "Runtime transport migration" for later approval. No later release returned to it.
4. Release records measure each release against its own goals, not against the
   specification.

Items 1, 2 and 4 are addressed by vendoring the specification, removing the 0.1 design
kit, the revised `AGENTS.md`, [architecture](architecture.md) and this page. Item 3 is engineering work
that has not been scheduled.

## Workstreams from the v0.6.1 plan

The [development plan](../spec/tessora-0.6.1/AI-Development-Plan.md) defines W01 to
W18. Phases 1 to 6 recorded evidence for each on the specification line. None of those
records claims promotion into the server.

| Workstream | State on `main` |
|---|---|
| W10 Worker SDK and Runtime, W11 NATS integration | Worker half isolated only, in `sdk/go/native`. Controller half missing. See the transport table |
| W09 Kernel reconciliation and Bridge | Missing. The isolated version was removed |
| W02, W03, W04, W05, W13, W15 | Authoring isolated only in `internal/dataflow` and `internal/floweditor`. The rest was in `internal/m2` and is removed |
| W06, W07, W08 | Delivered as tooling: `tessora verify`, `tests/parity.py` |
| W12, W14, W16, W17, W18 | Not compared. See [Phase 3](../design/phase3/Execution.md), [Phase 5](../design/phase5/Authoring.md), [Phase 6](../design/phase6/Operations.md) |
