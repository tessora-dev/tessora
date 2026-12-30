# APIs and integration boundaries

> **Status · Partly superseded · 0.1 baseline for `wf/v1`.** In the target, worker operations in the OpenAPI document carry `x-worker-transport: nats-rpc-v1` and must not be sent to the control plane over HTTP. The worker SDK reaches them over NATS, directly or through REST calls to its Runtime sidecar. Human and service routes stay on HTTP. Target design: [runtime-wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [frozen OpenAPI](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/openapi.json). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The M1 HTTP surface is in contracts/openapi.json. The API derives tenant from credentials and requires namespace membership. Resource IDs are opaque. Use RFC 3339 UTC times. Mutation keys are scoped to tenant, actor, operation and target. Store a canonical body digest and prior response. A changed body under a used key returns 409. A duplicate still requires permission to see its receipt.

## Responses
|Status|Meaning|
|---|---|
|200 / 201|Committed result or original receipt for an identical retry|
|202|Durable request accepted, query status with the returned ID|
|400 / 422|Malformed representation or semantic validation failure|
|401 / 403 / 404|Authenticate, deny an allowed-to-know resource, or hide a foreign resource|
|409|State, version, lease or idempotency conflict|
|429 / 503|Quota or temporary dependency failure. Respect Retry-After.|

## Extended surface
M2 adds case documents, scoped resource access and incident resolution. M3 adds registry search, dry-run, diff, draft patch and signed promotion. Lists use opaque cursors over a stable time and ID pair. History returns per-execution sequences. The SSE bridge accepts Last-Event-ID, checks visibility on reconnect and returns a snapshot location after history expiry. Redact inaccessible payloads before serialization.

## CLI contract
The executable is `tessora`. Expose validate, compile, simulate, run, inspect and replay. Validation and simulation use local locks and stubs. Live run and replay require explicit namespace and release. Exit 0 on success, 2 on invalid input, 3 on denied operation and 4 on runtime failure. Machine mode emits one JSON object with diagnostics and correlation ID. Never echo credentials.
