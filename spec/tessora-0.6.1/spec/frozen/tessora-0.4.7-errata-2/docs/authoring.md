# F01–F05 | Authoring, release and interoperability

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Sources and diagnostics

Accept one UTF-8 YAML or JSON object. Reject duplicate keys before conversion to a map, non-string keys, tags, anchors, aliases, merge keys, implicit timestamps, non-finite numbers, floats, octal forms, leading plus, ambiguous booleans and integers outside ±(2^53−1). Unquoted booleans and null are lowercase JSON forms. Quote text that resembles other scalar forms. Never expand environment values. Enforce 1 MiB source size, maximum decoded depth 64 and 256 nodes per workflow.

Use identifiers.schema.json. A subject token or node ID is one lowercase ASCII letter followed by up to 62 lowercase letters, digits, underscores or hyphens. Reject any newline, trailing whitespace, dot or wildcard in a token, even if a particular regex engine accepts a final newline. Dotted names consist of these tokens. Versioned references require exact major.minor.patch without ranges. Resolve within the pinned namespace. Server-generated IDs use a lowercase type prefix followed by an opaque lowercase UUID encoding without punctuation. Business keys are separate. Reusing IDs across object classes conveys no authority.

Every invalid input yields a stable code, JSON pointer, explanation and optional source range. Root pointer is the empty string. A duplicate points at the repeated key. Report the first error by validation phase and then escaped pointer and diagnostic code. Never return an internal lookup exception as successful rejection.

| Phase | Diagnostic codes |
|---|---|
| Decode | YAML, EMPTY, KEY, DUPLICATE, TAG_ALIAS, AMBIGUOUS, INTEGER, LIMIT |
| Shape and graph | SCHEMA, DUP_ID, START, END, MISSING, CYCLE, ORPHAN |
| Binding | UNRESOLVED, MANIFEST, ANCESTRY, BIND, PORTS, TYPE, JOIN_TYPE |
| Permission and release | PROFILE, ISSUER, DECISION, GRANT, GRANT_MISSING, GRANT_MULTIPLE_CONSUMERS, GRANT_UNUSED, TARGET_CHANGED, APPROVER, PRECONDITION, MATCH, HEADER, SIGNATURE, EXPIRED |

## Types and data flow

Ports reference named types in a lock-pinned dictionary such as examples/types.json. Lower scalar abbreviations to their registered definitions. Allow strings, booleans, bounded integers, string enums, closed objects with explicit required fields, homogeneous arrays with an item schema and explicit nullable type unions. Support digest-pinned acyclic local references after expansion. Reject unknown keywords, open objects, conditions, remote references or unbounded recursive unions in authored port types. Internal platform schemas may use richer validation keywords. Identical pinned platform types are assignable by digest.

A source is assignable only if all possible values satisfy the consumer. Source types must be a subset, nullable cannot flow to required non-null, source enums must be contained, integer bounds must fit, required properties must be guaranteed and extra properties must be accepted. Recursively check array elements. Require identical consumer pattern and format constraints unless the source is a proven narrower finite enum. Reject anything undecidable. Check shape and size at runtime as well. References are whole paths such as inputs.text or steps.join.count. Every field must exist and be guaranteed present. No implicit array indexing, sibling visibility or ambient globals.

| Node | Static output and activation |
|---|---|
| start | The declared input ports, exactly one source with empty needs |
| task | Locked capability outputs, bind every required port exactly once |
| join | Closed object keyed by each predecessor ID with that predecessor's output object |
| end | Exactly one sink, explicit bind covering all declared workflow outputs |
| signal | Validated declared payload fields from the selected event |
| assertion | Verified projection only. Match exposes intent and retains the proof internally |
| human | Approval yields grant. Other outcomes cannot activate grant consumers |
| map | results is an ordered array of the child workflow's declared output object |
| timer | fired_at is a UTC string and generation is a positive integer |
| agent | Locked agent output ports after final schema validation |

Check every node reaches the single end. Reject unresolved children, cycles and child depth above eight. Core uses acyclic all-of dependencies. Compute ready levels by repeatedly removing the current zero-indegree set in ascending ASCII ID order. Preserve authored array order in the semantic definition, exclude layout and comments, canonicalize object keys using RFC 8785, then SHA-256. The source hash covers the parsed definition. IR contains the definition, levels, output type map and exact dependencies. Hash the canonical IR separately. Hash types and individual manifests independently. An exact source reordered only by object keys must yield identical digests. Layout uses a separate sidecar keyed by source digest and node ID.

## Profiles and publication

M0 documents forms, not enabled execution. K01 implements the core fork. K04 adds map. B01 owns timer and signal. B02 adds human approval. B03 adds assertion, bounded rework and conditional outcomes. B04 adds agent. M0 reserves the business forms in workflow.schema.json. The complete choice, return target, escalation and decision table extensions require a versioned schema update at B03. Return is 422 until configured. No parser may silently execute a later profile.

Publication follows DRAFT → VERIFIED → APPROVED → PUBLISHED → DEPRECATED → RETIRED. REVOKED immediately denies new claims. Confirm signer, image repository and digest, SBOM, review policy, manifest tests and namespace approval. A trusted registry supplies the missing signature and provenance attestations for a deployment. Independent approval is mandatory for protected capabilities. Reject incompatible replacement under the same version. No new pins to deprecated versions. Retire only after live pins drain. Multi-handler workers load code at image startup. No workflow supplies executable code.

Pin all child, schema, model, prompt, policy, price and image dependencies. Only unused categories may be empty. Validate effective release signature before starting or resuming. Migration requires suspension, drained leases, no pending result or unresolved effect, source and target digests, tested mappings of state, timers and waits, a snapshot, approval diff and independent authorization. Atomically switch after a version check. On failure retain the suspended source. No migration rewrites past provider outcomes.

Studio, CLI and LLM generation publish through the same path. Expose only authorized metadata. An n8n import produces a disabled draft and a loss report. Preserve supported triggers, constants and validated bindings. Reject secrets, scripts and unsupported branch semantics. BPMN and DMN compatibility is conceptual and restricted to the described business subset.

## Publication checks added in 0.3.3

Require action and authority on all write manifests. Forbid both on pure and read manifests. Resolve the manifest by exact reference before checking grant obligations. Perform grant-use cardinality checks over the entire resolved graph before reachability shortcuts. The semantic diagnostics take precedence for missing protected grants even where the effect fixture schema can also flag a missing property. See effects.md for the precise artifact roles, target preimage and consumer rules. Compile only approved assertion names bound to closed input schemas. A signed release must include the authenticated author, independent publisher, issuer and issuance instant.

Release artifacts use the 0.4.1 interpreter semantics. The fixture catalog retains synthetic unpublished @1.0.0 labels. Production metadata is immutable. A registry that already published the former contract must issue a new version and regenerate dependent bindings, IR, hashes and signatures.

## Dependency keys and policy binding · 0.3.3

The key of capabilities and images is always the invocation node ID. The key of children is the parent map or subworkflow node ID. In IR, dependencies.types holds the type dictionary digest, dependencies.capabilities and dependencies.children hold separate node-indexed maps. A node named types is legal. A versioned name is a value in the graph, never a map key in these indexes. Two nodes invoking the same version require two entries. Resolve each uses or child reference exactly and reject missing, duplicate, orphan or inconsistent pins. Policies, models, prompts and pricing use declared local binding IDs resolved within the signed release. For the pilot the binding ID is approval.

