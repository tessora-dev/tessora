# NATS and worker protocol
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
