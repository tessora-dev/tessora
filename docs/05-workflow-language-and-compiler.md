# Workflow language and compiler

> **Status · Baseline · 0.1 baseline for `wf/v1`.** This chapter describes the `wf/v1` graph profile that `main` runs. The target source language is `tessora.io/v1alpha3`. Target design: [authoring](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The editable format is the v1 structured graph profile in contracts/workflow.schema.json. Parse YAML 1.2 with duplicate keys, custom tags, aliases and implicit non-JSON values disabled. The JSON object is canonical. Every node declares its outgoing edges. End nodes have none. There is no fallthrough.

## Language rules
|Construct|Semantics|
|---|---|
|task / agent / decision|Resolve a locked capability, agent or table. Bind named inputs. Select an edge by its declared outcome.|
|human|Create a durable task. Resolve assignment on entry and check authority again on completion.|
|fork / join|Emit every named branch and merge that fork generation once. Each branch must reach its paired join or an explicit scope termination.|
|wait|Consume one correlated fact. The timeout edge requires a durable timer.|
|call / map|Invoke one child definition or one per collection item. Expose only its declared exports.|
|end|Finish the current scope with the declared outcome.|

## Compiler pipeline
1. Validate structural schemas. Resolve names through explicit imports and pinned registry versions. Reject ambiguous matches.
2. Index nodes and outcomes. Reject missing targets, unreachable nodes, unpaired joins and unbounded cycles. Every cyclic component needs a finite visit budget.
3. Compute definitely available values by predecessor intersection. At a parallel join union the guaranteed branch exports. Reject missing or ambiguous bindings.
4. Check types, required fields, policy, data residency, budget ceilings and compensation support. Expand bounded defaults. Compute a SHA-256 digest over RFC 8785 canonical JSON of graph and lock, excluding layout.
5. Emit immutable IR with edge IDs, scope boundaries, read sets, source paths and error routes. Diagnostics carry code, node, JSON pointer and suggested legal values.
