# Specification index

All links resolve after one extraction. For a complete path and digest list use [the design manifest](spec/SHA256SUMS). For package-wide coverage use [the distribution manifest](SHA256SUMS).

## Contract families

| Area | Primary references |
|---|---|
| Frozen core and Bridge | [Release](spec/frozen/tessora-0.4.7-errata-2/README.md), [Bridge gates](spec/frozen/tessora-0.4.7-errata-2/bridge/acceptance.json), [NATS catalog](spec/frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json) |
| Business workflows | [Architecture](spec/docs/architecture.md), [human work](spec/docs/human.md), [decisions](spec/docs/decision.md), [business DSL](spec/docs/business.md) |
| Agents and governance | [Agent](spec/docs/agent.md), [governance](spec/docs/governance.md), [privacy](spec/docs/privacy.md), [accounting](spec/docs/accounting.md) |
| Registry and dynamic planning | [Bindings](spec/registry/docs/specification.md), [admission](spec/dynamic/docs/specification.md) |
| Cross-profile integrity | [Execution](spec/integrity/docs/execution.md), [operations](spec/integrity/docs/operations.md) |
| Engineering | [Architecture](spec/engineering/docs/architecture.md), [dataflow and budgets](spec/engineering/docs/execution.md), [rollout](spec/engineering/docs/operations.md) |
| Reference applications | [Procurement walkthrough](spec/applications/procurement/walkthrough.md), [payment API](spec/frozen/tessora-0.4.7-errata-2/applications/payment/openapi.json) |

## Five profile suites

| Profile | OpenAPI | Authority | Fixtures | Scenarios | Negatives | Goldens |
|---|---|---|---|---|---|---|
| m2 | [API](spec/contracts/openapi.json) | [30 operations](spec/contracts/authority.json) | [Controls](spec/acceptance/positive-controls.json) | [98 cases](spec/acceptance/scenarios.json) | [49 negative](spec/acceptance/negative.json) | [21 histories](spec/acceptance/golden-matrix.json) |
| registry | [API](spec/registry/contracts/openapi.json) | [8 operations](spec/registry/contracts/authority.json) | [Controls](spec/registry/acceptance/controls.json) | [20 cases](spec/registry/acceptance/scenarios.json) | [10 negative](spec/registry/acceptance/negative.json) | [4 histories](spec/registry/acceptance/golden-matrix.json) |
| dynamic | [API](spec/dynamic/contracts/openapi.json) | [10 operations](spec/dynamic/contracts/authority.json) | [Controls](spec/dynamic/acceptance/controls.json) | [24 cases](spec/dynamic/acceptance/scenarios.json) | [13 negative](spec/dynamic/acceptance/negative.json) | [5 histories](spec/dynamic/acceptance/golden-matrix.json) |
| integrity | [API](spec/integrity/contracts/openapi.json) | [14 operations](spec/integrity/contracts/authority.json) | [Controls](spec/integrity/acceptance/controls.json) | [24 cases](spec/integrity/acceptance/scenarios.json) | [9 negative](spec/integrity/acceptance/negative.json) | [8 histories](spec/integrity/acceptance/golden-matrix.json) |
| engineering | [API](spec/engineering/contracts/openapi.json) | [7 operations](spec/engineering/contracts/authority.json) | [Controls](spec/engineering/acceptance/controls.json) | [46 cases](spec/engineering/acceptance/scenarios.json) | [13 negative](spec/engineering/acceptance/negative.json) | [8 histories](spec/engineering/acceptance/golden-matrix.json) |

## Installation references

Use the exact order below on a fresh profile store. Core DDL belongs to a separate installation. These references do not authorize running migrations.

1. [storage/050-profile.sql](spec/storage/050-profile.sql)
2. [registry/storage/053-registry.sql](spec/registry/storage/053-registry.sql)
3. [dynamic/storage/054-dynamic.sql](spec/dynamic/storage/054-dynamic.sql)
4. [storage/055-integrity.sql](spec/storage/055-integrity.sql)
5. [storage/060-engineering.sql](spec/storage/060-engineering.sql)

## All OpenAPI documents

- [contracts/openapi.json](spec/contracts/openapi.json)
- [dynamic/contracts/openapi.json](spec/dynamic/contracts/openapi.json)
- [engineering/contracts/openapi.json](spec/engineering/contracts/openapi.json)
- [frozen/tessora-0.4.7-errata-2/applications/payment/openapi.json](spec/frozen/tessora-0.4.7-errata-2/applications/payment/openapi.json)
- [frozen/tessora-0.4.7-errata-2/applications/procurement/openapi.json](spec/frozen/tessora-0.4.7-errata-2/applications/procurement/openapi.json)
- [frozen/tessora-0.4.7-errata-2/bridge/openapi.json](spec/frozen/tessora-0.4.7-errata-2/bridge/openapi.json)
- [frozen/tessora-0.4.7-errata-2/contracts/conductor.openapi.json](spec/frozen/tessora-0.4.7-errata-2/contracts/conductor.openapi.json)
- [frozen/tessora-0.4.7-errata-2/contracts/gateway.openapi.json](spec/frozen/tessora-0.4.7-errata-2/contracts/gateway.openapi.json)
- [frozen/tessora-0.4.7-errata-2/contracts/local.openapi.json](spec/frozen/tessora-0.4.7-errata-2/contracts/local.openapi.json)
- [frozen/tessora-0.4.7-errata-2/contracts/openapi.json](spec/frozen/tessora-0.4.7-errata-2/contracts/openapi.json)
- [integrity/contracts/openapi.json](spec/integrity/contracts/openapi.json)
- [registry/contracts/openapi.json](spec/registry/contracts/openapi.json)

