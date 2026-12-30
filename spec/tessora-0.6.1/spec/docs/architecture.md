# Architecture and design decisions

For 0.6.0 apply engineering/docs/execution.md and edition.json first. The five-file installation, scoped delegation tree and preparation rules override earlier deployment assumptions.

## ADR 050-01 · Keep the kernel closed

The case coordinator is a separate control-plane service with its own database, interpreter, HTTP listener and event namespace. A case can span zero or more isolated kernel runs. A single run ID cannot stand for an entire business case. No new operation enters the frozen command allowlist. No extension writes kernel rows or appends history revision 3.

```mermaid
flowchart TD
    U["Human or service"] --> A["Profile API"]
    D["Identity and directory"] --> A
    A --> C["Case coordinator"]
    C --> S["Profile database"]
    C --> H["Human inbox"]
    C --> R["Decision evaluator"]
    C --> G["Agent controller"]
    G --> P["Policy and budget gate"]
    P --> M["Metered model adapter"]
    P --> C
    C --> B["Run bridge"]
    B --> K["Frozen kernel API"]
    K --> N["NATS and JetStream"]
    N --> W["Runtime and worker"]
    K --> E["Authorized effect service"]
    E --> X["External system"]
```

Arrows denote logical dependencies. API requests never grant direct access to a database, provider or broker. The model adapter can perform authorized metered inference only. The agent controller is a durable coordinator. A stateless model, retrieval or tool handler may run as an ordinary worker. It obtains neither a case vote nor unrestricted access to other capabilities.

## ADR 050-02 · Composition by immutable references

| Object | Authority | Scope and durable identifier |
|---|---|---|
| Release, deployment and policy | Registry | Tenant, namespace, release hash, deployment generation |
| Case and human activity | Case service | Case, revision, node activation generation, seat |
| Decision result | Pure evaluator via case transaction | Case, node, generation, table and input digests |
| Session and metering | Agent controller and metering gate | Session, ordinal, immutable request key |
| Run and side effects | Existing kernel and effect service | Original run binding, stable operation key and intent |
| Business documents | Application | Immutable content digest and revision |

Every identifier is scoped by tenant and namespace. Require the corresponding trusted scope on every lookup, cache, subject, storage path and audit query. Reject references across scopes even for equal content hashes. Only authorized replication can create a new local reference. Treat identifiers and digests as locators. Entitlement is checked independently.

## ADR 050-03 · Bridge without a distributed transaction

1. Check the deployed Bridge API and release against planning/inherited-0.5.2.json. Follow [Errata 2](../frozen/tessora-0.4.7-errata-2/bridge/specification.md). Only the scoped Bridge service may create, start, read, suspend, resume or cancel via this profile. Enforce bearer, verified peer and short-lived independently signed origin on every call. Never retain or impersonate the initiating human. Pin release, mapping, policy and input before dispatch.
2. Under the case lock persist the create intent and its original origin in the outbox. Replay an ambiguous create with fresh proof over identical stable fields. Store the confirmed case, service, create key and receipt digest once in case_links. Serialize concurrent first calls on that link. Check the link before every start. The activation tuple (tenant, namespace, caseId, node, generation, item) is local. Store bridges.command_key = H({tenant,namespace,service,operation,origin,request}) for start and bridges.request = H(request). Persist immutable origin and request bytes in protected outbox content before delivery. Each control operation uses its own key. Use only the hex digits for mutation headers. Retry pending operations with the same identity and fresh proof. Quarantine conflicting links or unresolvable receipts. A local timeout cannot create a replacement run.
3. Bind the returned core run once. Read its authoritative state through permitted APIs. Verify the release, terminal status, immutable output bytes, schema and matching effect evidence. Treat notifications as wakeups. Reject a result from the wrong run, superseded generation or expired authority. Record outcome once under the case lock.
4. For a protected action the approved target, assertion, external authorization and original resource binding must satisfy the frozen effect contract. Let the existing issuer validate and issue a separate core approval. An M2 vote receipt cannot be submitted as a core grant. If an installed adapter lacks the required profile or endpoints, keep the handoff BLOCKED. Never synthesize a kernel result or bypass authorization.
5. Cancellation requests fence new admission first. Cancel each linked run through its authorized interface. Retain unresolved charges and writes until their final disposition. A confirmed write may require a new compensation operation with an independent authorization, key and explicit link to the original. The original record survives.

The bridge does not consume native worker grants. Mandatory NATS carries all native dispatch. Network-local Runtime HTTP and gRPC remain valid only under the frozen adapter contract. M2 services may use a separate JetStream account for internal wakeups. Its durable pull consumers use explicit acknowledgements after committed receipt, event digest deduplication and bounded redelivery. No worker-to-worker message changes workflow ownership.

## ADR 050-04 · Failure domains and tracking

Use independent case, session, bridge and outbox deployments. Controllers can scale horizontally. Database transactions and generation fences decide ownership. Redis, a particular identity product and an LLM provider are not required. Keep identity, audit sink, model adapter, object store and effect adapter independently replaceable. Disable admission on missing trusted policy or unavailable required accounting. Preserve authorized reads, evidence capture and reconciliation when safe.

Propagate traceparent on HTTP, native messages and bridge calls under the existing trust rules. Correlate case, revision, node, generation, task, seat, decision, session, ordinal, epoch, bridge, run and effect in restricted traces. Start linked spans after human waits. Record policy and release digests with each decision. Do not attach raw models' hidden reasoning, documents, prompts, signed tokens or high-cardinality IDs to metrics.

## Internal wakeup envelope

For the optional M2 JetStream transport use m2.v1.{tenant}.{namespace}.{topic} in its own account. Only the scoped relay may publish. Subscribe to exact subjects. Allow bridge, timer, review, agent and reconcile only. Match the authenticated relay, scope, case, sequence, topic and H(original event) in wakeup.schema.json to the authoritative outbox. Do not place inputs, tokens, review evidence or credentials in broker headers. Reject unexpected fields, oversized hints above 4096 bytes or a conflicting digest. Use a 30-second ACK window, backoff of 1, 5, 30, 120 and 300 seconds, then quarantine with an operator alert. Rebuild missed work by scanning unacknowledged outbox rows. Polling this internal repair index never replaces native worker dispatch.

For a single incoming case transaction use one stable case ID alongside its scoped release and business key. The case bridge fixture intentionally links the frozen generic pure fork workflow as a separate installation example. It is independent of the inspection workflow and cannot be used as a grant for that workflow. All live references must resolve in a registry trusted by the receiving service.

## ADR 052 · Independent operational responsibilities

The registry publishes immutable scope, deployment and policy generations. The metadata-only directory enumerates routing heads. Case and Agent services own separate projections joined through durable messages. Metering owns actual usage and external liability evidence. Read services expose scoped commitments without delegating database credentials. See [operations](operations.md), [settlement](settlement.md) and [queries](queries.md). This change preserves all frozen service and NATS contracts.
