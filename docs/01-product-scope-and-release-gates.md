# Product scope and release gates
A caller submits a workflow once. Reviewers can see the exact evidence they are signing. If a worker disappears after an external write, recovery must reconcile the original operation without duplicating it. Payment and other protected writes require current authority and independently verifiable receipts.

## Users and outcomes
|User|Required outcome|
|---|---|
|Process designer|Describe a flow in English or YAML, inspect its graph and publish an approved, locked revision.|
|Worker developer|Ship a typed capability once. Run multiple instances without editing a workflow.|
|Operator|Explain a delay, stop a run, recover a lost worker and trace a disputed decision.|
|Participant|Find only eligible work, examine evidence and sign one specific revision.|
|Tenant owner|Restrict tools and data, cap spend and inspect usage by namespace.|

## Delivery sequence
**M1 • Durable core.** Two Go schedulers, PostgreSQL, JetStream and a Go worker. Execute a fork and join, survive redelivery and prove stale completions have no effect. Use synthetic data and loopback development identities.

**M2 • Enterprise case.** Add OIDC, organization resolution, Python SDK, human work, artifacts, decisions, agent checkpoints and budgets. Exercise an isolated example from submission through reconciliation.

**M3 • Authoring and operations.** Deliver the visual editor, design agent, curated registry, n8n import report, scoped channel integration and Kubernetes release gates. Production use requires the M3 evidence package.

## Scope boundaries
The process kernel is native Go. Implement the documented BPMN and DMN semantics as subsets. Full XML interchange, arbitrary n8n JavaScript, a public marketplace, disconnected financial writes, continuous media processing and active-active regional databases require separate decisions.
