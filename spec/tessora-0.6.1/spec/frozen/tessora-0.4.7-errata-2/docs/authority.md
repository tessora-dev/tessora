# Contract authority and scope

**ADR 045.** Tessora is a domain-neutral distributed workflow orchestration platform. Its kernel must not contain business-domain-specific entities, rules or storage dependencies.

| Decision | Normative source | Machine contracts |
|---|---|---|
| Errata 1 shared types, diagnostics, lookup guards and future versions | contract-integrity.md and planning/errata-1.md | component-map, error-registry, 007 and core-freeze |
| Incident settlement, adoption and lookup bounds | recovery.md | recovery-policy, recovery-evidence, adoption-command, incident-command, 007 |
| Virtual time and external observations | simulation.md | intervention-schedule, observation-log, golden-matrix |
| Protected fixture and regeneration | conformance.md and fixture-generation.md | fixture-dependencies, cross-contract-invariants and golden-matrix |
| Holds, partitioning and credential outages | maintenance.md | retention-hold, retention-scan, credential-policy, maintenance-policy and 006–007 |
| Publication, identity and capabilities | authoring, trust, identity-contract, security and distributed | workflow, capability, release-lock, feature-profile, identity and signed envelopes |
| Effects, evidence and resource versions | effects and authorization | effect-intent, effect-begin, operation, assertion, signed-approval, extension-manifest and 001/006 |
| Execution and deployment | execution, execution-plane and runtime-wire | runtime, worker-set, nats-topology, nats-operations, local.proto and OpenAPI |
| Replay, retention, admission, locks and SLOs | operations and delivery | replay-matrix, pulse-head, broker-session, retention-hold, runtime-desired and 006–007 |
| Replay semantics | transitions, distributed and contract-corrections | history-event and event-catalog for profile 3 |
| Recovery, roles and integration | persistence, storage and compatibility | cumulative DDL, permission matrix and authority matrix |
| Evidence | acceptance/verifier.md and planning/decisions.md | controls, scenarios and gate mapping |

Errata 1 controls the corrected contract projections and acceptance evidence. ADR 047 in planning/release-047.md freezes this edition. Recovery and simulation rules in the rows above supersede earlier overlapping examples and defaults. Manual incident operations are administrative controls in M1. Human workflow nodes remain deferred. Use the named machine contracts for shape and the topic owners for behavior. Fail closed on disagreement. Operational rules apply to every inherited path. Historical review decisions, older test descriptions and planning/history are evidence of design evolution only. Read applications/* solely for an explicitly enabled package. An extension cannot change default semantics, widen grants or migrate core storage. The core registry uses issuer and capability contracts without a required external identity product.

M1 implements the fork, bounded map and a sandboxed generic write fixture. Ordinary human, agent and live external execution remain disabled until their separate gates. A release for an earlier interpreter never implies that its execution transport, evidence or grants are valid under a new profile.
