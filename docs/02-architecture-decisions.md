# Architecture decisions

> **Status · Partly superseded · 0.1 baseline for `wf/v1`.** ADR-09 allowed worker calls over HTTP. ADR 042 makes NATS the only path between a worker pod and the control plane. The worker SDK reaches NATS directly or through REST to its Runtime sidecar. ADR 045 and ADR 047 are also newer than this register. Target design: [execution plane, ADR 042](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md), [contract authority, ADR 045](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md), [decision register](../spec/tessora-0.6.1/DECISIONS.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

These decisions bind implementation of the v1 profile. The label 0.1 refers to this documentation edition. Use the same contracts for local and clustered deployments.

## Decision record
|ID|Choice and consequence|
|---|---|
|ADR-01|Go modular server with separate worker processes. Keep state transitions in one database transaction. Split deployments only at an existing protocol boundary.|
|ADR-02|PostgreSQL owns state. JetStream transports work at least once. Reconstruct pending commands from durable state after broker loss.|
|ADR-03|Use immutable node outputs and explicit projections. The engine pays a lookup cost to limit disclosure and enable replay.|
|ADR-04|Compile structured YAML or JSON into a typed graph. Keep stable semantic IDs. Coordinates belong to a sidecar.|
|ADR-05|Use one logical task per invocation and one lease per attempt. Remote execution permits retries and increases message overhead. Fuse pure mapping expressions locally.|
|ADR-06|Bind process, capability, form and business rules to releases. Recheck live authority and revocations at use time.|
|ADR-07|Use a Go policy interface backed by Casbin domain roles and transactional resource predicates. Evaluate decision tables separately.|
|ADR-08|Use one writer region. Remote workers can buffer results, never independently advance a case.|
|ADR-09|Use JSON over HTTP and NATS for v1. Reject duplicate keys. Preserve money as decimal strings. Protobuf may be negotiated in a later major version.|
|ADR-10|Keep workflow state in PostgreSQL and bytes in S3-compatible storage. The cost is a staged finalize protocol with orphan cleanup.|

## Change control
For a change, add a superseding ADR, migration path, compatibility fixture and rollback test. Never change a published digest. Resolve conflicts between safety rules and feature requests by blocking the unsafe transition and reporting the conflict.
