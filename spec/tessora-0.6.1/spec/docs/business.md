# B03 · Business workflow language and lifecycle

## Compilation

The opt-in business.tessora.io/v1alpha1 grammar in contracts/workflow.schema.json belongs to case-1. Never feed it into the core parser. A source is JSON or its strict YAML equivalent. Reject anchors, arbitrary tags, merge keys, implicit times, duplicates, expressions and executable strings. An LLM may propose a document using authorized metadata and diagnostics. It has no publish, start or grant authority. Store canvas positions separately by source hash and node ID. Changing layout cannot change a release.

Require unique node IDs, one start with no dependencies and one end, all nodes reachable from start and able to reach end. All other nodes need at least one predecessor. Reject unknown references and cycles before resolving rework. Compute each IR level by removing the entire current zero-indegree set sorted by ASCII ID. Preserve the original array order in H(source). Pin the selected evaluator, levels, exact source hash and local dependencies in case-ir. Sign the release payload containing H(IR), H(source), independent authorship and the frozen catalog digest. Child bindings resolve to H(child release payload). All other binding IDs resolve to immutable descriptors. Reject duplicate, missing or orphan bindings. A referenced source principal uses H(opaque internal ID) in the fixture profile.

Bindings are either input, input.field, steps.node or steps.node.field, with further dot-separated object fields allowed. Each segment matches the token grammar. Resolve against closed schemas. A reference must dominate the consumer on every reachable path. Reject absent, nullable where required, ambiguously typed, future, unselected branch or unauthorized values. Arrays can only be iterated through map. Bind digests to immutable bytes and record provenance, type, classification and revision. Overwriting a prior revision is prohibited. The launch input field is H(application input). The inspection fixture resolves an opaque document handle and its verified assertion payload exposes an integer score. Compile-time registry adapters supply typed decoded views. A naked digest cannot satisfy an untyped input.

| Kind | Readiness and output |
|---|---|
| start, end | Start once with committed input. End only after every selected dependency and protected obligation settles |
| human | Issue a task bound to target, seat policy and revision. Emit a decision receipt on approval |
| agent | Create one durable session for this generation. Emit only validated final output |
| invoke | Dispatch an immutable bridge request. Pure/read requires null approval. Protected requires an eligible human receipt or selected approving merge |
| decision | Evaluate a pinned table against one bound field. Store explanation and typed output |
| choice | Map exactly one scalar decision output to one direct successor. Every possible output needs a route |
| merge | Wait for the selected branch of its named choice. Propagate that branch's typed output and authority provenance |
| join | Wait for every declared active predecessor exactly once. Never infer a skipped branch outside a merge |
| timer | Set UTC due at activation plus seconds. Late execution is allowed once, early execution is forbidden |
| signal, assertion | Wait for one declared source, correlation, payload schema and generation. Different authority rules apply |
| map | Freeze a list, validate unique item identities, invoke the signed child with each item as input and collect by original index |

Require each choice to reference an immediately preceding decision. Its outgoing edges must equal the route targets. For this profile use distinct targets, no cross-branch edges, a single matching merge and non-overlapping regions. All paths from a selected target must lead to its merge. A skipped branch issues no tasks, timers or grants. Reject a route pointing outside the region or a merge that drops a reachable branch. A selected approving branch may forward only the same target. A human approval may authorize at most one protected consumer for that generation. A new effect requires a new decision.

Use H(item) as the immutable map item key. Reject duplicate keys, more than 256 items or child depth beyond eight. Concurrency is the minimum of authored parallel, 32, service capacity and current scope allowance. Empty input produces an empty ordered collection without dispatch. Do not publish partial output. A blocked child blocks aggregation. Preserve successful siblings on retry. Cancellation fences new children and propagates cancellation to each active child before final closure.

## Case state and bounded return

The application can maintain additional stages. The platform uses a single authoritative lifecycle.

| Current | Trigger | Next and durable action |
|---|---|---|
| Absent | Authorized start | OPEN, revision 1, version 1, unique business key |
| OPEN | Only outstanding waits | WAITING with durable deadlines |
| WAITING | Eligible input, timer or result | OPEN, consume once and schedule selected work |
| OPEN or WAITING | Missing evidence, impossible continuation or exhausted budget | BLOCKED with explicit reason and incident |
| OPEN or WAITING | Suspend | SUSPENDED, stop new admissions and promotion, preserve prior state and evidence |
| SUSPENDED | Reauthorized resume | Recompute readiness and overdue timers, enter OPEN, WAITING or BLOCKED |
| BLOCKED | Authorized disposition | Resume only after cause clears and evidence is verified. Never retry an unknown write |
| Nonterminal | Cancel | CANCEL_PENDING, fence generations and stop admissions |
| CANCEL_PENDING | All obligations resolved | CANCELLED, store disposition and outstanding compensation links |
| Active | Business rejection | REJECTED once obligations are resolved |
| OPEN | End selected and all obligations closed | COMPLETED with output digest |

Every accepted case command increments version exactly once. Journal sequence is independent. An activation generation is strictly increasing per case and node and survives revision changes. Atomic activation uniqueness is (case, node, generation, item). Use single for non-map work. Administrative suspension does not extend absolute deadlines or authority. Record elapsed timers and defer promotion. A terminal case never reopens.

A human return is legal only with a configured dominating ancestor returnTo. Treat the return as a new revision request, outside the DAG. Freeze downstream admission and solicit a correction from the originator. On correct, increment revision and affected generations, recompute changed inputs and invalidate affected seats, tokens, pending proposals, grants and assertions. Preserve history and unresolved effects. Reject a return across a committed protected action until explicit compensation or reconciliation. At the fourth request with a limit of three, block without creating revision 5. Count at case scope, including returns from different nodes. No hidden loop or automatic approval is permitted.

## Durable input matching

Match tenant, namespace, case, node, source, generation, name and correlation. The active case ID is the default correlation. A signed release may pin an application resolver for a resource-specific value. Reject an expired item at equality. For an ordinary signal, authorize early receipt for a known future wait, buffer with expiry and consume the oldest eligible item under the activation lock, ordered by received, source and nonce. Resolve each declared wait independently. Equal transport keys and payloads replay. The same source nonce with different content conflicts regardless of key. A second signal cannot advance a different wait or a later generation.

Assertions require an active wait, verified service and detached signature, exact audience, issuer, nonce, issue and expiry, revision, generation, correlation and independently recomputed fact binding. Verify issued ≤ now < expires. Allow at most 300 seconds of signed life for the pilot. Reject an earlier generation even if its signature is current. Never accept a signal as an assertion, vote, delegation or grant. The frozen authorization service performs its own checks before any protected write.

Create deadlines under lock from database UTC. Unique timer identity includes node, generation and kind. A signal or assertion arriving at or after due loses to expiry even when the timer worker is late. On wait expiry block and escalate. Reissuing a wait always creates a new generation. Retain old deliveries for audit without letting them satisfy it.

## 0.5.2 integration

Use the enterprise key rules of queries.md. Cases expose appliedSeq independently of lastSeq. Follow the contiguous reduction contract in operations.md.
