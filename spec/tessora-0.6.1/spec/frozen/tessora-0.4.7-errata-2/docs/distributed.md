# Distributed execution foundation

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Scope and source of truth

0.4.1 freezes the M1 execution profile. Enable start, task, join and end at K01–K03, then map at K04. Use the isolated K05 fixture for generic effects only. Human decisions and agents require later profiles. The 0.4 execution, transport and storage chapters govern M1 mechanics.

The design targets a Go kernel with PostgreSQL, required NATS JetStream and immutable object storage. A worker is an authenticated process hosting one or more handlers. A task is one invocation. An attempt is one timed ownership interval. Neither a Pod nor a NATS delivery identifies an attempt.

```mermaid
flowchart TD
  A[Compiler] --> B[Signed release]
  B --> K[Kernel]
  K --> D[(PostgreSQL)]
  D --> R[Outbox relay]
  R --> J[JetStream work]
  J --> W1[Count worker]
  J --> W2[Echo worker]
  W1 --> S[JetStream results]
  W2 --> S
  S --> I[Result inbox]
  I --> D
  D --> P[Applier]
  P --> K
```

## K01 publication

An unwrapped binding string is always a path. A task binding such as `{"literal":"steps.join.count"}` is that exact string. A literal object has exactly one outer key. Validate its value against the closed input schema and size bound. Never interpolate strings. Reject null on non-nullable ports, ambiguous wrappers, references to optional fields and references outside the ancestor set. Author comments, visual coordinates and display metadata belong in a separate sidecar keyed by source digest and node ID. Ignore the sidecar for every executable hash. Decode conflicts use the first duplicate in byte order. After decoding sort by phase, escaped pointer bytes and code.

The catalog is a compatibility bundle. Derive the logical interface digest from the canonical object with uses, inputs, outputs, effect, approval, reconcile, permissions, replay and types, where types is the dictionary digest. The implementation digest covers the full capability manifest including image, resources and signer. The signed release execution map has exactly the task node keys. Require implementation to equal capabilities[node] and verify the image and interface independently. Changing code requires a new release. A deployment revision records approved placement. Deployment changes can disable an implementation or restrict network and placement within signed bounds. They cannot replace the image, pool, trust, region or class silently. Disable and requeue incompatible unclaimed work. A revoked trust binding fences active work.

Use the registered defaults and administrative ceiling at publication. For each field reject a node value greater than its default. The effective value is min(node override or default, ceiling). Reject missing limits, attempts below one, and an effective queue or attempt duration exceeding overall duration. Zero tokens or cost permits no metered usage. maxParallel counts live dispatches per scoped release and node. maxAttempts counts claims including explicit relinquishment. Queue expiry consumes no attempt. Sign the complete execution map. A later tighter policy blocks incompatible new admission and requires republication. No scheduler can silently rewrite a signed limit. Administrative revocation remains immediate. Set class from the approved resource class catalog. The cpu profile requires gpu zero. GPU profiles require an exact accelerator partition. Unsupported classes fail publication.

## K02 transactional algorithm

Use READ COMMITTED with explicit row locks, predicates and unique keys. The scope and authenticated command are immutable inputs. Lock case when changing it, run, task, attempt, adapter call, subject binding, effect, grant, incident, worker session, dispatch, scheduling, capacity and hold rows in that order, skipping unused classes. Lock multiple rows of one class by full key. Discover candidates without holding locks and recheck every guard after locking. Use the shared run lock exception for effect begin. A drain never walks tasks under a session lock. A sweeper never holds a quota lock while acquiring task locks. Capture one UTC instant after locking. On deadlock or serialization abort retry the same identity at most five times, then return dependency_unavailable with no new receipt.

Allocate run sequence under the run lock. Map eventId to history.event_id, at to at_time, and event.kind and event.body to the corresponding columns. Commit the ordered history, projections, receipts, timers and outbox in one transaction. Increment runs.version once per committed graph transition batch and cases.version only for case mutations. History seq counts events independently. An append after terminal state is audit-only. Unknown revisions freeze replay at the last verified sequence. Rebuild decisions from the pinned IR and recorded inputs without time, network, model calls or redispatch. Database sessions, quota counters, broker cursors and live leases require independent operational recovery. Never reconstruct live authority from history alone.

