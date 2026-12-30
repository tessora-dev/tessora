# Tessora 0.6.0 engineering specification

20 December 2026 · Design candidate · English · No product implementation

Tessora coordinates durable business work, people and bounded agents. This edition defines how to join the existing implementation to the design once source access is available. It keeps all 571 core and Bridge files at 0.4.7 Errata 2. The new engineering profile depends on M2, registry, dynamic and integrity. No change to case-1, the core language or earlier history interpreters is implied.

## Reading order

1. Read [architecture and decisions](engineering/docs/architecture.md), [execution contracts](engineering/docs/execution.md) and [operational criteria](engineering/docs/operations.md).
2. Review [source comparison status](planning/gap-analysis.md) and [AI delivery plan](planning/ai-development-plan.md). W08 remains blocked. No implementation disposition is inferred from repository visibility.
3. Follow [verification](engineering/acceptance/verifier.md) and [preparation evidence](planning/edition-checks.md). Start with the research fixture and the two integrity schedules. The integrated ZIP includes every profile and the complete frozen package.
4. For domain behavior read docs, applications, registry/docs, dynamic/docs and integrity/docs. Procurement and payment are replaceable reference applications. The research trial does not require them.

## Authority

edition.json is the only active edition selector. SHA256SUMS covers every other member except itself. Authenticate the distribution independently. Within frozen scope the frozen contracts always win. For new M2 deployments apply the five DDL files in listed order within one transaction on a fresh isolated profile database. Later SQL definitions override earlier ones. Run the core store separately. Keep the five OpenAPI component namespaces separate. Profile-relative paths resolve at the profile root, except engineering ticket inputs which resolve at the distribution root.

Engineering rules supersede conflicting 0.5.5 prose on research, host lifecycle, metering and same-scope delegation. Otherwise integrity governs integration and the underlying profiles govern their own semantics. Schema defines wire shape. Prose adds semantic checks. Stop on an unresolved conflict. Earlier manifests, check reports and handoffs record historical decisions only. No historical signature, receipt or active execution is rewritten. The three proposals in planning/road-to-0.6.md remain investigations. A typed plan requires explicit negotiation. A current client cannot use it to reinterpret legacy input.

The specification defines a future verifier, SDK and rollout. No verifier executable, connector certification, production deployment, source reconciliation or runtime pass is included.
