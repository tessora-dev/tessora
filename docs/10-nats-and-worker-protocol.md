# NATS and worker protocol

> **Status · Superseded · 0.1 baseline for `wf/v1`.** Subjects, claim and renewal below describe the legacy M1 binding that `main` still runs. Do not build new worker features on it. The target uses `ts.v1.{tenant}.{namespace}` subjects, signed NATS RPC for every worker operation and a JetStream cancellation channel. The worker SDK reaches NATS directly or through REST to a Runtime sidecar in its pod, and never calls the control plane over HTTP. Target design: [execution plane, ADR 042](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [runtime-wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [NATS topology](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-topology.json), [NATS operations](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Subjects use opaque lowercase routing IDs without dots or wildcards. Derive them from trusted bindings. The v1 command subject is cmd.v1.{tenant}.{pool}.{class}. The result subject is evt.v1.{tenant}.{pool}.result. Preserve the case namespace in the signed-in service context and envelope. Resolve tenant and pool against the recorded dispatch before accepting a result.

|Stream|Delivery design|
|---|---|
|WORK|WorkQueue with one non-overlapping durable pull consumer per tenant, pool and class. Replicas share it. Only compatible workers join a class.|
|RESULTS|Limits retention with explicit ACK by kernel consumers. Publish attempts with stable result IDs.|
|External signals|Ingress persists authenticated events directly in the database. Outbox broadcasts notifications after commit.|
|Live updates|Core NATS for progress and cancellation hints. SSE clients recover from scoped history using the last sequence.|

## Claim protocol
Fetch only free slots. Reserve local resources and submit the dispatch ID. A stale delivery gets a terminal disposition and ACK. Duplicates with a live owner do not start work. If capacity is unavailable, delay negative acknowledgement and release local resources. Persistent mismatches drain the worker and open an incident.

The owner sends periodic progress and lease renewals. Publish a result with attempt identity and wait for PubAck before ACKing work. The kernel checks a valid epoch at acceptance. If delivery is late, reconcile rather than repeating an uncertain external effect. A durable execution timeout always wins over broker retry configuration.

## Operations
Start with 90-second AckWait, 10 delivery attempts and MaxAckPending twice the pool's configured slots. A max-delivery advisory triggers inspection, capture in a quarantine store and reconciliation. Application retry count is independent. Set a 64 KiB envelope limit. Send artifacts by reference. Never place bearer tokens in retained messages.
