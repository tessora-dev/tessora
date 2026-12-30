# M2 and M3 implementation contracts

> **Status · Baseline · M2 and M3 contracts for the `wf/v1` line.** The worker registration over HTTP described under SDK behavior was never implemented and is replaced in the target by NATS RPC `register`, `advertise` and `drain`. See [transport](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), the [0.6.0 profiles](../spec/README.md) and [implementation status](../docs/implementation-status.md).

These records extend kernel.sql in new migrations. Retain tenant and namespace in all scoped primary keys, references, query predicates and row-level policies. Cross-namespace access goes through a checked export grant. The symbol U identifies an additional unique constraint. Timestamps are timestamptz and revisions are positive bigint values.

## Required persistent records

|Record|Minimum fields and invariants|
|---|---|
|case_record|id, business_key U, status, owner_id, revision, root_budget_id. Resolve current heads in the same transaction as evidence checks.|
|case_document|case_id, kind, version, artifact_id, digest, submitted_by, submitted_at. U(case_id, kind, version). Append new versions.|
|human_task|id, run_id, visit_id U within run, assignee, candidate_group, assignment_reason, revision, digest, due_at, status. Index by assignee and status.|
|decision|task_id, revision, actor, represented, delegation_id, digest, action, policy_revision, mandate_id, reason, at. U(task_id, revision).|
|authority|principal, action, unit, limit_minor, currency, start_at, end_at, issuer, revision. Require start ≤ now < end. No self-grants.|
|timers|id, run_id, visit_id, kind, generation, due_at, fired_at. U(visit_id, run_id, kind, generation). Claim by deadline and token.|
|signals|source, message_id, correlation, payload_ref, digest, consumed_by, received_at. U(source, message_id). Index unconsumed by correlation.|
|artifacts|id, object_version, media, size, digest, owner_attempt, classification, hold, expires_at, status. Immutable committed bytes.|
|lineage|parent_id, child_id, producer_visit, input_port, ordinal. U(child_id, input_port, ordinal). Only link to committed parents.|
|grants|id, audience, resource, action, attempt, epoch, expiry, policy_revision, revoked_at. Validate worker proof on each use.|
|reservations|id, budget_id, provider_call_id, amount, unit, rate_version, state. U(budget_id, provider_call_id, unit). Nonnegative amounts.|
|usage|provider, charge_id, call_id, quantity, unit, actual_or_estimated, cost_micro_usd, price_version. U(provider, charge_id, unit).|
|agent_turn|session_id, turn_index, prompt_digest, model, projection_ref, output_ref, next_state, child_id, budget_root. U(session_id, turn_index).|
|incident|id, category, scope_ref, evidence_ref, owner, state, revision, opened_at, resolved_at. Require resolution actor and reason.|
|audit|event_id, actor, action, subject_ref, digest, outcome, rule_id, trace_id, at. Insert only. Redact secrets before persistence.|

## Resource API conventions

Use the same namespace path prefix, bearer authentication, conflict response and idempotency rules as contracts/openapi.json. Add these operations with request and response schemas before implementing their corresponding M2 or M3 handler. All writes use current policy. Mutations of existing resources require a positive revision.

|Route after namespace|Input → success|
|---|---|
|POST /cases|businessKey, requester from session, initial document ID → case ID and revision|
|POST /cases/{id}/documents|kind, artifactId, revision → document ID, version, digest, invalidated decisions|
|POST /artifacts/staging|media type, size, sha256, grant ID → upload handle and expiry|
|POST /artifacts/{id}/commit|object version, grant ID, digest → staged verification receipt. Kernel publishes on result acceptance.|
|GET /artifacts/{id}|current grant or human permission → authorized metadata and short-lived read handle|
|POST /signals|source identity, event ID, correlation, payload → 202 receipt. Verify signature and allowed source.|
|GET /capabilities|text, input type, cursor → projected installed capability summaries and next cursor|
|POST /drafts/{id}/patch|baseRevision, ordered operations → revision, graph digest and diagnostics|
|POST /drafts/{id}/simulate|seed, mock bindings, clock, action script → timeline, expected effect intents and costs|
|POST /releases/{id}/promote|binding digest, approval ID, target environment → staged rollout ID|
|GET /executions/{id}/stream|Last-Event-ID → SSE event ID as execution sequence, event as type and data as authorized JSON|

## SDK behavior and registration

Register via authenticated POST /v1/workers/register with deployment ID, image digest, installed lock, pool, session public key and available resource vector. Verify workload issuer and audience against the namespace binding. Respond with an expiring session ID, scoped NATS credential and concrete durable consumer names. Worker ID cannot be overridden by the task body. Heartbeat every 15 seconds. Remove from new routing after 45 seconds without heartbeat. Do not steal active leases on heartbeat loss. Use an explicit drain signal during shutdown.

A handler receives a cancellation context, typed input, grant-scoped artifact client, bounded logger and usage recorder. Return a typed success or error class (permanent, retryable, unknown). Unhandled exceptions map to retryable only for pure and read work. Convert unknown write exceptions to reconciliation. Release local capacity on every exit path. Store pending results in a bounded durable spool for disconnected sites. Fence site sessions after restore.

## Design agent and graph round-trip

Encode each patch as a base revision and operations in order. The initial operations addNode, setBinding, redirectEdge, insertBefore and removeNode address stable IDs. Reject a missing old target, dangling reference or concurrent base change. insertBefore lists affected (source, outcome) pairs and requires a single original destination. Validate the complete candidate, return a preview, then apply it atomically with compare-and-swap. Keep coordinates outside the semantic hash. Permit natural-language editing only through the same authenticated draft API.

See the [procurement example](../examples/procurement/services.md) for a policy-aware authoring request.

## Import diagnostics and release blockers

Use a blocking diagnostic for implicit item linking, unbounded loops, HTTP destinations outside policy, unresolved secrets or expressions without a verified translation. Preserve source node identity and layout. Discard inline credentials before retaining source fragments. Import a disabled draft. Promotion requires fixture equivalence for outcome, branch order where observable, credential references and side effects. Warn when a source branch could become parallel. Production activation always needs a distinct authorized publisher.
