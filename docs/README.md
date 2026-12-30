# Documentation map

This repository holds three kinds of documents that were written at different times and
do not always agree. This page says which one to trust for what.

## Order of authority

1. **Explicit owner decisions**, and the rules that protect tenant boundaries,
   transaction evidence and payment safety.
2. **The specification** in [`spec/`](../spec/README.md), the current design baseline.
   Within it the 0.4.7 Errata 2 core governs its own scope and the 0.6.0 profiles
   govern what they add. The 0.6.2 and 0.6.3 candidates in [`profiles/`](../profiles)
   change only what [ADR 003](../design/release-gates/ADR-003-candidate-edition.md) and
   [ADR 004](../design/release-gates/ADR-004-fixture-reissue.md) list.
   [ADR 005](../design/release-gates/ADR-005-worker-runtime-modes.md) revises the worker
   Runtime modes and the local worker interface, and governs those points.
3. **Machine contracts of the running `wf/v1` line** in [`contracts/`](../contracts) and
   [`profiles/`](../profiles). They define the wire shapes that existing clients and
   stored runs use today. They do not override the specification as a target.
4. **The 0.1 baseline chapters** below and [`design/protocol.md`](../design/protocol.md),
   [`design/extensions.md`](../design/extensions.md). They explain the `wf/v1` line. Where
   a chapter disagrees with the specification, treat the chapter as the older text.
5. **Records** under [`design/`](../design/README.md). They say what was built and
   measured. A record never changes a contract.

**The design is under review.** On 30 December 2026 the owner withdrew the earlier
instruction that the 0.4.7 Errata 2 core and Bridge may never change, and asked for the
whole architecture to be confirmed again. The specification is therefore the baseline
to review, not an immutable rule. When code, a chapter and the specification disagree,
record the difference in [implementation status](implementation-status.md). The owner
decides whether the design or the code changes. A revision to the design becomes a new
edition beside the 0.6.1 snapshot.

A deliberate incompatible change to a running contract still needs a new major profile,
a migration path, an ADR and tests for old runs. Do not resolve a conflict by loosening
a test.

## Two code lines

`main` contains two implementations side by side.
[Implementation status](implementation-status.md) has the detail.

| Line | What it is | Where |
|---|---|---|
| `wf/v1` line | Everything the server, control plane and workers actually run. Grew from the 0.1 baseline through releases 0.7.0 to 0.48.0. | `cmd/server`, `cmd/control`, `cmd/worker`, `cmd/pack-worker`, `internal/{kernel,store,transport,compiler,registry,policy,studio}`, `sdk/go` |
| Specification line | The frozen kernel, Bridge, native NATS Runtime and 0.6.0 profiles, built in isolation during Phases 2 to 6. No server or worker binary uses it. | `internal/{shadow,native,m2,dataflow,floweditor,verify}`, `sdk/go/native`, `cmd/tessora verify`, `cmd/m2-migrate` |

## Two version lines

| Numbers | Meaning | Index |
|---|---|---|
| 0.4.7 Errata 2, 0.6.0, 0.6.1, 0.6.2, 0.6.3 | Specification editions | [`spec/README.md`](../spec/README.md), [`design/release-gates/`](../design/release-gates) |
| 0.6.4, then 0.7.0 to 0.48.0 | Product releases of the `wf/v1` line | [CHANGELOG.md](../CHANGELOG.md), [release records](../design/stabilization/README.md) |

A product release number says nothing about conformance to a specification edition.

## Where things are

| You need | Read |
|---|---|
| The target design | [`spec/README.md`](../spec/README.md) |
| How far `main` is from the target | [Implementation status](implementation-status.md) |
| Rules for coding agents | [`AGENTS.md`](../AGENTS.md), and [`internal/AGENTS.md`](../internal/AGENTS.md) for Studio work |
| What each release added | [CHANGELOG.md](../CHANGELOG.md) |
| Evidence, phase reports, release gates, Studio design | [`design/README.md`](../design/README.md) |
| Example applications | [`examples/README.md`](../examples/README.md) |
| How a release candidate is verified | [Release verification](../design/release-gates/Verification.md) |

