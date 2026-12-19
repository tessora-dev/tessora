# Product scope and release gates
A requester submits a purchase once. Reviewers can see the exact evidence they are signing. If a worker dies after sending money, operations can find the payment and reconcile it without sending it again. This is the release test for the platform.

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

**M2 • Enterprise case.** Add OIDC, organization resolution, Python SDK, human work, artifacts, decisions, agent checkpoints, budgets and a simulated ERP. Run the purchase reference from submission through reconciliation.

**M3 • Authoring and operations.** Deliver the visual editor, design agent, curated registry, n8n import report, NewChat adapter and Kubernetes release gates. Production use requires the M3 evidence package.

## Scope boundaries
The process kernel is native Go. Implement the documented BPMN and DMN semantics as subsets. Full XML interchange, arbitrary n8n JavaScript, a public marketplace, disconnected financial writes, continuous media processing and active-active regional databases require separate decisions.
