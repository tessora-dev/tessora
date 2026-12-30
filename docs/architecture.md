# Tessora architecture

This page is the current design in one place. It is a summary and an index. The detail
lives in the [specification](../spec/README.md) and its revisions, which this page links
by topic. For what `main` actually does, read [implementation status](implementation-status.md).

The design is the 0.6.1 specification as revised by the owner's decisions. The
specification is under architecture review, so a link below names the current authority
for a topic and not a rule that cannot change.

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
- A non-retryable failure, or an ambiguous external write, does not retry. It opens an incident or a lookup.

On `main` this is not built. A failure reported by a worker opens an incident at once.
Only lease expiry redispatches, and that is fixed at three epochs. There is no
RETRY_WAIT state and no per-step retry count or backoff.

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
| Workflow language, compiler, authoring | [authoring](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md), [simulation](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/simulation.md), [business DSL](../spec/tessora-0.6.1/spec/docs/business.md) |  |
| Data contracts, dataflow, budgets | [engineering execution](../spec/tessora-0.6.1/spec/engineering/docs/execution.md), [integrity execution](../spec/tessora-0.6.1/spec/integrity/docs/execution.md) |  |
| Kernel, tokens, joins, state machines | [runtime](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md), [transitions](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md), [execution](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution.md) |  |
| Persistence and storage | [persistence](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/persistence.md), [storage](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/storage.md), [profile persistence](../spec/tessora-0.6.1/spec/docs/persistence.md) |  |
| Worker plane: Runtime, NATS, local interface | [execution plane](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [Runtime wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [NATS topology](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json), [NATS operations](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json) | [ADR 005](../design/release-gates/ADR-005-worker-runtime-modes.md) replaces the mode table and the local interface |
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

## What is not designed yet

- The machine-readable contract for the local worker interface of ADR 005.
- An edition that carries ADR 005 as contract files and acceptance vectors.
- How `main` moves from the `wf/v1` line to this design. The owner's work list will carry that plan.
