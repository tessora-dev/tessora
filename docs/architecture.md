# Tessora architecture

This page is the current design in one place. It is a summary and an index. The detail
lives in the [specification](../spec/README.md) and its revisions, which this page links
by topic. For what `main` actually does, read [implementation status](implementation-status.md).

The design is the 0.6.1 specification as revised and narrowed by the owner's decisions,
which are recorded in ADR 005 and in [scope decisions](#scope-decisions-of-30-december-2026)
below. A link below names the current authority for a topic and not a rule that cannot
change.

## What Tessora is

Tessora is a workflow platform for durable work and bounded agents, built on Go,
PostgreSQL and NATS JetStream. A workflow is compiled and signed. A deterministic kernel
advances it. Work runs in worker pods that the Controller reaches only through NATS.
Writes to outside systems go through an effect service that can recover an ambiguous
result.

## Components

| Component | Owns | Does not do |
|---|---|---|
| Compiler and registry | Compiled graph, signed release, capability bindings, pinned revisions | Run work |
| Kernel | The transition function and the run history. It is the only writer of run history | Read a live clock, network, directory, model or random source. Those arrive as recorded inputs |
| PostgreSQL | Current state, evidence, receipts and the transactional outbox | |
| NATS JetStream | At-least-once delivery of work, results and effects | Prove ownership. A message never proves ownership |
| Core NATS | Request and reply, and expendable progress | Carry anything that must not be lost |
| Worker Runtime | A scoped execution session: pulling, claiming, renewing, publishing, local capacity | Choose a different task, capability or retry policy |
| Worker | The business code | Hold Tessora's broker credentials in sidecar mode |
| Effect service | Provider writes under a verified grant, and its own history | Write without a grant |
| Case and human tasks | Votes and decisions bound to a revision and evidence | |
| Meter | Holds on a budget path for a concrete operation | Release unknown usage before reconciliation |
| Object storage | Immutable large artifacts | |

The scope hierarchy is tenant, namespace, case, run, task, attempt. A task may have many
attempts and only one accepted output. Ownership of a task starts when the claim commits.

## Follow one task

```mermaid
flowchart TD
  K["Kernel"] --> P[("PostgreSQL")]
  P --> O["Outbox relay"]
  O --> N["NATS JetStream"]
  N --> R["Worker Runtime"]
  W["Worker"] -->|"REST, sidecar mode"| R
  R -->|"claim and renew, request and reply"| C["Controller"]
  R -->|"result"| N
  N --> I["Durable result inbox"]
  I --> K
  K --> E["Effect service"]
  E --> X["External provider"]
```

1. The kernel commits a transition and an outbox row in one transaction.
2. The relay publishes the dispatch to JetStream.
3. A Runtime pulls it and claims it with the Controller. Ownership starts at the commit of the claim, and every grant is fenced by an epoch.
4. The worker does the work. The Runtime renews the lease meanwhile.
5. The Runtime stores the result, publishes it and resends it after a disconnect under the same message identity.
6. The kernel accepts one output per task and rejects a stale epoch.

## Failure and retry

The task path is BLOCKED, READY, QUEUED, RUNNING, RESULT_PENDING, SUCCEEDED
([runtime](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md), [transitions](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md)).

- A retryable failure moves the task from RESULT_PENDING to RETRY_WAIT. A lost attempt moves it from RUNNING to RETRY_WAIT.
- A durable timer returns the task from RETRY_WAIT to READY. Each of these transitions applies once.
- When the allowance is exhausted the task goes to INCIDENT. An authorized recovery can schedule it again from there.
- `maxAttempts` counts claims, including an explicit relinquishment. Expiry in the queue consumes no attempt ([distributed](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/distributed.md)).
- An ambiguous external write is not retried. The effect service looks the result up with its original key.

On `main` a worker reports a failure as retryable or not
([Runtime contract](../design/runtime-contract.md#failure-and-retry)). A retryable one
queues the task again after a wait of `min(60, 2^(attempt-1))` seconds, which is the due
time of the new dispatch in the outbox, and the history records it. A permanent failure
opens an incident at once. The allowance is fixed at three claims for every task, and a
lost lease and a retryable failure count alike. There is no RETRY_WAIT state and no
per-step `maxAttempts`, and a lost lease is queued again without a second wait.

A lease is 60 seconds and a task that sends no heartbeat may run for 45 seconds, unless
the deployment sets other [limits for the pool](../design/runtime-contract.md#pool-limits).
The same setting sizes how many dispatches the broker hands out for the pool. How many
tasks a pool runs at once is the sum of the slots of its Runtimes.

## Worker plane

Decided by the owner on 30 December 2026 and recorded in [ADR 005](../design/release-gates/ADR-005-worker-runtime-modes.md).

```mermaid
flowchart LR
  subgraph S["Pod, sidecar mode"]
    W1["Worker, any language"] -->|REST| R1["Runtime sidecar"]
  end
  subgraph M["Pod, embedded mode"]
    W2["Go worker with embedded Runtime"]
  end
  R1 --> N["NATS"]
  W2 --> N
  N --> C["Controller"]
```

- NATS is the only path between a worker pod and the Controller. Nothing in a pod calls the Controller over HTTP.
- The Runtime is one body of code with two packagings. Both speak the same NATS protocol.
- In sidecar mode the worker calls the sidecar over REST and holds none of Tessora's NATS credentials. The smallest worker needs two calls, `next` and `complete`.
- The Controller pauses dispatch, drains, changes concurrency and reads status through the Runtime, without help from the worker. It enforces each control on its own side as well.
- Embedded mode is the weaker isolation level. A pool can be set to accept sidecar workers only.

## Several sites

Accepted in [ADR 006](../design/release-gates/ADR-006-multi-site-deployment.md) on
31 December 2026. Nothing of it is built.

- Each site runs one complete Tessora: control plane, PostgreSQL, NATS and workers. Work inside a site depends on nothing outside it, so a site keeps working when it is cut off.
- A run belongs to the site that started it. No run state, database or stream is stretched across sites.
- A site's NATS attaches to the company's global super-cluster as a leaf node with its own JetStream domain. The account Tessora uses inside a site does not cross that connection.
- Work that must cross sites is a call from a workflow in one site to a workflow in another, carried as signed messages under the `tsx.v1` prefix. Each site writes its own history.
- Site is a deployment dimension. It is not a level of the scope hierarchy.

## Rules that hold everywhere

These come from the specification and from the non-negotiables in [`AGENTS.md`](../AGENTS.md).

- A message never proves ownership. Ownership comes from a committed claim, fenced by an epoch.
- Only the kernel appends run history.
- An ambiguous result of an external write is looked up with its original key. It is never replayed automatically.
- Unknown usage stays held until it is reconciled.
- Tenant and namespace are present on every scoped key, query and row-level policy.
- Eligibility and authority are rechecked at the final dispatch fence, not only at admission.
- A worker has no database credentials.

## Design by topic

| Topic | Authority in the 0.6.1 snapshot | Revised by |
|---|---|---|
| System boundaries and ownership | [architecture](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/architecture.md), [edition overview](../spec/tessora-0.6.1/ARCHITECTURE.md), [engineering architecture](../spec/tessora-0.6.1/spec/engineering/docs/architecture.md) |  |
| Decisions and contract authority | [authority](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md), [decision register](../spec/tessora-0.6.1/DECISIONS.md), [contract corrections](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/contract-corrections.md) | ADR 005 for the worker plane |
| Identifiers and scope hierarchy | [authority](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md), [identifiers](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/identifiers.schema.json) |  |
| Workflow language, compiler, authoring | [authoring](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md), [simulation](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/simulation.md), [business DSL](../spec/tessora-0.6.1/spec/docs/business.md) | [ADR 009](../design/release-gates/ADR-009-diagnostic-list.md) for the errors reported for a source: a list, not the first alone |
| Data contracts, dataflow, budgets | [engineering execution](../spec/tessora-0.6.1/spec/engineering/docs/execution.md), [integrity execution](../spec/tessora-0.6.1/spec/integrity/docs/execution.md) |  |
| Kernel, tokens, joins, state machines | [runtime](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md), [transitions](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md), [execution](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution.md) |  |
| Persistence and storage | [persistence](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/persistence.md), [storage](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/storage.md), [profile persistence](../spec/tessora-0.6.1/spec/docs/persistence.md) |  |
| Worker plane: Runtime, NATS, local interface | [execution plane](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [Runtime wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [NATS topology](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json), [NATS operations](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json) | [ADR 005](../design/release-gates/ADR-005-worker-runtime-modes.md) replaces the mode table and the local interface |
| Several sites | None. The snapshot has no multi-site design | [ADR 006](../design/release-gates/ADR-006-multi-site-deployment.md) adds one. Accepted, not built |
| Scheduling, capacity, fairness, Runtime controls | [transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [Runtime controls](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-controls.md), [distributed](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/distributed.md) |  |
| External effects and recovery | [effects](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/effects.md), [recovery](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/recovery.md), [conformance](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/conformance.md) |  |
| Artifacts and delivery | [transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [delivery](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/delivery.md) |  |
| Identity, authorization, security | [identity contract](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/identity-contract.md), [authorization](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authorization.md), [security](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/security.md), [trust](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/trust.md), [identity API](../spec/tessora-0.6.1/spec/docs/identity-api.md) |  |
| Human work and decisions | [human tasks](../spec/tessora-0.6.1/spec/docs/human.md), [decision tables](../spec/tessora-0.6.1/spec/docs/decision.md), [lifecycle](../spec/tessora-0.6.1/spec/docs/lifecycle.md) |  |
| Agents, governance, accounting, privacy | [agent sessions](../spec/tessora-0.6.1/spec/docs/agent.md), [governance](../spec/tessora-0.6.1/spec/docs/governance.md), [accounting](../spec/tessora-0.6.1/spec/docs/accounting.md), [settlement](../spec/tessora-0.6.1/spec/docs/settlement.md), [privacy](../spec/tessora-0.6.1/spec/docs/privacy.md) |  |
| Registry and capability distribution | [registry](../spec/tessora-0.6.1/spec/registry/docs/specification.md), [registry architecture](../spec/tessora-0.6.1/spec/registry/docs/architecture.md) |  |
| Dynamic planning and admission | [dynamic admission](../spec/tessora-0.6.1/spec/dynamic/docs/specification.md), [dynamic architecture](../spec/tessora-0.6.1/spec/dynamic/docs/architecture.md) |  |
| Bridge to the legacy line | [Bridge specification](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/bridge/specification.md), [compatibility](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/compatibility.md) |  |
| APIs | [core OpenAPI](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/openapi.json), [profile OpenAPI](../spec/tessora-0.6.1/spec/contracts/openapi.json), [queries](../spec/tessora-0.6.1/spec/docs/queries.md) | [ADR 003](../design/release-gates/ADR-003-candidate-edition.md) for the development client |
| Operations, hardening, maintenance | [operations](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/operations.md), [hardening](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/hardening.md), [maintenance](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/maintenance.md), [engineering operations](../spec/tessora-0.6.1/spec/engineering/docs/operations.md), [integrity operations](../spec/tessora-0.6.1/spec/integrity/docs/operations.md) |  |
| Verification and acceptance | [core verifier](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/acceptance/verifier.md), [engineering verifier](../spec/tessora-0.6.1/spec/engineering/acceptance/verifier.md), [fixture generation](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/fixture-generation.md), [contract integrity](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/contract-integrity.md) | [ADR 001](../design/release-gates/ADR-001-confirm-before-claim.md), [ADR 004](../design/release-gates/ADR-004-fixture-reissue.md) |
| Reference application | [procurement walkthrough](../spec/tessora-0.6.1/spec/applications/procurement/walkthrough.md), [procurement example](../examples/procurement/scenario.md) |  |

"Revised by" is empty where the snapshot stands unrevised. The 0.6.2 and 0.6.3 candidate
editions are described in the [specification guide](../spec/README.md#revisions).

## Scope decisions of 30 December 2026

The owner made these decisions after the architecture review. They narrow the
specification. Code follows in separate changes, so each item says what is decided and what
`main` holds today.

**The running line is the base.** Tessora evolves from the `wf/v1` line that the server
and workers run. Three packages written from the specification in isolation are retired or
to be retired. No server or worker links them.

| Package | What it is | Decision |
|---|---|---|
| `internal/shadow` | A simulation of the specification's kernel, with the case-to-run Bridge | Retired. Removed on 30 December 2026 |
| `internal/dataflow` | Parser, compiler and editor for the `dataflow-1` source format. It admits and runs nothing. The running line has had its own typed dataflow since 0.24.0 | Retire with `internal/floweditor`, decided after phase 4 |
| `internal/m2` | Case, human, budget, agent and audit services on their own database | Retired. The package is removed and its capabilities are kept as work items, split as below. Its last source is at commit `9bfd197` |

**Capabilities of `internal/m2`.** All of them are wanted. They are not all plugins.

| Built into the engine, off by default, with replaceable rules | Offered as a plugin: a Domain Pack or a service behind the Runtime |
|---|---|
| Strict checks on a human approval: identity source, directory version, object permission | Agent turns and model price quotes |
| Hierarchical budgets and billing | External operations and their receipts |
| Responsibility assignment | Audit explanations |
| | Capacity and health output |

The left column is in the engine because each item must commit in the same database
transaction as the state transition. Otherwise a run could advance without its budget
being charged.

**Revised on 1 January 2027.** [ADR 008](../design/release-gates/ADR-008-layering.md)
moves two rows of the left column. Strict checks on a human approval and responsibility
assignment belong to an optional process management module, which runs inside the
engine's transaction, so they still commit with the state transition. Budgets stay in
the engine as metering that does not know what it meters. Agent turns and model price
quotes are an optional AI module. The engine is the orchestration core and is the only
part that is always installed. On `main` the process management module is the package
`internal/bpm`, which `cmd/control` and `cmd/server` register. The AI module and the
separation of the tables are not done.

`cmd/control` has a second build, with the Go build tag `core`, which registers no
module: the control plane of the orchestration core alone. It is the image target `core`
of the Dockerfile, with the binary at the same path as in the image `control`, so an
operator chooses the composition by choosing the image. That build refuses a
reconciliation key, because it has no review for the key to turn on, and it does not
become ready in a scope that requires two people. The architecture check fails if the
build links a module.

A flow can also stop for an answer without that module. A `wait` node of a typed control
workflow declares `reply`: the roles that may answer, the outcomes each may answer with,
and the fields of the answer. It needs no case. An outside system answers through
`POST /v1/namespaces/{namespace}/executions/{id}/replies` with the waiting visit, an
outcome and the data. The core checks the caller's verified role, the visit and the data
against the flow, and the run continues on the edge of that outcome. An answer, the
deadline, a cancellation and a second answer have one winner, and an answer at or after
the deadline loses. A `wait` on a correlation is still matched by a case, as the
specification's durable input matching says.

What an operator may do to an incident is a policy that the binary can replace
(`IncidentPolicy` in [`module.go`](../internal/store/module.go)). The core asks it which
role recovers a run, whether the person who started a run may recover it, and whether one
operator may restart a failed child run, waive a compensation or close the incident as
failed. The policy of the core alone answers yes to the three actions for the role
`workflow-operator`, and no to recovering one's own run. The process management module
puts its own in place: closing takes two people and a signed statement. The operators'
surface of a deployed cell offers the close as a recovery action in both builds, and the
store refuses it where the module is installed. Four rules are
not the policy's to change. One operator cannot close in a scope that has a row in
`wf.incident_policy`, whichever binary serves the request, and a row policy of
`migrations/040_incident_close.sql` refuses the event there. One operator cannot close a
run that has a proposal. One operator cannot close while a compensation is outstanding,
which is read from the history under the run lock. And the close is a recovery command:
it names the revision of the run and the incident, is idempotent under its key, and its
event records the actor, the reason and the reference.

**Audit and evidence.** The test is whether the system would compute wrongly or could be
impersonated without the mechanism.

| Standing | Mechanism |
|---|---|
| Required, always on | Append-only history with a hash chain per record |
| Required, always on | A record of who decided what and when, written in the same transaction as the state change |
| Required, always on | Signature verification and revocation for Domain Packs |
| Required, always on | The check that a restored copy and its original cannot both take over |
| Not built | Witnessing of checkpoints by an outside party |
| Not built | A signed receipt for a human approval |
| Not built | Multi-factor verification bound to one approval. An approval is as trustworthy as the sign-in that made it |
| Not built | An offline verification tool for auditors |
| Release pipeline only | Signing of release artifacts, build provenance and image comparison. These run in CI and are not a runtime path |

On `main` each event of every run carries the hash of the event and of the proof before
it, from the first event of the run. An append is refused when the chain does not
continue from the last stored proof, and the operator's reader refuses a history whose
proofs do not match its events: the whole run when it reads from the first event, and
each page from the proof before it when it reads on from a cursor. A run from
before this has proofs for some events only, and is read as it is. See the
[implementation status](implementation-status.md#kernel-state-and-storage).

One point is open.

- How tightly the hash chain and outside witnessing are coupled in the code has not been examined.

Where a topic in the table above depends on one of the retired packages or on a
mechanism that is not built, the specification text for it is reference material and
not a commitment. The owner's work list decides topic by topic what the running line
adopts.

## What is not designed yet

- The machine-readable contract for the local worker interface of ADR 005.
- An edition that carries ADR 005 as contract files and acceptance vectors.
- How `main` moves from the `wf/v1` line to this design. The owner's work list will carry that plan.