## English chapters and handoffs

- [README.md](spec/README.md)
- [acceptance/verifier.md](spec/acceptance/verifier.md)
- [applications/procurement/walkthrough.md](spec/applications/procurement/walkthrough.md)
- [docs/accounting.md](spec/docs/accounting.md)
- [docs/agent.md](spec/docs/agent.md)
- [docs/architecture.md](spec/docs/architecture.md)
- [docs/business.md](spec/docs/business.md)
- [docs/decision.md](spec/docs/decision.md)
- [docs/governance.md](spec/docs/governance.md)
- [docs/human.md](spec/docs/human.md)
- [docs/identity-api.md](spec/docs/identity-api.md)
- [docs/lifecycle.md](spec/docs/lifecycle.md)
- [docs/operations.md](spec/docs/operations.md)
- [docs/persistence.md](spec/docs/persistence.md)
- [docs/privacy.md](spec/docs/privacy.md)
- [docs/queries.md](spec/docs/queries.md)
- [docs/settlement.md](spec/docs/settlement.md)
- [dynamic/acceptance/verifier.md](spec/dynamic/acceptance/verifier.md)
- [dynamic/docs/architecture.md](spec/dynamic/docs/architecture.md)
- [dynamic/docs/specification.md](spec/dynamic/docs/specification.md)
- [engineering/acceptance/verifier.md](spec/engineering/acceptance/verifier.md)
- [engineering/docs/architecture.md](spec/engineering/docs/architecture.md)
- [engineering/docs/execution.md](spec/engineering/docs/execution.md)
- [engineering/docs/operations.md](spec/engineering/docs/operations.md)
- [frozen/tessora-0.4.7-errata-2/README.md](spec/frozen/tessora-0.4.7-errata-2/README.md)
- [frozen/tessora-0.4.7-errata-2/acceptance/oracles.md](spec/frozen/tessora-0.4.7-errata-2/acceptance/oracles.md)
- [frozen/tessora-0.4.7-errata-2/acceptance/verifier.md](spec/frozen/tessora-0.4.7-errata-2/acceptance/verifier.md)
- [frozen/tessora-0.4.7-errata-2/applications/infrastructure/README.md](spec/frozen/tessora-0.4.7-errata-2/applications/infrastructure/README.md)
- [frozen/tessora-0.4.7-errata-2/applications/payment/README.md](spec/frozen/tessora-0.4.7-errata-2/applications/payment/README.md)
- [frozen/tessora-0.4.7-errata-2/applications/payment/legacy/evidence.md](spec/frozen/tessora-0.4.7-errata-2/applications/payment/legacy/evidence.md)
- [frozen/tessora-0.4.7-errata-2/applications/procurement/case.md](spec/frozen/tessora-0.4.7-errata-2/applications/procurement/case.md)
- [frozen/tessora-0.4.7-errata-2/applications/publishing/README.md](spec/frozen/tessora-0.4.7-errata-2/applications/publishing/README.md)
- [frozen/tessora-0.4.7-errata-2/bridge/specification.md](spec/frozen/tessora-0.4.7-errata-2/bridge/specification.md)
- [frozen/tessora-0.4.7-errata-2/docs/architecture.md](spec/frozen/tessora-0.4.7-errata-2/docs/architecture.md)
- [frozen/tessora-0.4.7-errata-2/docs/authoring.md](spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md)
- [frozen/tessora-0.4.7-errata-2/docs/authority.md](spec/frozen/tessora-0.4.7-errata-2/docs/authority.md)
- [frozen/tessora-0.4.7-errata-2/docs/authorization.md](spec/frozen/tessora-0.4.7-errata-2/docs/authorization.md)
- [frozen/tessora-0.4.7-errata-2/docs/compatibility.md](spec/frozen/tessora-0.4.7-errata-2/docs/compatibility.md)
- [frozen/tessora-0.4.7-errata-2/docs/conformance.md](spec/frozen/tessora-0.4.7-errata-2/docs/conformance.md)
- [frozen/tessora-0.4.7-errata-2/docs/contract-corrections.md](spec/frozen/tessora-0.4.7-errata-2/docs/contract-corrections.md)
- [frozen/tessora-0.4.7-errata-2/docs/contract-integrity.md](spec/frozen/tessora-0.4.7-errata-2/docs/contract-integrity.md)
- [frozen/tessora-0.4.7-errata-2/docs/delivery.md](spec/frozen/tessora-0.4.7-errata-2/docs/delivery.md)
- [frozen/tessora-0.4.7-errata-2/docs/distributed.md](spec/frozen/tessora-0.4.7-errata-2/docs/distributed.md)
- [frozen/tessora-0.4.7-errata-2/docs/effects.md](spec/frozen/tessora-0.4.7-errata-2/docs/effects.md)
- [frozen/tessora-0.4.7-errata-2/docs/execution-plane.md](spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md)
- [frozen/tessora-0.4.7-errata-2/docs/execution.md](spec/frozen/tessora-0.4.7-errata-2/docs/execution.md)
- [frozen/tessora-0.4.7-errata-2/docs/fixture-generation.md](spec/frozen/tessora-0.4.7-errata-2/docs/fixture-generation.md)
- [frozen/tessora-0.4.7-errata-2/docs/hardening.md](spec/frozen/tessora-0.4.7-errata-2/docs/hardening.md)
- [frozen/tessora-0.4.7-errata-2/docs/identity-contract.md](spec/frozen/tessora-0.4.7-errata-2/docs/identity-contract.md)
- [frozen/tessora-0.4.7-errata-2/docs/maintenance.md](spec/frozen/tessora-0.4.7-errata-2/docs/maintenance.md)
- [frozen/tessora-0.4.7-errata-2/docs/operations.md](spec/frozen/tessora-0.4.7-errata-2/docs/operations.md)
- [frozen/tessora-0.4.7-errata-2/docs/persistence.md](spec/frozen/tessora-0.4.7-errata-2/docs/persistence.md)
- [frozen/tessora-0.4.7-errata-2/docs/recovery.md](spec/frozen/tessora-0.4.7-errata-2/docs/recovery.md)
- [frozen/tessora-0.4.7-errata-2/docs/runtime-controls.md](spec/frozen/tessora-0.4.7-errata-2/docs/runtime-controls.md)
- [frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md](spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md)
- [frozen/tessora-0.4.7-errata-2/docs/runtime.md](spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md)
- [frozen/tessora-0.4.7-errata-2/docs/security.md](spec/frozen/tessora-0.4.7-errata-2/docs/security.md)
- [frozen/tessora-0.4.7-errata-2/docs/simulation.md](spec/frozen/tessora-0.4.7-errata-2/docs/simulation.md)
- [frozen/tessora-0.4.7-errata-2/docs/storage.md](spec/frozen/tessora-0.4.7-errata-2/docs/storage.md)
- [frozen/tessora-0.4.7-errata-2/docs/transitions.md](spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md)
- [frozen/tessora-0.4.7-errata-2/docs/transport.md](spec/frozen/tessora-0.4.7-errata-2/docs/transport.md)
- [frozen/tessora-0.4.7-errata-2/docs/trust.md](spec/frozen/tessora-0.4.7-errata-2/docs/trust.md)
- [frozen/tessora-0.4.7-errata-2/planning/checks.md](spec/frozen/tessora-0.4.7-errata-2/planning/checks.md)
- [frozen/tessora-0.4.7-errata-2/planning/decisions.md](spec/frozen/tessora-0.4.7-errata-2/planning/decisions.md)
- [frozen/tessora-0.4.7-errata-2/planning/errata-1.md](spec/frozen/tessora-0.4.7-errata-2/planning/errata-1.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/closure.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/closure.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/gates.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/gates.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/implementation-04.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/implementation-04.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/review-031.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/review-031.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/review-040.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/review-040.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/runtime-042.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/runtime-042.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/scaling.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/scaling.md)
- [frozen/tessora-0.4.7-errata-2/planning/history/v3-resolution.md](spec/frozen/tessora-0.4.7-errata-2/planning/history/v3-resolution.md)
- [frozen/tessora-0.4.7-errata-2/planning/release-046.md](spec/frozen/tessora-0.4.7-errata-2/planning/release-046.md)
- [frozen/tessora-0.4.7-errata-2/planning/release-047.md](spec/frozen/tessora-0.4.7-errata-2/planning/release-047.md)
- [frozen/tessora-0.4.7-errata-2/planning/road-to-06.md](spec/frozen/tessora-0.4.7-errata-2/planning/road-to-06.md)
- [integrity/acceptance/verifier.md](spec/integrity/acceptance/verifier.md)
- [integrity/docs/execution.md](spec/integrity/docs/execution.md)
- [integrity/docs/operations.md](spec/integrity/docs/operations.md)
- [planning/ai-development-plan.md](spec/planning/ai-development-plan.md)
- [planning/checks-0.5.5.md](spec/planning/checks-0.5.5.md)
- [planning/checks.md](spec/planning/checks.md)
- [planning/edition-checks.md](spec/planning/edition-checks.md)
- [planning/gap-analysis.md](spec/planning/gap-analysis.md)
- [planning/handoff-0.5.5.md](spec/planning/handoff-0.5.5.md)
- [planning/road-to-0.6.md](spec/planning/road-to-0.6.md)
- [registry/acceptance/verifier.md](spec/registry/acceptance/verifier.md)
- [registry/docs/architecture.md](spec/registry/docs/architecture.md)
- [registry/docs/specification.md](spec/registry/docs/specification.md)
