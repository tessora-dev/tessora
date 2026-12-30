# Authoring, editor and import

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [authoring](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authoring.md), [Studio handoff](../design/studio/README.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The graph, typed form and assistant share stable node IDs and one revisioned model. Keep layout, collapsed groups and zoom in a sidecar. Render control edges separately from data dependencies. Never infer execution order from canvas position.

## Editor behavior
|Surface|Required behavior|
|---|---|
|Palette|List installed and authorized capabilities. Show input type, effects, isolation and cost before insertion.|
|Canvas|Expose typed ports, cardinality and branch labels with keyboard navigation. Invalid wires display field-level diagnostics and suggested converters.|
|Inspector|Show schema examples and visible upstream data. Preview only redacted, authorized samples.|
|Diff|Show graph, credential binding, required privilege, model and cost changes. Require a matching base revision.|
|Run explorer|Overlay activity state, attempts, latency, cost and lineage. Provide an accessible text view and scoped evidence links.|

## Design agent
Retrieve a small set of permitted manifests. Generate a draft or an atomic patch with a base revision. For insertBefore, select the incoming edges explicitly and preserve outgoing labels. Compile the whole candidate. Report diagnostics and allow at most three repair rounds. Simulate with stubs. A human publisher separately grants production activation. Design credentials have no live payment, secret read or policy-write rights.

## Compatibility
Translate n8n positions, nodes and connections through an allowlist. Map Webhook, HTTP Request, IF and simple field references first. Strip credentials and bind references explicitly. Unsupported item pairing, arbitrary JavaScript, loops or branch-order dependencies generate blocking diagnostics. Preserve unmapped source fragments inertly. For BPMN import, report unsupported gateways, events and extension elements. Require graph round-trip equivalence before allowing publish. No silent fallback.
