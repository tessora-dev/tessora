# Roadmap and acceptance gates

**Current assignment** — [Issue #1](https://github.com/tessora-dev/tessora/issues/1) covers Wave A only. Update the entire plan against the checkout, then implement the two Phase 1 deliverables. Keep later work in the backlog.

| Wave | Delivery | Release evidence |
|---|---|---|
| A | W06, refreshed W08, W01 offline inputs, offline W07 | Route parity and provenance, independent mutations and deterministic verifier reports |
| B | W09 foundation and versioned kernel readers | Command identity, fork replay and old-reader compatibility |
| C | W11, service identity slice of W12, W10 | Scoped RPC, capacity, cancellation and ambiguous-write drills |
| D | W09 Bridge closure, W04, human authority in W12, W03 and W13 | BR01 through BR06, scoped roles and sibling budget races |
| E | W02, W05, W14, W15 | Typed provenance, Host expiry, editor round trip and governed execution |
| F | W16, W17, W18, full W07 | Independent observations, measured load, restore and rollback |

Start telemetry with each slice. W07 offline gates later development while full integration gates release. W09 foundation unblocks broker reconciliation before Bridge closure. Use the frozen [readiness graph](spec/frozen/tessora-0.4.7-errata-2/planning/readiness.json) for internal dependencies.

## Dependency-safe reading order

| ID | Workstream | Requires | Gates |
|---|---|---|---|
| W06 | Release Manifest Consolidation | Baseline | C414, C415 |
| W01 | v0.5.5 Review Resolution | W06 | C394, C395 |
| W08 | Existing GitHub Implementation Gap Analysis | W06 | C418, C419 |
| W07 | Executable Contract Verifier | W06, W08, W01 | C416, C417 |
| W09 | Kernel Implementation Reconciliation | W07, W08 | C420, C421 |
| W04 | Database Integrity Hardening | W09 | C401, C402, C403, C404, C405, C406, C407, C408, C409 |
| W11 | NATS Integration & Recovery | W09 | C424, C425 |
| W12 | Identity & Authorization Integration | W09 | C426, C427 |
| W03 | Hierarchical Budget Enforcement | W04 | C398, C399, C400 |
| W10 | Worker SDK & Runtime | W09, W11, W12 | C422, C423 |
| W13 | Capability Registry | W12 | C428, C429 |
| W16 | Observability & Explainability | W04, W11, W12 | C434, C435 |
| W02 | Typed Dataflow & Artifact References | W09, W13 | C396, C397 |
| W05 | Host Preparation & Lifecycle | W03, W12, W13 | C410, C411, C412, C413 |
| W14 | Visual Workflow Editor & DSL Round-trip | W02 | C430, C431 |
| W15 | AI Agent Runtime & Governance | W02, W03, W05, W10, W12, W13 | C432, C433 |
| W17 | Performance & Concurrency Benchmark | W15, W16 | C436, C437 |
| W18 | Migration & Deployment Strategy | W14, W17 | C438, C439 |

[Work cards](AI-Development-Plan.md) · [Machine register](tickets.json) · [Gate definitions](spec/engineering/acceptance/scenarios.json)