The transition catalog is exhaustive for revision 3 M1 run events. A graph step uses the run lock. Store ancillary control-plane updates in the operational tables and receipt log. Create case_events under the case lock for case_created and run_attached with immutable case ID and optional run ID. Use version 1 for a new run_values row and compare-and-increment for replacement. Named committed outputs remain immutable.

| Condition | Token or state decision |
|---|---|
| Start | Materialize BLOCKED tasks and emit all initial edges in target order before TaskReady |
| Single predecessor | Consume its success token once before READY or pure evaluation |
| Multiple predecessors | Freeze the complete needs set. Require all successes in the same generation and item. No implicit choice |
| Duplicate arrival | Same digest is a no-op. Different digest quarantines evidence and blocks the run |
| Join | Under one transaction consume all, set emitted and project predecessor objects by node ID once |
| Failed or cancelled predecessor | No success token. Hold for recoverable incident or fence descendants on termination |
| Skipped edge or alternative merge | Unsupported in M1. Reject at publication. Future choice semantics cannot change these releases |
| End | Consume dependencies, validate bindings, persist output digest and terminal outcome together |
| Empty runnable set | WAITING only with a durable wakeup or incident. Otherwise fail the invalid graph |

Use the source node ID as edge and the empty item sentinel for top-level tokens. Retain the immutable output reference in the generating event. Pure steps run in ASCII node order, at most 64 per transaction. ContinuationQueued represents an immediate internal timer with a fresh generation. On firing, re-evaluate enabled nodes under lock. Dispatch timers, leases and renewals use their dispatch or attempt rows directly. TimerArmed and TimerFired cover explicit durable retry and wake rows. RetryDue consumes a fired retry in the same transaction. Use delay min(60, 2^(epoch − 1)) seconds from the failed attempt, with epoch one yielding one second. If no eligible future attempt fits the remaining overall window, open an incident immediately.

A live claim or queued dispatch keeps a run ACTIVE. On suspend stop new admission and claims. Close queued dispatches through QueueExpired when their deadlines pass. Allow renewal to existing hard deadlines and persist pending results. Defer promotion, joins, retries and timers until resume. Drain to SUSPENDED once no live attempts remain. Cancellation atomically fences open tasks, closes reservations and marks pending inbox entries STALE. A map parent queues durable child cancellation commands under its own lock. Recheck parent authority before further child admission. Never undo a confirmed obligation.

## K04 map

The source is a typed array of closed objects. itemKey names a required token-valued property. Freeze ordinals from zero, reject duplicates before starting any child and bind the entire element to the child's sole input named item. No ambient parent data is visible. Optional project maps output aliases to required child output field names. Absence selects the entire child output. Validate both directions at compile time. Pin children[node] to the signed child payload digest. Child runs inherit scope and case, have their own history and cannot increase parent limits. Reject recursion, cross-scope children and depth above eight.

At most min(maxConcurrency, 32, available capacity) children are live. Allocate by frozen ordinal. Commit the parent link and new child atomically under case and ordered run locks. Child completion is a durable notification. Under the parent lock compare child ID and verified terminal output once. Stop admission on unresolved child failure. Terminal failure cancels unfinished siblings and fails the parent after fencing. No silent omission or partial success. An exclusion is an explicit typed child result and occupies its ordinal. Empty input yields results equal to [] with no child runs.

Arrays above 65,536 canonical bytes use page-manifest. Divide greedily into the longest contiguous arrays of at most 65,536 bytes each. Reject an individually oversized element. Page digest covers the canonical page array. Verify refs, count, contiguous first offsets, final total and item types. Aggregate digest covers the canonical manifest. Store the page descriptors and ordinals immutably. Regenerate results in source order even when completions arrive backwards.

## Recovery example

examples/fork-history.json is a deterministic projection fixture. Both branches are RUNNING by sequence 9. Interrupt the count worker immediately before its result, after echo succeeds at 11. With no durable count result, expire count epoch 1, append AttemptLost, arm a retry, then claim epoch 2. Reject an epoch 1 result arriving afterwards. If the interruption occurs after committing ResultAccepted instead, recover the proposal without another claim. The supplied success trace uses one frozen instant and synthetic message content hashes. It ends with one JoinFired and the object {"count":{"count":7},"echo":{"text":"Tessora"}}. No provider or broker credentials are required to inspect it.


## Frozen core addendum

Use the catalog pinned to the run edition. Only the RecoveryAccepted transition in recovery.md admits an adopted proposal without a worker inbox row. Ordinals in simulation.md are harness inputs only.
