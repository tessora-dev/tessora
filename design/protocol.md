# Implementation defaults and conformance profiles

## M1 reproducibility

- Parse UTF-8 without duplicate keys, aliases or custom tags. Reject unknown properties. Enforce 1 MiB source size, 512 nodes, 64 fork branches and 64 KiB serialized messages. Return LIMIT_EXCEEDED with the offending JSON pointer. Treat node IDs as case-sensitive within a definition.
- Allow only task, fork, join and end for M1. Fork must dominate its join. Each branch must have one disjoint path to that join. Disallow cycles in M1. For M2 allow returns with maxVisits per node per scope. Check the counter before activation. On exhaustion open LOOP_LIMIT. Map iterations use separate scopes.
- Resolve fixture manifests by the pair name and version in examples/length.json and examples/echo.json. A development lock is a JSON object keyed by exact uses value with the SHA-256 hex of the canonical manifest as value. Production entries also bind image, schema, grants and provider digests. Compute lockDigest from the lock, then release digest from {"graph":graph,"lock":lock}. Verify server-side using the approved catalog. The digest encoding is lowercase hex. Sort nodes by ID before digesting this graph profile. Preserve order of all business arrays.
- Start grants from the authenticated subject. Use synthetic input {"text":"hello"}. Length counts Unicode code points in a valid UTF-8 string with no normalization. Echo preserves the string exactly. End bindings form the terminal output in the RUN_COMPLETED event. Only a validated success payload creates the ok edge. Failure and unknown use kernel failure rules.
- Use isolated pools length and echo for the two-worker demonstration. The message examples separately illustrate a shared cpu pool supporting both capabilities. Worker identity comes from its verified session. Publish with Nats-Msg-Id equal to the envelope id. For shared pools resolve namespace via the stored dispatch. Validate subject, principal and grant in addition to the payload.
- Claim and renewal use HTTP. Commit claim before work. Include dispatch, worker and attempt in the claim receipt. A duplicate identical request returns the original body. An expired receipt conveys no authority. Publish result once per attempt with the same ID on transport retry. Do not include raw access tokens. Use stable string reason codes for failure. Unknown payload contains the operation key and reason.
- Derive the task claim request key from dispatch ID and worker session. Each renewal has a distinct key. Give one event sequence per run per transition event under the run lock. Runtime events include RUN_STARTED, FORK_OPENED, TASK_QUEUED, TASK_CLAIMED, TASK_EXPIRED, TASK_SUCCEEDED, JOIN_RELEASED, RUN_COMPLETED. Additional events must preserve that partial order.
- SQL roles use SET LOCAL via parameterized set_config for both scope settings on every transaction. Grant only necessary privileges, no BYPASSRLS, separate migration owner. Cross-namespace scheduling enumerates authorized partitions, never turns off policies. HTTP command receipts may use inbox with a source derived from actor, verb, route and target. History and outputs are append-only to runtime roles. Build a separate migration for each new domain.

## M2 service contracts

Fixture behavior is deterministic. Register the following uses identifiers with suffix @1.0.0. The procurement fixture is a scenario graph. These providers are integration requirements for the implementer. The two M1 manifests are the only shipped provider manifests.

|Provider or task|Input|Output and effect|
|---|---|---|
|procurement.review|doc artifact|incomplete for missing warranty, otherwise ok. Persist review report and document hash.|
|correct|new file from requester|submit stores next case request under compare-and-swap before review.|
|buyer|current requisition and policy snapshot|approve stores buyer assignment. Retain a distinct audit record on return.|
|procurement.rfq|doc|ok returns bids as sealed list of vendor, whole-TWD amount string and compliant boolean. reissue opens fresh round.|
|procurement.compare|bids|ok emits report as artifact reference with comparison. No authority to award.|
|inspect|bids|submit emits notes string signed by actual buyer.|
|recommend|report and notes|submit emits vendor, amount, currency, evidenceDigest and rationale. Require offer membership and exact price.|
|procurement.award|amount and case currency|ok emits role by award.json. Validate unsigned whole TWD and convert exactly.|
|procurement.additional|award|ok only after independent required reviews. Reject terminates.|
|procurement.route|role|emit the exact value none, head or executive. No default.|
|erp.order|award and implicit kernel approval evidence|ok emits poId after one confirmed PO.|
|delivery|poId and shipment correlation|received emits receipt as immutable reference. On timeout a buyer may extend or withdraw.|
|procurement.compensate|case PO and ledger|ok only on confirmed undo. An incident freezes the case.|
|procurement.acceptance|receipt|ok after two distinct eligible signatures or defect to await a fresh shipment.|
|finance.match|poId and correlated invoice|ok emits payable with immutable vendor, destination reference, amount, invoice and hash. mismatch opens repair.|
|repair|corrected invoice reference|submit writes a new invoice version. Changes to award data require a new award cycle.|
|erp.pay|payable and implicit kernel payment decision|ok emits receipt after provider confirmation. No outcome edge on uncertainty.|

The service receives the explicit binding plus authorized server-side evidence handles only. A call is a durable child execution with its own state and timeout. Human assignment keys are resolved server-side. A repeat visit never reuses an earlier decision. For fixture paths, split.* represents both branch completions reaching the paired join. A release must resolve the full set of providers and policies before execution.

## State and failure fixtures

Kernel tests run with a virtual UTC clock. Use signed-in synthetic actors scoped to acme, with lab for M1 and an isolated test instance of finance-prod for M2. Never infer a deployment target from a fixture filename. Simulate termination at every SQL commit, broker acknowledgement and external response boundary. Persist an independent fake-provider ledger across process restarts. The legal recovery result is one effect plus one accepted receipt or an unresolved incident. A second transfer fails the test.

## M3 compatibility contract

All adapters produce a draft, a source digest and diagnostics with severity, JSON pointer, source node, target node and reason. Block unknown credentials, arbitrary code, unsupported expression effects and ambiguous item relationships. Export an explicit graph when structured syntax would change control. Require review for branch order changes. Tool invocation and imported connectors use the same authorization gate as native nodes.

## Error registry

|Code|Handling|
|---|---|
|INVALID_SCHEMA, UNKNOWN_PORT, PATH_UNAVAILABLE, UNRESOLVED_CAPABILITY|422, compile failure, no release|
|ACCESS_DENIED, HIDDEN_RESOURCE|403 or 404, redact details and audit|
|REVISION_CONFLICT, STALE_LEASE, KEY_REUSED|409, refresh before new action|
|NO_CAPACITY, RATE_LIMIT|429 with server delay, no budget spent by admission|
|BUDGET_EXHAUSTED|Durable suspension and owner notification|
|UNAVAILABLE|503 with bounded backoff for safe operations|
|UNKNOWN_OUTCOME, MISSING_EVIDENCE, LOOP_LIMIT|Durable incident with allowed recovery operations|
