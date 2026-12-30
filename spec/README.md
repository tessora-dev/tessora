# Tessora specification

`tessora-0.6.1/` is the **v0.6.1 Consolidated Edition**, copied byte for byte from
`Tessora-v0.6.1-Consolidated.zip` as attached to
[issue #1](https://github.com/tessora-dev/tessora/issues/1). It is the current design
baseline for this repository. Until this directory was added, the specification lived only in
that attachment, so repository documents drifted from it. See
[the documentation map](../docs/README.md) for the order of authority and
[implementation status](../docs/implementation-status.md) for how far `main` is from it.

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

## Layers

| Layer | Path | Role |
|---|---|---|
| Frozen core and Bridge, 0.4.7 Errata 2 | `tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/` | Kernel, native Runtime, NATS wire, storage and recovery contracts. Governs its own scope within this edition. |
| 0.6.0 profiles | `tessora-0.6.1/spec/` (`docs`, `registry`, `dynamic`, `integrity`, `engineering`) | Business workflows, registry, dynamic planning, integrity and engineering rules on top of the frozen core. |
| v0.6.1 handoff | `tessora-0.6.1/*.md`, `*.json` | Review of this repository at `d06cdbb` and the 18-workstream plan. Planning and status, no new contract. |
| 0.6.2 and 0.6.3 candidates | [`profiles/edition-0.6.2`](../profiles/edition-0.6.2), [`profiles/edition-0.6.3`](../profiles/edition-0.6.3) | Deltas over this ZIP. They change one tied history order, the development client contract and the test signatures. Nothing else. |

## Where to start

| Question | Document |
|---|---|
| What is the target architecture? | [ARCHITECTURE.md](tessora-0.6.1/ARCHITECTURE.md), then [frozen architecture](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/architecture.md) |
| Which decisions are settled? | [DECISIONS.md](tessora-0.6.1/DECISIONS.md), [contract authority](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md) |
| How do workers talk to the control plane? | [Execution plane, ADR 042](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [Runtime wire](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [transport](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [`nats-topology.json`](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json), [`nats-operations.json`](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json) |
| What are the task and run transitions? | [Transitions](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md), [runtime](tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md) |
| Where is everything else? | [SPEC-INDEX.md](tessora-0.6.1/SPEC-INDEX.md) |
| What was planned for this repository? | [Gap-Analysis.md](tessora-0.6.1/Gap-Analysis.md), [AI-Development-Plan.md](tessora-0.6.1/AI-Development-Plan.md), [ROADMAP.md](tessora-0.6.1/ROADMAP.md) |

The handoff files inside the package describe the repository as it was on
19 December 2026. For the current state use
[implementation status](../docs/implementation-status.md).
