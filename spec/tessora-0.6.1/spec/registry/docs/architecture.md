# 0.5.3 · Unified Capability and Artifact Model

## ADR 053.1 · One authority for callable contracts

A capability declares an operation, typed input and output, data sensitivity, permission set, effects and execution limits. A binding selects an implementation. An exposure selects a caller-facing representation. A skill is instructional content. Neither an exposure nor a skill grants permission. Registry publication cannot provision an identity, enroll a worker, enable a model or issue a kernel grant.

```mermaid
flowchart TD
    S["Skill and authoring"] --> R["Artifact registry"]
    R --> V["Authorized views"]
    V --> P["Compiler or caller"]
    P --> G["Live policy and admission"]
    G --> B["Pinned binding"]
    B --> W["Worker or adapter"]
    B --> M["M2 workflow or agent"]
    W --> E["Controlled effects"]
    M --> E
```

The M2 control plane hosts a registry module, separately authorized for publication and discovery. Store immutable canonical content in the scoped artifact store. Use SQL for version ownership, index and dependency projections, lifecycle, receipts and publication outbox. Cache only signed bytes and expiring visibility results. The database and current policy remain authoritative after broker or search outages. NATS remains mandatory for native dispatch. Worker applications see only local Runtime transports. Registry code never reaches kernel tables or dispatch subjects.

| Artifact kind | Payload and trust check |
|---|---|
| schema | Closed JSON Schema 2020-12 document. Local references only. Resolve without network |
| capability, binding, exposure, target, skill | Matching local schema. A target names a preapproved external operation, never a URL supplied by an author |
| workflow | Root M2 release payload with verified signed-release, IR, dependencies and deployment |
| agent | Root agent schema with trusted profile, tool, model and price pins |
| decision, policy | Root decision-table or governance schema and live policy head |
| prompt | Canonical JSON string, maximum 32 KiB UTF-8. Untrusted instruction content |
| runtime | Verified frozen Runtime manifest referenced by digest. Registration stays with its original authority |

Root M2 artifacts retain their existing readers and publication rules. Registry entry digests are additional references. Never substitute an entry digest for a release digest or frozen capability identifier. Existing M2 tool definitions remain derived compatibility views. Reject differences in effect, schema, permission, timeout or call cap. A single-permission tool cannot represent a multi-permission contract without enforcing all permissions behind the view. No generated adapter may drop a constraint.

## ADR 053.2 · Composition and resolution

Resolve the exact bundle, entry, target, implementation version and adapter before admission. Pin those values in the activation evidence. A workflow binding calls an approved deployed case-1 release with explicit input mapping, correlation, cancellation and result schema. A waiting human step returns pending. It never consumes a worker slot. A workflow activation creates one scoped business key from the activation digest. Recover a lost start through its original receipt. An agent binding opens one M2 session through the existing Case–Agent protocol. Bound maximum turns, context, tools and accounting before sending. Record all descendant effects. Cycles through aliases, agent tools or nested workflows count toward the same closure check.

A worker binding references the exact approved native capability manifest. Use an existing permitted kernel workflow and Errata 2 Bridge for execution. If no such workflow or mapping exists the binding cannot be activated. External bindings run through a registered adapter worker with an independently approved target and controlled egress. Only the authorized effect service may perform protected writes. Neither binding type adds an operation to the kernel. Direct adapter writes outside approved effect contracts are forbidden. No implicit HTTP worker transport is introduced.

The highest downstream effect and classification and union of required permissions are minimum declarations. Order effects pure, read, write, protected. Pure operations have no external I/O. Read includes disclosure risk. Write requires a stable operation key and independent reconciliation. Protected additionally requires approval evidence and the frozen effect protocol. A write cannot use safe replay. A forbidden replay requires lookup or manual disposition after ambiguous delivery. Timeouts never prove nonexecution. The effective classification includes inputs, prompt, retrieved context and returned artifacts. An unknown effect prevents activation.

## ADR 053.3 · Staged availability

0.5.3 can publish, inspect, discover and project without 0.5.4. Invocation is via existing approved M2 callers using the invocation envelope as audit evidence. There is no generic execute-anything endpoint. 0.5.4 adds a separate planner and admission domain. The original local operations profile and all historical readers remain independently versioned.
