# Documentation map

Start with [architecture](architecture.md). It is the current design in one place and
links every topic to its authority.

## Order of authority

1. **Explicit owner decisions**, and the rules that protect tenant boundaries,
   transaction evidence and payment safety.
2. **The specification and its revisions.** [`spec/`](../spec/README.md) holds the 0.6.1
   snapshot and lists the revisions that change it. The newest accepted one is
   [ADR 005](../design/release-gates/ADR-005-worker-runtime-modes.md) on the worker plane.
   [ADR 006](../design/release-gates/ADR-006-multi-site-deployment.md) on several sites is
   proposed and waits for the owner's review.
3. **Machine contracts of the running `wf/v1` line** in [`contracts/`](../contracts) and
   [`profiles/`](../profiles), with their notes in [`design/protocol.md`](../design/protocol.md)
   and [`design/extensions.md`](../design/extensions.md). They define the wire shapes that
   existing clients and stored runs use today. They are not the target.
4. **Records** under [`design/`](../design/README.md). They say what was built and
   measured. A record never changes a contract.

**The design is under review.** On 30 December 2026 the owner withdrew the earlier
instruction that the 0.4.7 Errata 2 core and Bridge may never change, and asked for the
whole architecture to be confirmed again. The specification is therefore the baseline
to review, not an immutable rule. When code and the specification disagree, record the
difference in [implementation status](implementation-status.md). The owner decides
whether the design or the code changes. A revision to the design becomes a new edition
beside the 0.6.1 snapshot.

A deliberate incompatible change to a running contract still needs a new major profile,
a migration path, an ADR and tests for old runs. Do not resolve a conflict by loosening
a test.

## Two code lines

`main` contains two implementations side by side.
[Implementation status](implementation-status.md) has the detail.

| Line | What it is | Where |
|---|---|---|
| `wf/v1` line | Everything the server, control plane and workers actually run. Grew from the 0.1 baseline through releases 0.7.0 to 0.48.0. | `cmd/server`, `cmd/control`, `cmd/worker`, `cmd/pack-worker`, `internal/{kernel,store,transport,compiler,registry,policy,studio}`, `sdk/go` |
| Specification line | The frozen kernel, Bridge, native NATS Runtime and 0.6.0 profiles, built in isolation during Phases 2 to 6. No server or worker binary uses it. The kernel and Bridge simulation (`internal/shadow`) and the M2 services (`internal/m2`) are removed. | `internal/{native,dataflow,floweditor,verify}`, `sdk/go/native`, `cmd/tessora verify` |

**Direction, decided 30 December 2026.** The `wf/v1` line is the base that Tessora evolves
from. `internal/shadow` and `internal/m2` are removed. `internal/dataflow` is to be retired and is
still in the tree. See [scope decisions](architecture.md#scope-decisions-of-30-december-2026).

## Two version lines

| Numbers | Meaning | Index |
|---|---|---|
| 0.4.7 Errata 2, 0.6.0, 0.6.1, 0.6.2, 0.6.3 | Specification editions | [`spec/README.md`](../spec/README.md), [`design/release-gates/`](../design/release-gates) |
| 0.6.4, then 0.7.0 to 0.48.0 | Product releases of the `wf/v1` line | [CHANGELOG.md](../CHANGELOG.md), [release records](../design/stabilization/README.md) |

A product release number says nothing about conformance to a specification edition.

## Where things are

| You need | Read |
|---|---|
| The current design in one place | [Architecture](architecture.md) |
| The specification and its revisions | [`spec/README.md`](../spec/README.md) |
| How far `main` is from the target | [Implementation status](implementation-status.md) |
| Rules for coding agents | [`AGENTS.md`](../AGENTS.md), and [`internal/AGENTS.md`](../internal/AGENTS.md) for Studio work |
| What each release added | [CHANGELOG.md](../CHANGELOG.md) |
| Evidence, phase reports, release gates, Studio design | [`design/README.md`](../design/README.md) |
| Example applications | [`examples/README.md`](../examples/README.md) |
| How a release candidate is verified | [Release verification](../design/release-gates/Verification.md) |

## What was removed

On 30 December 2026 the owner asked for out-of-date documents to be removed. They remain
in the git history before that date.

- The 28 chapters of the 0.1 design kit, `docs/01-…` to `docs/28-…`, and
  `docs/Tessora-Handbook.pdf`. The specification covers every subject they covered, and
  [architecture](architecture.md#design-by-topic) lists where.
- The root `SHA256SUMS`. It listed the 0.1 distribution and had not matched the tree
  for many releases.

Manifests under `design/phase*/` and `design/release-gates/` pin files at the commits
they name. They are records and are not expected to match the current tree.

## Keeping this honest

Run `python3 tests/check_docs.py`. It checks the vendored specification against its
pinned manifests, and every relative link in the maintained documents. When a change
closes or opens a gap against the specification, update
[implementation status](implementation-status.md) in the same pull request.
