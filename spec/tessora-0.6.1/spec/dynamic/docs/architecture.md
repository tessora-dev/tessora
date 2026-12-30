# 0.5.4 · Governed Dynamic Execution and Agent Composition

## ADR 054.1 · Planning is untrusted

People and enrolled workloads can propose immutable plans. An agent can propose another agent profile. Neither proposal mints an identity, funds a budget, creates a deployment or supplies an approval. Keep human initiator, executing workload, owner, publisher, approver and provider identity distinct. A service operating on its own behalf uses its verified service principal. Record the delegating principal for any action on behalf of a person. A user-controlled actor string is never evidence.

| Plane | Responsibilities and stored evidence |
|---|---|
| Authoring | Visual editor, natural language, selected skills and generated structured plans. Retain source commitments, never private reasoning |
| Governance | Membership, capability visibility, policy, data labels, boundary intersection, budget reservation, approval and revocation |
| Control | Immutable plan DAG, preflight, admission, generation, timers, reducer, compensation and recovery |
| Execution | M2 case and agent controllers, native NATS Runtime or reviewed adapter. Only scoped task inputs cross the boundary |
| Observability | Scoped timeline, lineage, provider receipts, decision and incident evidence, cost attribution |

```mermaid
flowchart TD
    A["Human or agent proposal"] --> V["Validate plan and registry pins"]
    V --> P["Intersect boundaries"]
    P --> H["Independent review if required"]
    H --> D["Admit immutable revision"]
    D --> E["Dispatch approved capability"]
    E --> R["Verify output and settle"]
    R --> F["Complete or wait"]
    R --> G["Fence before replanning"]
    G --> V
```

## ADR 054.2 · A bounded outer plan

The dynamic profile is a separate M2 coordinator. Its executable unit is an acyclic list of 1–64 pinned invocations. A node references an immutable input artifact. needs imposes ordering only. Data-driven mapping, human waits, conditionals, bounded iteration and correction remain in published case-1 workflow capabilities. To use a newly produced artifact in a later dynamically authored step, propose a new revision and revalidate. No arbitrary source, inline script, late name lookup, unbounded loop or model-generated native task enters the kernel. This intentionally limited plan language avoids a second implementation of business.tessora.io/v1alpha1.

A planner may be an existing agent session. Profile-proposal records a parent admission, agent payload digest, requested namespace and authority none. Store it as a draft artifact, validate the root agent schema and tool closure, then require independent registry publication, enrollment and deployment before activation. A new actor must be resolved by the identity service. Role assignment, provider access and funding are separate operations. Never treat a child profile or runtime as a new budget root.

## ADR 054.3 · Version and deployment

Use the synchronized registry profile in this package. Verify edition.json before installation. Install M2 050, registry 053, dynamic 054 and integrity 055 in order, using a separate m2_planner group. Registry and planner writers are mutually exclusive. m2_planner may read scoped registry evidence after policy checks. It cannot write registry state, budget balances, worker grants or kernel history. Keep metering, publishing and effect services separately authorized. Deploy the planner independently or in the control-plane process with distinct pools. No client may bypass admission by submitting an M2 command under planner credentials.

This edition supports controlled proposals against previously provisioned execution profiles. The original signed M2 release still binds its own exact dependencies. An ephemeral admission may choose among allowed capabilities. It does not rewrite an existing signed release or activate a new core interpreter. Unsupported worker mappings, adapter revisions or destination trust agreements block admission.
