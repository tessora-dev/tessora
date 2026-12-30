# Deployment and upgrades

> **Status · Baseline · 0.1 baseline for `wf/v1`.** The Kubernetes composition in `cmd/control` mounts a smaller surface than the lab server. Target design: [execution plane, deployment guide](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [hardening](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/hardening.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## Local topology
Use Docker Compose for the Go server, two worker replicas, PostgreSQL, NATS with JetStream, an S3-compatible store and OTel Collector. Bind the development issuer and any fixture providers to loopback. Start databases and broker first, apply schema, create streams, register signed fixtures, start the server and workers, then run M1. Refuse development identities on non-loopback listeners.

## Kubernetes baseline
Use separate service accounts for API, scheduler, dispatcher, worker pool and migration job. Start with two control replicas in different zones, a three-node persistent JetStream cluster and replicated PostgreSQL with tested failover. Use durable object storage. Gate readiness on required connections and schema compatibility. Liveness checks local progress. A downstream outage must not cause a restart storm.

|Boundary|Required setting|
|---|---|
|Network|TLS, namespace-scoped ingress, explicit egress for broker, storage and approved providers. No public management ports.|
|Secrets|Short-lived workload exchange and rotated signing keys. No long-lived credentials in release files, images or logs.|
|Workers|Set requests, limits and pool concurrency. On termination drain pulls, renew active work and quarantine uncertain writes.|
|Scale|Cap replicas by downstream capacity and database connections. Watch pending work, not CPU alone.|

## Promotion
Build once. Bind isolated test providers in development and staging. Approve a production binding separately. Apply additive columns and dual readers before writers. Canary a new release on synthetic cases. Compare receipts, lag and denied access. Roll back by routing new starts to the prior release. Keep prior decoders until all old runs drain. A migration needs a dry-run mapping for tokens, scopes, timers and grants plus an audit record and recovery point.
