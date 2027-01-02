# Design records

Everything here records what was designed for, built on or measured against this
repository. None of it overrides the [specification](../spec/README.md). See the
[documentation map](../docs/README.md) for the order of authority. Files keep their
original paths because tests and checksum manifests refer to them.

| Path | Contents | Line |
|---|---|---|
| [`backlog.md`](backlog.md) | Chronological evidence log, K01 onward. An evidence record, no longer a work queue (see [AGENTS.md](../AGENTS.md)) | both |
| [`protocol.md`](protocol.md), [`extensions.md`](extensions.md), [`kernel.sql`](kernel.sql) | Defaults and contracts of the `wf/v1` line, and the M1 schema | `wf/v1` |
| [`b01-access.md`](b01-access.md) to [`b05-agents.md`](b05-agents.md), [`domain-packs.md`](domain-packs.md) | Setup and checks for the B01 to B05 fixtures and Domain Packs | `wf/v1` |
| [`r01-studio.md`](r01-studio.md), [`r02-assistant.md`](r02-assistant.md), [`r03-operations.md`](r03-operations.md) | Studio, assistant and staging operations | `wf/v1` |
| [`studio/`](studio/README.md) | Studio visual design handoffs v0.3 to v0.9 | `wf/v1` |
| [`stabilization/`](stabilization/README.md) | One record per product release, 0.6.4 to 0.48.0 | `wf/v1` |
| [`phase1/`](phase1/Gap-Analysis.md) to [`phase6/`](phase6/Operations.md) | Evidence for the v0.6.1 plan, Phases 1 to 6, built in isolation from the server | specification |
| [`release-gates/`](release-gates/Verification.md) | Edition verification, ADR 001 to 009, issuer procedures for the 0.6.2 and 0.6.3 candidates | specification |

## Phase reports

| Phase | Report | Scope |
|---|---|---|
| 1 | [Gap analysis](phase1/Gap-Analysis.md), [offline verification](phase1/Verification.md) | 18-workstream plan, route parity, offline verifier |
| 2 | [W09 foundation](phase2/W09.md), [applications](phase2/Applications.md) | Frozen reader, pure fork, example separation |
| 3 | [Execution](phase3/Execution.md) | Signed NATS RPC, broker recovery, local handler, in tests only |
| 4 | [Integrity](phase4/Integrity.md) | Bridge gates, isolated M2 store |
| 5 | [Authoring](phase5/Authoring.md) | Typed dataflow, Host preparation, model recovery |
| 6 | [Operations](phase6/Operations.md) | Audit, workload recovery, fenced rollback, seven-suite verifier |

The phase assignment that produced these reports is retired. They remain the evidence
for the isolated specification line described in
[implementation status](../docs/implementation-status.md).

## Decisions recorded here

| ADR | Decision |
|---|---|
| [ADR 001](release-gates/ADR-001-confirm-before-claim.md) | Confirm before claim in one tied history schedule |
| [ADR 002](release-gates/ADR-002-legacy-api.md) | Version the supported legacy API |
| [ADR 003](release-gates/ADR-003-candidate-edition.md) | Specification 0.6.2 candidate |
| [ADR 004](release-gates/ADR-004-fixture-reissue.md) | Reissue the test corpus for 0.6.3 |
| [ADR 005](release-gates/ADR-005-worker-runtime-modes.md) | Sidecar and embedded Runtime modes, worker calls the sidecar over REST. Revises 0.6.1. Its contract is the next row |
| [ADR 006](release-gates/ADR-006-multi-site-deployment.md) | Several sites joined by a global NATS: one complete Tessora per site, leaf nodes with their own JetStream domain, cross-site work as a call between workflows. Accepted by the owner, 31 December 2026. No code |
| [ADR 007](release-gates/ADR-007-worker-http-retired.md) | The worker HTTP binding is retired: `claimWorkerTask`, `renewWorkerTask`, `claimAgent` and `completeAgent` are unmounted, and the supported API profile is `legacy-supported-v4` with 39 operations |
| [ADR 008](release-gates/ADR-008-layering.md) | Layering: an orchestration core that is always installed, with process management (approval, cases, incident review, accountability) and agents as optional modules in the same process. Domain Packs sit on the core. Revises owner decision D10. No code yet |
| [ADR 009](release-gates/ADR-009-diagnostic-list.md) | A source's diagnostics are a list: every error in a field of a node's `bind`, up to 100, then the error of another kind that ended validation. Revises one sentence of authoring in 0.6.1. Decided by the owner, 2 January 2027. The `wf/v1` compiler does it since item 47 |
| [Worker Runtime contract](runtime-contract.md) | The local REST interface and the Runtime protocol over NATS that ADR 005 left open. The Controller's side of the protocol is implemented, the Runtime and the local interface are not |

These numbers are local to `design/release-gates`. They are unrelated to ADR-01 to
ADR-10 of the removed 0.1 design kit and to ADR 042,
045 and 047 in the specification.