## 0.1 baseline chapters

Each chapter opens with a status line and links to the specification documents that
cover the same subject. **Superseded** means do not design from it. **Partly superseded**
means named statements are out of date. **Baseline** means it describes the `wf/v1`
line and has not been compared line by line with the specification, so check the linked
target before relying on it.

| # | Chapter | Status |
|---|---|---|
| 1 | [Product scope and release gates](01-product-scope-and-release-gates.md) | Baseline |
| 2 | [Architecture decisions](02-architecture-decisions.md) | Partly superseded |
| 3 | [System boundaries and data paths](03-system-boundaries-and-data-paths.md) | Partly superseded |
| 4 | [Domain ownership and identifiers](04-domain-ownership-and-identifiers.md) | Baseline |
| 5 | [Workflow language and compiler](05-workflow-language-and-compiler.md) | Baseline |
| 6 | [Data contracts and expressions](06-data-contracts-and-expressions.md) | Baseline |
| 7 | [Token execution and joins](07-token-execution-and-joins.md) | Baseline |
| 8 | [State machines and ownership](08-state-machines-and-ownership.md) | Partly superseded |
| 9 | [Persistence and consistency](09-persistence-and-consistency.md) | Baseline |
| 10 | [NATS and worker protocol](10-nats-and-worker-protocol.md) | Superseded |
| 11 | [External effects and recovery](11-external-effects-and-recovery.md) | Baseline |
| 12 | [Context, artifacts and lineage](12-context-artifacts-and-lineage.md) | Baseline |
| 13 | [Identity and policy enforcement](13-identity-and-policy-enforcement.md) | Baseline |
| 14 | [Human work and approvals](14-human-work-and-approvals.md) | Baseline |
| 15 | [Decisions and transaction evidence](15-decisions-and-transaction-evidence.md) | Baseline |
| 16 | [Capability development and distribution](16-capability-development-and-distribution.md) | Baseline |
| 17 | [Scheduling and admission control](17-scheduling-and-admission-control.md) | Baseline |
| 18 | [Agent runtime and cost controls](18-agent-runtime-and-cost-controls.md) | Baseline |
| 19 | [Authoring, editor and import](19-authoring-editor-and-import.md) | Baseline |
| 20 | [Procurement reference scenario](20-procurement-reference-scenario.md) | Moved to `examples/procurement` |
| 21 | [Procurement service boundaries](21-procurement-service-boundaries.md) | Moved to `examples/procurement` |
| 22 | [APIs and integration boundaries](22-apis-and-integration-boundaries.md) | Partly superseded |
| 23 | [Observability and operations](23-observability-and-operations.md) | Baseline |
| 24 | [Deployment and upgrades](24-deployment-and-upgrades.md) | Baseline |
| 25 | [Incident and disaster recovery runbook](25-incident-and-disaster-recovery-runbook.md) | Baseline |
| 26 | [Verification and release evidence](26-verification-and-release-evidence.md) | Baseline |
| 27 | [Implementation handoff](27-implementation-handoff.md) | Superseded |
| 28 | [References and interpretation](28-references-and-interpretation.md) | Baseline |

[`Tessora-Handbook.pdf`](Tessora-Handbook.pdf) is a rendering of the baseline. It
does not carry the status lines.

## Known stale artifacts

- The root [`SHA256SUMS`](../SHA256SUMS) lists the original 0.1 distribution. Many
  listed files have since been edited, so `sha256sum -c SHA256SUMS` fails. It is kept
  as a historical record until the owner decides whether to reissue or remove it
  ([#18](https://github.com/tessora-dev/tessora/issues/18)).
- Manifests under `design/phase*/` and `design/release-gates/` pin files at the commits
  they name. They are not expected to match the current tree.

## Keeping this honest

Run `python3 tests/check_docs.py`. It checks the vendored specification against its
pinned manifests, and every relative link in the maintained documents. When a change
closes or opens a gap against the specification, update
[implementation status](implementation-status.md) in the same pull request.
