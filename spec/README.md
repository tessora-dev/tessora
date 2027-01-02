# Tessora specification

`tessora-0.6.1/` is the **v0.6.1 Consolidated Edition**, copied byte for byte from
`Tessora-v0.6.1-Consolidated.zip` as attached to
[issue #1](https://github.com/tessora-dev/tessora/issues/1). It is the current design
baseline for this repository. Until this directory was added, the specification lived only in
that attachment, so repository documents drifted from it. Read [architecture](../docs/architecture.md) first: it is the design in one place and
links into this tree by topic. [Implementation status](../docs/implementation-status.md)
says how far `main` is from it.

## A snapshot, not a rule that cannot change

The package calls its core "frozen". On 30 December 2026 the owner withdrew the
instruction that this core may never change and asked for the architecture to be
confirmed again. The design can be revised. What stays fixed is this directory: it
records exactly what edition 0.6.1 said, so do not edit, reformat or add files under
`tessora-0.6.1/`. A revision is a new edition beside it, as
[ADR 003](../design/release-gates/ADR-003-candidate-edition.md) did for 0.6.2. `.gitattributes` disables end-of-line conversion for the tree.
`python3 tests/check_docs.py` fails if any member differs from the pins below.

| Object | SHA-256 |
|---|---|
| Consolidated ZIP | `a34005fbcaec16fbd0398e0e20495b768b8978c5a597217d565d4125caf4f55a` |
| `tessora-0.6.1/SHA256SUMS` (1,314 entries) | `46e2bb28e57c4351850ceceb1b94e89e72b81864d555da5eaa2f5cd04e3e80a4` |
| `tessora-0.6.1/spec/SHA256SUMS` (1,296 entries) | `7fde7e5a66f6f6febaba3355342ae0c26bee808ad4d9cbbaa9c05e56dc62cd7e` |
| `tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/SHA256SUMS` (570 entries) | `e64188031d186505f4bd39aaa223f7d62803e66f41ea119effa2255fd0b8a930` |

This copy exists so that people and coding agents can read the design next to the code.
It is not independent evidence. The release verifier still needs the separately
authenticated archive, parent and trust inputs described in
[release verification](../design/release-gates/Verification.md). A tree checked against
its own manifest proves nothing about provenance.

## What is in the snapshot

| Part | Path | Standing today |
|---|---|---|
| Core and Bridge, 0.4.7 Errata 2 | `tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/` | Design authority for the kernel, Runtime, NATS wire, storage, effects, recovery and the Bridge, except where a revision below says otherwise |
| 0.6.0 profiles | `tessora-0.6.1/spec/` (`docs`, `registry`, `dynamic`, `integrity`, `engineering`, `applications`) | Design authority for business workflows, agents, registry, dynamic planning, integrity and engineering rules |
| Edition overview | [`ARCHITECTURE.md`](tessora-0.6.1/ARCHITECTURE.md), [`DECISIONS.md`](tessora-0.6.1/DECISIONS.md), [`SPEC-INDEX.md`](tessora-0.6.1/SPEC-INDEX.md) | Still useful as a map. The worker part of the overview diagram is revised by ADR 005 |
| Repository review of 19 December 2026 | [`Gap-Analysis.md`](tessora-0.6.1/Gap-Analysis.md), [`IMPLEMENTATION-STATUS.md`](tessora-0.6.1/IMPLEMENTATION-STATUS.md), `source-index.json`, `traceability.json`, `legacy-*.json`, `test-crosswalk.json` | Historical. They describe commit `d06cdbb`. Use [implementation status](../docs/implementation-status.md) for today |
| Dispatch plan | [`AGENTS.md`](tessora-0.6.1/AGENTS.md), [`AI-Development-Plan.md`](tessora-0.6.1/AI-Development-Plan.md), [`ROADMAP.md`](tessora-0.6.1/ROADMAP.md), [`START-HERE.md`](tessora-0.6.1/START-HERE.md), `tickets.json`, `spec/planning/`, every `tickets.json` under `spec/` | **Retired** by the owner on 30 December 2026. Do not take work from them. They stay in the tree only because the snapshot is kept whole |

The package calls the core "frozen". That word now describes the snapshot, not the design.

## Revisions

Later decisions change the snapshot without editing it. Read them newest first.

| Revision | Where | Changes | State |
|---|---|---|---|
| ADR 009, diagnostics of a source | [`design/release-gates/ADR-009-diagnostic-list.md`](../design/release-gates/ADR-009-diagnostic-list.md) | Replaces one sentence of "Sources and diagnostics" in authoring. The snapshot reports the first error of a source. This revision reports every error in a field of a node's `bind`, up to 100, and then the error of another kind that ended validation. The order by phase, pointer and code stays, so the first entry is the error the snapshot selected. Codes, phases and what one diagnostic holds are unchanged | Decided by the owner, 2 January 2027. The `wf/v1` compiler reports the list since item 47 of the work list, with its own codes and order. No contract files, no acceptance vectors |
| ADR 008, layering | [`design/release-gates/ADR-008-layering.md`](../design/release-gates/ADR-008-layering.md) | The snapshot puts case and human tasks above the kernel and joins them to it through the Bridge. This revision keeps that separation and makes it a boundary between packages in one process: an orchestration core that is always installed, and a process management module and an AI module that are optional. A module's handler runs in the core's transaction. A Domain Pack sits on the core and declares the modules it needs. Changes the split of the scope decisions below: strict approval checks and responsibility assignment leave the engine for the process management module | Accepted by the owner, 1 January 2027. No code |
| ADR 006, several sites | [`design/release-gates/ADR-006-multi-site-deployment.md`](../design/release-gates/ADR-006-multi-site-deployment.md) | Adds a design the snapshot does not have. One complete Tessora per site. A site's NATS is a leaf node of the global super-cluster with its own JetStream domain. Cross-site messages use the `tsx.v1` prefix and are signed. Local subjects are unchanged | Accepted by the owner, 31 December 2026. No code |
| ADR 005, worker Runtime modes | [`design/release-gates/ADR-005-worker-runtime-modes.md`](../design/release-gates/ADR-005-worker-runtime-modes.md) | The worker calls the Runtime over REST. Embedded mode is allowed for the Go SDK. Heartbeat is optional. The sidecar offers a status query, two separate health checks and a grace period before shutdown. The Runtime-calls-handler interface is deferred | Accepted by the owner. No contract files, no code |
| Scope decisions | [`docs/architecture.md`](../docs/architecture.md#scope-decisions-of-30-december-2026) | The running line is the base. The business-workflow capabilities are kept but split between engine and plugin. Outside witnessing, signed approval receipts and offline audit tooling are not built. Release signing is CI only | Decided by the owner. Code unchanged |
| Edition 0.6.3 candidate | [`profiles/edition-0.6.3`](../profiles/edition-0.6.3), [ADR 004](../design/release-gates/ADR-004-fixture-reissue.md) | Reissues the test corpus and its signatures | Local candidate, not release eligible |
| Edition 0.6.2 candidate | [`profiles/edition-0.6.2`](../profiles/edition-0.6.2), [ADR 003](../design/release-gates/ADR-003-candidate-edition.md), [ADR 001](../design/release-gates/ADR-001-confirm-before-claim.md), [ADR 002](../design/release-gates/ADR-002-legacy-api.md) | One tied history order, and the development client contract | Local candidate, not release eligible |

A new revision is a new record or edition beside the snapshot. When several revisions
have settled, they should be consolidated into one new edition with contract files and
acceptance vectors. That edition does not exist yet.

## Core documents

All under `tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/`.

| Subject | Documents |
|---|---|
| Boundaries and authority | [architecture](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/architecture.md), [authority](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md), [contract corrections](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/contract-corrections.md), [contract integrity](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/contract-integrity.md), [compatibility](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/compatibility.md) |
| Kernel and execution | [runtime](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md), [transitions](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md), [execution](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution.md), [distributed](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/distributed.md) |
| Worker plane | [execution plane](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [Runtime wire](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [transport](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [Runtime controls](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-controls.md), [delivery](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/delivery.md) |
| State | [persistence](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/persistence.md), [storage](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/storage.md), SQL `001` to `007` in the same directory |
| Effects and recovery | [effects](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/effects.md), [recovery](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/recovery.md), [conformance](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/conformance.md) |
| Identity and security | [identity contract](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/identity-contract.md), [authorization](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authorization.md), [security](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/security.md), [trust](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/trust.md), [hardening](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/hardening.md) |
| Authoring | [authoring](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md), [simulation](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/simulation.md) |
| Operations | [operations](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/operations.md), [maintenance](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/maintenance.md), [fixture generation](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/fixture-generation.md) |
| Bridge | [specification](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/bridge/specification.md) |

## Profile documents

All under `tessora-0.6.1/spec/`.

| Profile | Documents |
|---|---|
| Business workflows (m2) | [architecture](tessora-0.6.1/spec/docs/architecture.md), [business DSL](tessora-0.6.1/spec/docs/business.md), [human tasks](tessora-0.6.1/spec/docs/human.md), [decisions](tessora-0.6.1/spec/docs/decision.md), [lifecycle](tessora-0.6.1/spec/docs/lifecycle.md), [queries](tessora-0.6.1/spec/docs/queries.md), [persistence](tessora-0.6.1/spec/docs/persistence.md), [operations](tessora-0.6.1/spec/docs/operations.md), [identity API](tessora-0.6.1/spec/docs/identity-api.md) |
| Agents and governance (m2) | [agent](tessora-0.6.1/spec/docs/agent.md), [governance](tessora-0.6.1/spec/docs/governance.md), [accounting](tessora-0.6.1/spec/docs/accounting.md), [settlement](tessora-0.6.1/spec/docs/settlement.md), [privacy](tessora-0.6.1/spec/docs/privacy.md) |
| Registry | [architecture](tessora-0.6.1/spec/registry/docs/architecture.md), [specification](tessora-0.6.1/spec/registry/docs/specification.md) |
| Dynamic planning | [architecture](tessora-0.6.1/spec/dynamic/docs/architecture.md), [specification](tessora-0.6.1/spec/dynamic/docs/specification.md) |
| Integrity | [execution](tessora-0.6.1/spec/integrity/docs/execution.md), [operations](tessora-0.6.1/spec/integrity/docs/operations.md) |
| Engineering | [architecture](tessora-0.6.1/spec/engineering/docs/architecture.md), [execution](tessora-0.6.1/spec/engineering/docs/execution.md), [operations](tessora-0.6.1/spec/engineering/docs/operations.md) |
| Reference application | [procurement walkthrough](tessora-0.6.1/spec/applications/procurement/walkthrough.md) |

Contracts, schemas, fixtures and acceptance vectors for each profile are listed in
[`SPEC-INDEX.md`](tessora-0.6.1/SPEC-INDEX.md).
