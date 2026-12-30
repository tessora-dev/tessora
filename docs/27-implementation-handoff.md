# Implementation handoff

> **Status · Superseded · 0.1 baseline for `wf/v1`.** The repository is far past K01. Start from [AGENTS.md](../AGENTS.md) and the [documentation map](README.md). Target design: [v0.6.1 development plan](../spec/tessora-0.6.1/AI-Development-Plan.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## Start here
Read AGENTS.md, then design/backlog.md. Begin with K01 and the five-node fork. The first objective is a deterministic compiler with useful failures. Use two independent worker IDs for the first distributed demonstration. Keep application fixtures under examples/.

|File in the source bundle|Use|
|---|---|
|contracts/workflow.schema.json|Structural grammar for graphs. The compiler enforces path, authority and type rules.|
|contracts/capability.schema.json|Provider contract with resource requests and effect class.|
|contracts/message.schema.json|Dispatch and result wire variants.|
|contracts/openapi.json|HTTP operations for releases, runs, leases, decisions and incidents.|
|design/kernel.sql|M1 PostgreSQL kernel constraints and namespace policies.|
|design/protocol.md|Fixture semantics, lock resolution and implementation defaults.|
|examples/|Two graphs, two provider manifests, a case, decision and message pair.|
|tests/verify.py|Offline document verifier. Python 3.11+, PyYAML 6 and jsonschema 4.|
|tests/acceptance.tsv|38 independent behavioral checks for implementation CI.|

## Evidence boundary
The bundle validates sample shape, selected routes and decision examples. It contains a specification, representative contracts and test oracles. Live authentication, SQL migrations, provider behavior, multi-worker execution and availability must be demonstrated by the implementation.

## Release review
An engineering reviewer owns state and replay evidence. An application owner approves thresholds and mandate data. A security reviewer approves isolation tests. Operations owns restore evidence. Values in the synthetic fixture are binding for tests. Production policies must be provisioned by the deploying organization.
