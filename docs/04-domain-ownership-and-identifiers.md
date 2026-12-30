# Domain ownership and identifiers

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [authority](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md), [identifiers](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/contracts/identifiers.schema.json). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Use opaque IDs generated on the server. Examples use readable IDs. Resolve every resource under authenticated tenant and namespace. A business key has no security meaning.

|Entity|Identity and invariant|
|---|---|
|Tenant / namespace|One tenant owns each namespace. Internal IDs survive display name changes. Scope every lookup, cache key, object and subscription.|
|Case|Unique business key per namespace. Holds document heads and links many executions. Optional for technical runs.|
|Release|Immutable graph, bindings, schemas, policies for business routing and package digests.|
|Execution|One invocation of one release. Child runs carry parent activity, root execution, case and budget root.|
|Token|A single right to advance a specific path. A fork assigns a distinct branch identity.|
|Activity|One node visit in one scope and iteration. A return creates a new visit.|
|Task / attempt|A logical job can have many attempts. Exactly one accepted result per task.|
|Grant / lease|A grant bounds resource access. A lease fences task ownership. Both expire.|
|Event|Immutable fact with aggregate sequence. Correlation groups related work. Causation identifies the immediate trigger.|

## Persistent invariants
A terminal execution cannot advance. A stale result may contribute evidence of spending or external effects, never a second transition. Every accepted state change commits its event and outgoing work together. All times use UTC instants. Business deadlines record calendar, time zone and the computed instant. Use database time for lease expiry.

## Package layout for Go
Place deterministic evaluation in internal/kernel. Use internal/store for SQL, internal/transport for NATS and HTTP, internal/policy for decisions and internal/registry for locks. The kernel receives facts, time and IDs explicitly. It performs no network calls.
