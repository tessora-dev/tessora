# Tessora 0.6.1 | Source-level gap analysis

20 December 2026 · Static engineering review · Core 0.4.7 Errata 2 frozen

## Decision

Keep the running generation on its original reader and reconcile the next generation behind versioned boundaries. The first useful engineering slice is a scoped fork that survives a lost reply through the frozen Bridge. Do not start by replacing Studio or adding another model provider. Both depend on stable identity, execution and accounting evidence.

The 0.1 label in README.md describes the baseline. The pinned tree already contains durable workflow execution, JetStream delivery, human authorization, procurement guards, agent turns, SDKs, Studio, Kubernetes templates and recovery drills. A greenfield estimate would discard valuable work. The largest incompatibilities are the wire identity and Runtime model, application ownership of effects, and the shape of the ledger.

## Evidence boundary

The private [main snapshot](https://github.com/tessora-dev/tessora/tree/d06cdbba0b289d38a408caab6b28cdc68ec47cb6) has commit **d06cdbba0b289d38a408caab6b28cdc68ec47cb6**. The GitHub page and the ZIP comment agreed. Archive SHA-256 is a8315bba45b353d167c8247edcd7470d26a169f91cbcdf419c0a3a7655083c06. The comparison target is the expanded spec/ tree from Tessora-v0.6.0-Specification.zip with SHA-256 c3804d39d1638996d06616d152af2a9ced11846c8ebe2c564c89b7679d2ebc83. This supersedes the access-blocked W08 result in 0.6.0. No product file was changed.

Scanned 242 files, including 98 Go files, 29 Go test files and 83 Go test-function declarations. source-index.json contains member digests and declaration lines. The audit compared literal and composed router registrations, actual server mounts, CLI, compiler, store, SDK, broker, SQL declarations, tests and deployment manifests. No external service, uncommitted changes or hidden deployment configuration was examined. Static findings describe the snapshot, not live behavior.

## Checks actually performed

| Check | Result | Interpretation |
|---|---|---|
| Python fixture verifier | PASS | Three schemas, two manifests, two graphs, seven routes, six award vectors, two negative checks, message pair and 44 operation shapes |
| Python SDK unittest | PASS | Two tests for closed ports and sealed comparisons |
| Legacy SHA256SUMS | 51 of 54 entries matched | contracts/openapi.json, design/backlog.md and tests/verify.py differ. Preserve the historical list and investigate provenance before signing a new release. No inference of tampering. |
| Go vet, build and race tests | NOT RUN | The installed go command rejects the version subcommand. A Go 1.24-compatible toolchain was unavailable. |
| PostgreSQL, JetStream, browser tests, staging and benchmarks | NOT RUN | No environmental or runtime conformance claim. Earlier 0.6 database checks concern the target DDL only. |

Reproduce from the pinned checkout with python tests/verify.py, then run python -m unittest -v from sdk/python. At the root run sha256sum -c SHA256SUMS. Keep this expected mismatch visible. The prior R03 report and design/backlog.md lines 531 onward describe historical tests. T35 is a separate gated harness. Cross-host qualification remains open.

## Highest priority source findings

### 1. Reconcile the public contract before generating clients

The legacy document declares 44 operations. Static registration accounts for 43. The declared POST /v1/namespaces/{namespace}/incidents/{id}/resolve at contracts/openapi.json lines 1055–1057 lacks a matching registration. The distinct purchase command dispatches action resolve in internal/store/purchase.go lines 304–305. It inherits purchase-specific authority. Do not silently alias the two. Add a route parity test, document the unsupported legacy endpoint and implement the reviewed generic incident contract separately.

The development composition in cmd/server/main.go lines 130–209 conditionally layers agent, access and shipment handlers. In cmd/control/main.go lines 142–156 the staging API mounts StagingHandler plus readiness. That handler delegates to executionHandler in internal/transport/http.go lines 36–54. The seven execution routes at lines 119–125 do not expose the complete development surface. Test each deployment mode independently. StagingHandler explicitly limits this canary to scoped service identities. Preserve that restriction. A production human API needs a separately reviewed listener.

### 2. Preserve receipts and fork behavior without changing readers

The source schema pins wf/v1 at contracts/workflow.schema.json line 7. The frozen target pins tessora.io/v1alpha3. Business case-1 and the dataflow-1 wrapper have separate owners. Keep source digests and interpreter identity attached to historical runs. internal/registry/catalog.go lines 18–27 already applies JCS then emits unprefixed hex. The extension digest type includes sha256. Define explicit codecs and vectors. Never rewrite a signed payload in place.

Trace Publish and Start in internal/store/store.go lines 145 and 191 through the scoped command reservation at line 87. Lines 62–83 establish local scope and retry selected transactions. internal/kernel/reducer.go lines 198–242 handles decisions, waits, forks, joins and tasks. internal/store/persist.go lines 16 and 94 links transition state and outgoing work. internal/store/leases.go lines 74–112 rechecks the active grant and attempt before applying results. Preserve these patterns and test their behavior on old histories. Add independent Bridge authorization, nonce, origin and receipt persistence using the frozen contract. A local execution ID alone cannot authorize a Bridge resume.

### 3. Isolate transport migration

The existing path is execution → wf.outbox → cmd.v1 tenant/pool work → SDK HTTP claim and renew → evt.v1 result → Apply. See internal/store/persist.go line 101, internal/transport/broker.go lines 25–42 and sdk/go/worker.go lines 69–92, 140–161, 191 and 209. The SDK explicitly checks the payload namespace. The subject itself lacks that namespace. The target uses ts.v1 with both tenant and namespace, scoped Runtime sessions, private replies and cancellation. Preserve existing epoch defenses. Never bridge by rewriting subjects alone.

Worker.Run calls handle synchronously after a capacity reservation. A goroutine inside handle computes one result. The loop alone is not a multi-binding concurrent scheduler. Keep the accounting primitive, add per-task cleanup, generation fences, bounded parallelism and membership checks. The local handler should hold neither a broker credential nor a controller bearer. cmd/worker/staging.go uses a TLS HTTP client as well. The staging mode therefore also requires reconciliation.

### 4. Move effects out of the purchase transaction

internal/store/effects.go lines 185–276 persists an unknown outcome and guards against repeating the submission on transaction retries. The provider call at line 260 is inside a second scoped transaction with a locked purchase. The fixture owns idempotency and lookup in internal/erp/fixture.go lines 62–100. Keep these tests. Move general intent, grant consumption, outcome and evidence to the frozen effect boundary. Commit intent before external I/O, check the current fence at send and reconcile by the original provider identity. Retain match, award and finance policy in the reference application. No automatic resend on unknown outcome.

### 5. Change the ledger model before enabling paid delegation

internal/store/budget.go lines 16–60 uses namespace and case IDs, hard-coded 100000 and 10000 token limits and two microUSD per token. The existing duplicate-call comparison is worth preserving. No amount of increasing those constants supplies ancestor authorization. Use a separate M2 ledger with verified ceilings, period ownership, links, immutable dispositions and a shared revision lock. Existing HELD reservations must be resolved by the old authority. Do not transfer an unknown provider call to a new key.

### 6. Retain provider-neutral human authority

The named chat routes at internal/transport/access.go lines 128–131 delegate through internal/transport/newchat.go to ordinary human operations. Preserve this separation. Extract message rendering, callback validation and channel identity as optional adapter concerns. Recheck directory membership, delegation, task version, separation of duties and policy at the human authority boundary. Exercise the same denial with the adapter absent. No workflow should require NewChat.

## Workstream decisions

KEEP retains evidence or a bounded component. ADAPT preserves useful behavior behind a revised boundary. REPLACE applies to the named mechanism only. MISSING identifies a specific absent capability. None certifies a complete workstream.

### W01 · v0.5.5 Review Resolution · ADAPT

Procurement ties review to a case and buyer. Its recommendations cannot establish five independent research admissions or a mail grant. Build a synthetic research driver outside procurement. Join each branch by admission, activation and receipt, then revise and reauthorize the merge.

Source evidence includes [internal/store/agent_case.go#L16](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agent_case.go#L16), [internal/store/agents.go#L39](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L39), [internal/store/purchase.go#L312](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/purchase.go#L312).

Acceptance requires the following check. Lose the mail response and revoke before approval in separate runs. Require 285 microUSD in both, one and zero sends respectively.

### W02 · Typed Dataflow & Artifact References · ADAPT

Static source binding and artifact access exist. There is no dataflow-1 envelope or generation-bound resolution receipt in the Go path. Keep legacy binding checks. Introduce a profile-specific compiler and planner resolution transaction with immutable proof order.

Source evidence includes [internal/compiler/compiler.go#L248](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/compiler/compiler.go#L248), [internal/compiler/extended.go#L148](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/compiler/extended.go#L148), [internal/store/artifacts.go#L54](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/artifacts.go#L54).

Acceptance requires the following check. Project first.status to second.record and reject a producer generation substitution before dispatch.

### W03 · Hierarchical Budget Enforcement · REPLACE

reserveUsage locks namespace and case and uses fixed prices. The two-level fixture cannot express the delegation path, call ceilings or a funding period. Retain lock ordering and duplicate-call tests. Add separate M2 posting and liability writers. Drain legacy holds in their original ledger.

Source evidence includes [internal/store/budget.go#L16](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/budget.go#L16), [internal/store/budget.go#L66](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/budget.go#L66), [migrations/008_agents.sql#L3](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/migrations/008_agents.sql#L3).

Acceptance requires the following check. Race a fourth 100-token hold under 300 and repeat after rollback. Reject missing operation links on commit.

### W04 · Database Integrity Hardening · ADAPT

The store uses wf transaction settings. The staging migrator checks 010 and 011 only. No five-file M2 installation is registered. Add an isolated bootstrap and role audit using the ordered profile SQL. Prove rollback before proposing an upgrade.

Source evidence includes [design/kernel.sql#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/kernel.sql#L1), [internal/store/store.go#L62](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/store.go#L62), [cmd/control/main.go#L226](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/control/main.go#L226).

Acceptance requires the following check. Reproduce all original negative SQL probes with scoped roles and the sibling contention tests.

### W05 · Host Preparation & Lifecycle · MISSING

Case and timer primitives do not supply a signed Host preparation lifecycle, admission quota or abandoned activation tombstone. Add a planner-owned preparation record, case provisioning port and sweeper using activation identity. Authenticate before diagnostics.

Source evidence includes [internal/store/cases.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/cases.go#L1), [internal/store/timers.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/timers.go#L1), [cmd/server/main.go#L190](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/server/main.go#L190).

Acceptance requires the following check. Run five distinct concurrent preparations by one owner, allow four and reject one without creating a case.

### W06 · Release Manifest Consolidation · ADAPT

The legacy distribution checksum list diverges from three current files. Its historical scope is smaller than the implementation tree. Preserve the old list. Generate separate source and design manifests with explicit exclusions and immutable commit linkage.

Source evidence includes [SHA256SUMS#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/SHA256SUMS#L1), [contracts/openapi.json#L1055](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/contracts/openapi.json#L1055), [tests/verify.py#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/tests/verify.py#L1).

Acceptance requires the following check. Change one frozen file and refresh outer checksums. The independent comparison must still fail.

### W07 · Executable Contract Verifier · ADAPT

The CLI accepts validate. The Python checker samples fixture shapes and does not replay the integrated suites. Add the seven specified verifier suites in stages. Keep validate compatible. Require isolated database and provider prerequisites.

Source evidence includes [cmd/tessora/main.go#L26](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/tessora/main.go#L26), [tests/verify.py#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/tests/verify.py#L1), [contracts/embed.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/contracts/embed.go#L1).

Acceptance requires the following check. A mutated signature fails and an unavailable mandatory integration suite reports BLOCKED.

### W08 · Existing GitHub Implementation Gap Analysis · KEEP

The repository identifies its design baseline as 0.1. Later implementation and staging evidence go beyond that label. Preserve this source inventory and commit. Regenerate evidence links on any change of base before editing.

Source evidence includes [AGENTS.md#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/AGENTS.md#L1), [README.md#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/README.md#L1), [design/backlog.md#L531](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/backlog.md#L531).

Acceptance requires the following check. Verify every source digest and reject a mixed revision evidence bundle.

### W09 · Kernel Implementation Reconciliation · ADAPT

Transactional receipts and fork state exist. The legacy execution interface lacks the frozen Bridge and couples effects to purchase state. Preserve legacy readers. Implement versioned commands and Bridge authorization on a separate path. Extract generic effects behind a durable handoff.

Source evidence includes [internal/kernel/reducer.go#L74](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/kernel/reducer.go#L74), [internal/store/store.go#L87](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/store.go#L87), [internal/store/persist.go#L16](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/persist.go#L16), [internal/store/effects.go#L185](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/effects.go#L185).

Acceptance requires the following check. Replay the fork, lose a Bridge start reply and interrupt after provider acceptance. No second start or write.

### W10 · Worker SDK & Runtime · REPLACE

Go reserves CPU, memory and slots but processes a message synchronously per Run loop and admits echo or length. The Python fixture SDK uses HTTP. Reuse resource accounting. Move broker credentials, leases, cancellation and desired state to the Go Runtime. Add local HTTP and gRPC handler ports.

Source evidence includes [sdk/go/worker.go#L28](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L28), [sdk/go/worker.go#L101](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L101), [sdk/go/worker.go#L140](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L140), [sdk/python/tessora.py#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/python/tessora.py#L1).

Acceptance requires the following check. Run two eligible tasks concurrently, replace the session and reject the late result. Check the handler has no controller credentials.

### W11 · NATS Integration & Recovery · ADAPT

JetStream relay and recovery are present. Work and result subjects omit namespace and session components required by the frozen topology. Retain durable outbox semantics. Add dedicated scoped streams, private RPC replies, cancellation and broker ACLs. Keep old consumers isolated.

Source evidence includes [internal/transport/broker.go#L25](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/broker.go#L25), [internal/store/persist.go#L94](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/persist.go#L94), [internal/store/recovery.go#L62](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/recovery.go#L62), [sdk/go/worker.go#L209](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L209).

Acceptance requires the following check. Replay commit-before-ACK, cross-namespace delivery and controller replacement using actual JetStream.

### W12 · Identity & Authorization Integration · ADAPT

OIDC and human qualification exist. Named NewChat routes share the human path. The staging API mounts a smaller surface. Extract a generic interaction adapter contract. Keep NewChat optional. Bind fresh actor, peer and object checks at every sensitive transition.

Source evidence includes [internal/transport/oidc.go#L30](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/oidc.go#L30), [internal/store/identity.go#L95](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/identity.go#L95), [internal/store/human.go#L156](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/human.go#L156), [internal/transport/access.go#L128](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/access.go#L128).

Acceptance requires the following check. Revoke after claim and attempt a decision via both channels. Reject a worker identity presented as a human.

### W13 · Capability Registry · ADAPT

Catalog locks and package comparison exist. The development signature checks an ASCII lock digest. It cannot stand in for a signed dependency bundle and Host eligibility. Keep the old digest reader. Introduce purpose-bound registry verification, immutable versions, dependency closure and scoped discovery.

Source evidence includes [internal/registry/catalog.go#L18](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/registry/catalog.go#L18), [internal/registry/signature.go#L10](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/registry/signature.go#L10), [internal/store/packages.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/packages.go#L1), [internal/transport/access.go#L152](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/access.go#L152).

Acceptance requires the following check. Distinguish a visible unpublished binding from a Host omission and conceal foreign entries.

### W14 · Visual Workflow Editor & DSL Round-trip · ADAPT

Studio has patch, simulation, n8n and BPMN import paths and control checks. The legacy workflow schema pins wf/v1. Keep import diagnostics. Add explicit dialect negotiation, a detached layout and graph round-trip checks with authority diff.

Source evidence includes [internal/studio/patch.go#L108](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/patch.go#L108), [internal/studio/import.go#L60](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/import.go#L60), [internal/studio/import.go#L164](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/import.go#L164), [internal/studio/design.go#L86](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/design.go#L86).

Acceptance requires the following check. Moving a node preserves the source digest. Unsupported constructs block save without losing the original bytes.

### W15 · AI Agent Runtime & Governance · ADAPT

Model and tool stages, claim, completion and recovery exist. Agent HTTP endpoints and fixture capability validation do not supply generic governed delegation. Separate model gateway, runtime session and planner responsibilities. Bind the maximum quote, capability closure, context and original operation before dispatch.

Source evidence includes [internal/store/agents.go#L131](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L131), [internal/store/agents.go#L160](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L160), [internal/store/agents.go#L255](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L255), [internal/transport/agents.go#L31](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/agents.go#L31).

Acceptance requires the following check. Recover unknown usage without issuing a second key. Reject self-authorized publication or mail.

### W16 · Observability & Explainability · ADAPT

Queue telemetry, trace linkage and run inspection exist. No engineering explanation endpoint binds visible policy evidence to a decision. Correlate case, operation, generation and receipt. Add permission-filtered evidence projections and bounded metrics.

Source evidence includes [internal/telemetry/queue.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/telemetry/queue.go#L1), [internal/store/studio.go#L185](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/studio.go#L185), [migrations/011_links.sql#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/migrations/011_links.sql#L1), [cmd/server/main.go#L210](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/server/main.go#L210).

Acceptance requires the following check. Show the permitted denial reason and suppress a hidden ancestor, raw prompt and credentials.

### W17 · Performance & Concurrency Benchmark · ADAPT

T35 uses a separate load harness. The checked-in staging report describes an earlier environment with no independent sign-off. Keep the harness and split recovery from matched benchmark windows. Record the actual image, source revision, storage and broker settings.

Source evidence includes [internal/transport/load_test.go#L40](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/load_test.go#L40), [tests/load.sh#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/tests/load.sh#L1), [design/r03-evidence.json#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/r03-evidence.json#L1).

Acceptance requires the following check. Run the seed-60 matrix. A duplicate effect fails any series. An absent comparison baseline yields no regression verdict.

### W18 · Migration & Deployment Strategy · ADAPT

Deployment templates use unbound image references. Recovery fencing exists and the latest backlog still calls out cross-host verification. Bind immutable images in reviewed overlays. Rehearse isolated restore, regional fencing, shadow reads and a single-writer canary with separate stores.

Source evidence includes [deploy/kubernetes/workloads.yaml#L27](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/deploy/kubernetes/workloads.yaml#L27), [cmd/control/main.go#L142](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/control/main.go#L142), [cmd/control/main.go#L226](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/control/main.go#L226), [internal/store/operations.go#L69](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/operations.go#L69).

Acceptance requires the following check. Abort on divergent tails or unresolved sends. After new writes reconcile forward before any routing reversal.

## Reverse route audit

| Legacy operation | Method and path | Registration | Mount |
|---|---|---|---|
| publishRelease | POST /v1/namespaces/{namespace}/releases | internal/transport/http.go#L119 | control and server execution surface |
| startExecution | POST /v1/namespaces/{namespace}/executions | internal/transport/http.go#L120 | control and server execution surface |
| getExecution | GET /v1/namespaces/{namespace}/executions/{id} | internal/transport/http.go#L121 | control and server execution surface |
| getHistory | GET /v1/namespaces/{namespace}/executions/{id}/events | internal/transport/http.go#L122 | control and server execution surface |
| changeExecution | POST /v1/namespaces/{namespace}/executions/{id}/actions | internal/transport/http.go#L123 | control and server execution surface |
| claimWorkerTask | POST /v1/namespaces/{namespace}/tasks/{id}/claim | internal/transport/http.go#L124 | control and server execution surface |
| renewWorkerTask | POST /v1/namespaces/{namespace}/tasks/{id}/renew | internal/transport/http.go#L125 | control and server execution surface |
| getHumanTask | GET /v1/namespaces/{namespace}/human-tasks/{id} | internal/transport/access.go#L135 | conditional server route |
| claimHumanTask | POST /v1/namespaces/{namespace}/human-tasks/{id}/claim | internal/transport/access.go#L136 | conditional server route |
| decide | POST /v1/namespaces/{namespace}/human-tasks/{id}/decisions | internal/transport/access.go#L137 | conditional server route |
| resolveIncident | POST /v1/namespaces/{namespace}/incidents/{id}/resolve | Absent | no registration found |
| listHumanTasks | GET /v1/namespaces/{namespace}/human-tasks | internal/transport/access.go#L134 | conditional server route |
| openActionSession | POST /v1/namespaces/{namespace}/human-tasks/{id}/action-sessions | internal/transport/access.go#L138 | conditional server route |
| getBid | GET /v1/namespaces/{namespace}/rfqs/{rfq}/bids/{id} | internal/transport/access.go#L139 | conditional server route |
| getArtifactHandle | GET /v1/namespaces/{namespace}/artifacts/{id} | internal/transport/access.go#L140 | conditional server route |
| resolveHandle | GET /v1/namespaces/{namespace}/read-handles/{id} | internal/transport/access.go#L141 | conditional server route |
| uploadGrant | POST /v1/namespaces/{namespace}/upload-grants | internal/transport/access.go#L142 | conditional server route |
| stageArtifact | POST /v1/namespaces/{namespace}/artifacts/staging | internal/transport/access.go#L143 | conditional server route |
| uploadBytes | PUT /v1/namespaces/{namespace}/uploads/{id} | internal/transport/access.go#L144 | conditional server route |
| verifyArtifact | POST /v1/namespaces/{namespace}/artifacts/{id}/commit | internal/transport/access.go#L145 | conditional server route |
| createCase | POST /v1/namespaces/{namespace}/cases | internal/transport/access.go#L147 | conditional server route |
| replaceDocument | POST /v1/namespaces/{namespace}/cases/{id}/documents | internal/transport/access.go#L148 | conditional server route |
| resolveCase | GET /v1/namespaces/{namespace}/cases/{id} | internal/transport/access.go#L149 | conditional server route |
| downloadBytes | GET /v1/namespaces/{namespace}/downloads/{id} | internal/transport/access.go#L146 | conditional server route |
| receiveSignal | POST /v1/namespaces/{namespace}/signals | cmd/server/main.go#L205 | conditional server route |
| getPurchase | GET /v1/namespaces/{namespace}/cases/{id}/procurement | internal/transport/access.go#L150 | conditional server route |
| changePurchase | POST /v1/namespaces/{namespace}/cases/{id}/procurement | internal/transport/access.go#L151 | conditional server route |
| claimAgent | POST /v1/namespaces/{namespace}/agent/claim | internal/transport/agents.go#L31 | conditional server route |
| completeAgent | POST /v1/namespaces/{namespace}/agent/complete | internal/transport/agents.go#L31 | conditional server route |
| capabilities | GET /v1/namespaces/{namespace}/capabilities | internal/transport/access.go#L152 | conditional server route |
| registry | GET /v1/namespaces/{namespace}/registry | internal/transport/access.go#L153 | conditional server route |
| changePackage | POST /v1/namespaces/{namespace}/registry | internal/transport/access.go#L155 | conditional server route |
| createDraft | POST /v1/namespaces/{namespace}/drafts | internal/transport/access.go#L156 | conditional server route |
| importDraft | POST /v1/namespaces/{namespace}/drafts/import | internal/transport/access.go#L158 | conditional server route |
| getDraft | GET /v1/namespaces/{namespace}/drafts/{id} | internal/transport/access.go#L157 | conditional server route |
| patchDraft | POST /v1/namespaces/{namespace}/drafts/{id}/patch | internal/transport/access.go#L159 | conditional server route |
| inspectRun | GET /v1/namespaces/{namespace}/studio/runs/{id} | internal/transport/access.go#L162 | conditional server route |
| comparePackage | POST /v1/namespaces/{namespace}/registry/compare | internal/transport/access.go#L154 | conditional server route |
| getChatCard | GET /v1/namespaces/{namespace}/newchat/cards/{id} | internal/transport/access.go#L128 | conditional server route |
| claimChatTask | POST /v1/namespaces/{namespace}/newchat/cards/{id}/claim | internal/transport/access.go#L130 | conditional server route |
| openChatSession | POST /v1/namespaces/{namespace}/newchat/cards/{id}/action-sessions | internal/transport/access.go#L129 | conditional server route |
| decideChatTask | POST /v1/namespaces/{namespace}/newchat/cards/{id}/decisions | internal/transport/access.go#L131 | conditional server route |
| designDraft | POST /v1/namespaces/{namespace}/drafts/{id}/design | internal/transport/access.go#L132 | conditional server route |
| simulateDraft | POST /v1/namespaces/{namespace}/drafts/{id}/simulate | internal/transport/access.go#L133 | conditional server route |

## Target interface audit

The 69 extension and 44 archived HTTP operations have no exact method and path pair in the identified legacy registrations. The archived group includes reference applications and optional facades. Missing wire registration does not imply missing domain logic. Source anchors and tests point to the closest review area. ADD creates a new boundary. ADAPT means an existing behavior merits examination.

| Target | Path | Action | Ticket | Review starting point |
|---|---|---|---|---|
| compile | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/drafts/compile | ADAPT | W14 | internal/studio/patch.go#L108 |
| publish | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/releases | ADAPT | W13 | internal/store/store.go#L145 |
| deploy | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/deployments | ADAPT | W13 | internal/registry/catalog.go#L18 |
| start | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases | ADAPT | W09 | internal/store/store.go#L191 |
| browse | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| case_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId} | ADAPT | W09 | internal/store/cases.go#L1 |
| case_command | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/commands | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| signal | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/signals | ADAPT | W09 | internal/store/signals.go#L31 |
| assert_fact | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/assertions | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| inbox | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/tasks | ADAPT | W12 | internal/transport/oidc.go#L30 |
| task_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task} | ADAPT | W12 | internal/transport/oidc.go#L30 |
| task_command | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/commands | ADAPT | W12 | internal/transport/oidc.go#L30 |
| evaluate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/decisions/evaluate | ADAPT | W09 | internal/decision/table.go#L74 |
| session_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/sessions/{session} | ADAPT | W15 | internal/store/agents.go#L131 |
| session_command | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/sessions/{session}/commands | ADAPT | W15 | internal/store/agents.go#L131 |
| budget_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/budgets/{budget} | ADD | W03 | internal/store/budget.go#L16 |
| fund | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/budgets | ADD | W03 | internal/store/budget.go#L16 |
| govern | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/policies/commands | ADAPT | W13 | internal/registry/catalog.go#L18 |
| policy_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/policies/{policy} | ADAPT | W12 | internal/transport/oidc.go#L30 |
| release_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/releases/{release} | ADAPT | W13 | internal/registry/catalog.go#L18 |
| deployment_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/deployments/{environment} | ADAPT | W13 | internal/registry/catalog.go#L18 |
| journal_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/journal | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| timeline_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/timeline | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| turns_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/sessions/{session}/turns | ADAPT | W15 | internal/store/agents.go#L131 |
| postings_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/budgets/{budget}/postings | ADD | W03 | internal/store/budget.go#L16 |
| audit_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/audit | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| liability_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/liabilities/{liability} | ADD | W03 | internal/store/budget.go#L16 |
| liability_resolve | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/liabilities/{liability}/commands | ADD | W03 | internal/store/budget.go#L16 |
| scope_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/scope | ADAPT | W12 | internal/transport/oidc.go#L30 |
| scope_change | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/scope/commands | ADAPT | W12 | internal/transport/oidc.go#L30 |
| registry_validate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/validate | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_publish | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_inspect | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles/{digest} | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_head | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles/{digest}/head | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_transition | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles/{digest}/commands | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_discover | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/discover | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_project | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/project | ADAPT | W13 | internal/registry/catalog.go#L18 |
| registry_ingest | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/imports | ADAPT | W13 | internal/registry/catalog.go#L18 |
| dynamic_propose | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans | ADAPT | W14 | internal/studio/patch.go#L108 |
| dynamic_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest} | ADAPT | W14 | internal/studio/patch.go#L108 |
| dynamic_validate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/validate | ADAPT | W14 | internal/studio/patch.go#L108 |
| dynamic_simulate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/simulate | ADAPT | W14 | internal/studio/patch.go#L108 |
| dynamic_revise | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/revisions | ADAPT | W14 | internal/studio/patch.go#L108 |
| dynamic_admit | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/admissions | ADD | W05 | internal/store/cases.go#L1 |
| dynamic_status | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run} | ADD | W05 | internal/store/cases.go#L1 |
| dynamic_control | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run}/commands | ADD | W05 | internal/store/cases.go#L1 |
| dynamic_delegate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run}/delegations | ADAPT | W15 | internal/store/agents.go#L131 |
| dynamic_lineage | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run}/lineage | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| integrity_host | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/hosts | ADD | W05 | internal/store/cases.go#L1 |
| integrity_dispatch | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/dispatch | ADD | W05 | internal/store/cases.go#L1 |
| integrity_reserve | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/operations/reserve | ADD | W03 | internal/store/budget.go#L16 |
| integrity_settle | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/operations/finish | ADD | W03 | internal/store/budget.go#L16 |
| integrity_create_schedule | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/schedules | ADD | W05 | internal/store/cases.go#L1 |
| integrity_change_schedule | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/schedules/{id}/commands | ADD | W05 | internal/store/cases.go#L1 |
| integrity_triage | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/imports/triage | ADAPT | W13 | internal/registry/catalog.go#L18 |
| integrity_audit | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/audit | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| integrity_list_runs | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/runs | ADD | W05 | internal/store/cases.go#L1 |
| integrity_list_plans | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/plans | ADD | W05 | internal/store/cases.go#L1 |
| integrity_list_allocations | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/allocations | ADAPT | W15 | internal/store/agents.go#L131 |
| integrity_list_imports | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/imports | ADAPT | W13 | internal/registry/catalog.go#L18 |
| integrity_list_schedules | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/schedules | ADD | W05 | internal/store/cases.go#L1 |
| integrity_list_investigation | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/investigation | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| engineering_compile | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/flows/compile | ADAPT | W14 | internal/compiler/compiler.go#L61 |
| engineering_inspect | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/preflight | ADAPT | W13 | internal/registry/catalog.go#L18 |
| engineering_estimate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/estimate | ADD | W03 | internal/store/budget.go#L16 |
| engineering_resolve | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/resolutions | ADAPT | W02 | internal/compiler/compiler.go#L248 |
| engineering_artifact | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/provenance/{digest} | ADAPT | W02 | internal/store/artifacts.go#L54 |
| engineering_explain | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/explanations/{digest} | ADAPT | W16 | internal/telemetry/queue.go#L1 |
| engineering_status | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/preparations/{digest} | ADD | W05 | internal/store/cases.go#L1 |
| publishAccount | POST /accounts/revisions | REFERENCE_ONLY | W09 | internal/kernel/reducer.go#L74 |
| submitRequest | POST /requests | REFERENCE_ONLY | W09 | internal/kernel/reducer.go#L74 |
| bridge_create | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/cases | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| bridge_start | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| bridge_read | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/read | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| bridge_suspend | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/suspend | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| bridge_resume | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/resume | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| bridge_cancel | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/cancel | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| poll | GET /api/tasks/poll/{taskType} | DEFER_OPTIONAL | W10 | sdk/go/worker.go#L28 |
| batchPoll | GET /api/tasks/poll/batch/{taskType} | DEFER_OPTIONAL | W10 | sdk/go/worker.go#L28 |
| updateTask | POST /api/tasks | DEFER_OPTIONAL | W10 | sdk/go/worker.go#L28 |
| read_artifact | GET /v1/artifacts/{ref}/revisions/{revision} | ADAPT | W02 | internal/compiler/compiler.go#L248 |
| upload_part | PUT /v1/uploads/{output}/{revision}/parts/{part} | ADAPT | W02 | internal/compiler/compiler.go#L248 |
| health | GET /v1/health | ADD | W10 | sdk/go/worker.go#L28 |
| invoke | POST /v1/invocations | ADD | W10 | sdk/go/worker.go#L28 |
| inspect | GET /v1/invocations/{invocation} | ADD | W10 | sdk/go/worker.go#L28 |
| cancel | DELETE /v1/invocations/{invocation} | ADD | W10 | sdk/go/worker.go#L28 |
| create_case | POST /v1/tenants/{tenant}/namespaces/{namespace}/cases | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| start | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs | ADAPT | W09 | internal/store/store.go#L191 |
| query | GET /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run} | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| command | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/commands | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| signal | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/signals | ADAPT | W09 | internal/store/signals.go#L31 |
| assertion | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/assertions | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| decide | POST /v1/tenants/{tenant}/namespaces/{namespace}/human-tasks/{humanTaskId}/decisions | ADAPT | W12 | internal/store/human.go#L382 |
| claim | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/claim | ADAPT | W11 | internal/store/leases.go#L21 |
| renew | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/renew | ADAPT | W11 | sdk/go/worker.go#L191 |
| release | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/release | ADAPT | W11 | internal/transport/broker.go#L25 |
| stage | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/outputs | ADAPT | W02 | internal/compiler/compiler.go#L248 |
| complete | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/outputs/{output}/complete | ADAPT | W11 | internal/store/leases.go#L74 |
| begin | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/begin | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| record | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/receipts | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| effect_status | GET /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect} | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| reconcile | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/reconcile | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| retry | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/retry | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| resolution | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/resolutions | ADAPT | W09 | internal/store/purchase.go#L304 |
| incident_command | POST /v1/tenants/{tenant}/namespaces/{namespace}/incidents/{incident}/commands | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| register | POST /v1/tenants/{tenant}/namespaces/{namespace}/workers/register | ADD | W10 | sdk/go/worker.go#L28 |
| advertise | POST /v1/tenants/{tenant}/namespaces/{namespace}/workers/advertise | ADD | W10 | sdk/go/worker.go#L28 |
| drain | POST /v1/tenants/{tenant}/namespaces/{namespace}/workers/drain | ADD | W10 | sdk/go/worker.go#L28 |
| artifact_access | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/artifact-access | ADAPT | W02 | internal/compiler/compiler.go#L248 |
| incident_list | GET /v1/tenants/{tenant}/namespaces/{namespace}/incidents | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| incident_get | GET /v1/tenants/{tenant}/namespaces/{namespace}/incidents/{incident} | ADAPT | W09 | internal/kernel/reducer.go#L74 |
| runtime_describe | GET /v1/tenants/{tenant}/namespaces/{namespace}/runtimes/{worker} | ADD | W10 | sdk/go/worker.go#L28 |
| runtime_apply | PUT /v1/tenants/{tenant}/namespaces/{namespace}/runtimes/{worker} | ADD | W10 | sdk/go/worker.go#L28 |

## Native NATS audit

No frozen RPC family was found in the production Go tree. The following rows use the frozen operation catalog. Test each with the correct reply ACL, purpose, identity and generation.

| Operation | Target request | Action | Anchor |
|---|---|---|---|
| claim | #/components/schemas/ClaimRequest | REPLACE_TRANSPORT | internal/store/leases.go#L21 |
| renew | #/components/schemas/RenewRequest | REPLACE_TRANSPORT | sdk/go/worker.go#L191 |
| release | #/components/schemas/ReleaseRequest | REPLACE_TRANSPORT | internal/transport/broker.go#L25 |
| stage | #/components/schemas/StageRequest | REPLACE_TRANSPORT | internal/compiler/compiler.go#L248 |
| complete | #/components/schemas/CompleteRequest | REPLACE_TRANSPORT | internal/store/leases.go#L74 |
| begin | #/components/schemas/BeginRequest | REPLACE_TRANSPORT | internal/kernel/reducer.go#L74 |
| effect_status | empty | REPLACE_TRANSPORT | internal/kernel/reducer.go#L74 |
| register | #/components/schemas/worker-register | ADD_RPC | sdk/go/worker.go#L28 |
| advertise | #/components/schemas/worker-advertise | ADD_RPC | sdk/go/worker.go#L28 |
| drain | #/components/schemas/worker-drain | ADD_RPC | sdk/go/worker.go#L28 |
| artifact_access | #/components/schemas/artifact-read | REPLACE_TRANSPORT | internal/compiler/compiler.go#L248 |
| sync | empty | ADD_RPC | sdk/go/worker.go#L28 |
| observe | runtime-observed | ADD_RPC | sdk/go/worker.go#L28 |
| cancel_ack | runtime-cancel | ADD_RPC | sdk/go/worker.go#L28 |
| call_read | empty | ADD_RPC | sdk/go/worker.go#L28 |
| call_update | adapter-call-update | ADD_RPC | sdk/go/worker.go#L28 |

## Persistence audit

The legacy SQL declares 51 tables across design/kernel.sql and migrations 002–011. Treat the following names as candidates for investigation. Matching names do not prove compatible columns, authorization, triggers or history. No SQL in this report authorizes migration. Empty means initialize through approved bootstrap, then reconstruct only from verified evidence. Preserve immutable history in the source reader.

| Target | Legacy analogue candidates | Treatment |
|---|---|---|
| scopes | No direct mapping | CREATE_EMPTY |
| releases | releases | DESIGN_TRANSFORM |
| cases | case_record | DESIGN_TRANSFORM |
| runs | runs | DESIGN_TRANSFORM |
| tasks | tasks | DESIGN_TRANSFORM |
| tokens | tokens | DESIGN_TRANSFORM |
| joins | arrivals | DESIGN_TRANSFORM |
| outputs | outputs | DESIGN_TRANSFORM |
| history | history | DESIGN_TRANSFORM |
| receipts | inbox | DESIGN_TRANSFORM |
| subscriptions | signals | DESIGN_TRANSFORM |
| subject_authority | authority | DESIGN_TRANSFORM |
| effects | effects | DESIGN_TRANSFORM |
| grant_reservations | No direct mapping | CREATE_EMPTY |
| grant_consumptions | No direct mapping | CREATE_EMPTY |
| resolution_authorizations | No direct mapping | CREATE_EMPTY |
| effect_evidence | purchase_event | DESIGN_TRANSFORM |
| effect_history | purchase_event | DESIGN_TRANSFORM |
| confirmations | No direct mapping | CREATE_EMPTY |
| effect_imports | purchase_event | DESIGN_TRANSFORM |
| incidents | No direct mapping | CREATE_EMPTY |
| case_events | purchase_event | DESIGN_TRANSFORM |
| run_values | No direct mapping | CREATE_EMPTY |
| deployments | No direct mapping | CREATE_EMPTY |
| worker_sessions | attempts | DESIGN_TRANSFORM |
| dispatches | outbox | DESIGN_TRANSFORM |
| attempts | attempts | DESIGN_TRANSFORM |
| outbox | outbox | DESIGN_TRANSFORM |
| relay_cursors | No direct mapping | CREATE_EMPTY |
| inbox | inbox | DESIGN_TRANSFORM |
| quarantine | quarantine | DESIGN_TRANSFORM |
| timers | timers | DESIGN_TRANSFORM |
| artifacts | artifacts | DESIGN_TRANSFORM |
| read_tickets | download_grant | DESIGN_TRANSFORM |
| map_pages | No direct mapping | CREATE_EMPTY |
| map_items | No direct mapping | CREATE_EMPTY |
| capacity | No direct mapping | CREATE_EMPTY |
| holds | No direct mapping | CREATE_EMPTY |
| scheduling | timers | DESIGN_TRANSFORM |
| operation_profiles | No direct mapping | CREATE_EMPTY |
| execution_inputs | case_document | DESIGN_TRANSFORM |
| scope_directory | member | DESIGN_TRANSFORM |
| directory_audit | No direct mapping | CREATE_EMPTY |
| runtime_manifests | No direct mapping | CREATE_EMPTY |
| runtime_generations | No direct mapping | CREATE_EMPTY |
| adapter_calls | No direct mapping | CREATE_EMPTY |
| adapter_certifications | No direct mapping | CREATE_EMPTY |
| adapter_events | No direct mapping | CREATE_EMPTY |
| trust_records | No direct mapping | CREATE_EMPTY |
| assertion_waits | No direct mapping | CREATE_EMPTY |
| assertion_uses | No direct mapping | CREATE_EMPTY |
| authorization_evidence | decision | DESIGN_TRANSFORM |
| upload_sessions | upload_grant | DESIGN_TRANSFORM |
| upload_parts | No direct mapping | CREATE_EMPTY |
| enrollment_challenges | No direct mapping | CREATE_EMPTY |
| worker_sets | No direct mapping | CREATE_EMPTY |
| instance_bindings | No direct mapping | CREATE_EMPTY |
| broker_names | No direct mapping | CREATE_EMPTY |
| resource_heads | No direct mapping | CREATE_EMPTY |
| fleet_heads | No direct mapping | CREATE_EMPTY |
| broker_sessions | No direct mapping | CREATE_EMPTY |
| retention_holds | artifact_root | DESIGN_TRANSFORM |
| pulse_heads | No direct mapping | CREATE_EMPTY |
| pulses | No direct mapping | CREATE_EMPTY |
| recovery_profiles | recovery_fence | DESIGN_TRANSFORM |
| lookup_slots | No direct mapping | CREATE_EMPTY |
| recovery_decisions | No direct mapping | CREATE_EMPTY |
| bridge_cases | No direct mapping | CREATE_EMPTY |
| bridge_runs | No direct mapping | CREATE_EMPTY |
| bridge_commands | No direct mapping | CREATE_EMPTY |
| bridge_nonces | No direct mapping | CREATE_EMPTY |
| bridge_audit | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.accepted_edges | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.acks | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.allocations | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.history | history | DESIGN_TRANSFORM |
| tessora_dynamic.operation_links | reservations | DESIGN_TRANSFORM |
| tessora_dynamic.outputs | outputs | DESIGN_TRANSFORM |
| tessora_dynamic.pending | outbox | DESIGN_TRANSFORM |
| tessora_dynamic.plans | draft | DESIGN_TRANSFORM |
| tessora_dynamic.preparations | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.queue | outbox | DESIGN_TRANSFORM |
| tessora_dynamic.receipts | inbox | DESIGN_TRANSFORM |
| tessora_dynamic.records | draft | DESIGN_TRANSFORM |
| tessora_dynamic.revocations | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.runs | runs | DESIGN_TRANSFORM |
| tessora_dynamic.schedule_events | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.schedules | No direct mapping | CREATE_EMPTY |
| tessora_dynamic.ticks | No direct mapping | CREATE_EMPTY |
| tessora_m2.audit | audit | DESIGN_TRANSFORM |
| tessora_m2.bridges | No direct mapping | CREATE_EMPTY |
| tessora_m2.budget_liabilities | No direct mapping | CREATE_EMPTY |
| tessora_m2.budgets | budgets | DESIGN_TRANSFORM |
| tessora_m2.case_links | children | DESIGN_TRANSFORM |
| tessora_m2.cases | case_record | DESIGN_TRANSFORM |
| tessora_m2.checkpoints | agent_turn | DESIGN_TRANSFORM |
| tessora_m2.delegations | delegation | DESIGN_TRANSFORM |
| tessora_m2.deployments | No direct mapping | CREATE_EMPTY |
| tessora_m2.evaluations | decision | DESIGN_TRANSFORM |
| tessora_m2.extension_audit | audit | DESIGN_TRANSFORM |
| tessora_m2.funding_entries | No direct mapping | CREATE_EMPTY |
| tessora_m2.inputs | case_document | DESIGN_TRANSFORM |
| tessora_m2.journal | history | DESIGN_TRANSFORM |
| tessora_m2.liability_events | No direct mapping | CREATE_EMPTY |
| tessora_m2.outbox | outbox | DESIGN_TRANSFORM |
| tessora_m2.policy_heads | authority | DESIGN_TRANSFORM |
| tessora_m2.postings | reservations, usage | DESIGN_TRANSFORM |
| tessora_m2.privacy_holds | artifact_root | DESIGN_TRANSFORM |
| tessora_m2.receipts | inbox | DESIGN_TRANSFORM |
| tessora_m2.releases | releases | DESIGN_TRANSFORM |
| tessora_m2.scope_directory | member | DESIGN_TRANSFORM |
| tessora_m2.sessions | agent_turn | DESIGN_TRANSFORM |
| tessora_m2.tasks | human_task | DESIGN_TRANSFORM |
| tessora_m2.timers | timers | DESIGN_TRANSFORM |
| tessora_m2.turns | agent_turn | DESIGN_TRANSFORM |
| tessora_m2.votes | decision | DESIGN_TRANSFORM |
| tessora_m2.watermarks | No direct mapping | CREATE_EMPTY |
| tessora_registry.acks | No direct mapping | CREATE_EMPTY |
| tessora_registry.dependencies | package_binding | DESIGN_TRANSFORM |
| tessora_registry.history | history | DESIGN_TRANSFORM |
| tessora_registry.members | package_binding | DESIGN_TRANSFORM |
| tessora_registry.pending | outbox | DESIGN_TRANSFORM |
| tessora_registry.queue | outbox | DESIGN_TRANSFORM |
| tessora_registry.receipts | inbox | DESIGN_TRANSFORM |
| tessora_registry.records | package_export | DESIGN_TRANSFORM |
| tessora_registry.triage | No direct mapping | CREATE_EMPTY |
| tessora_registry.version_names | package_binding | DESIGN_TRANSFORM |

## Limits and next evidence

The traceability register tracks 364 target schemas by filename and bytes, 212 scenario assignments, every HTTP operation and 16 NATS operations. Search absence is corroborative only. Compile-time generated code, an external reverse proxy or an independently deployed service could change effective reachability. Recheck on the same commit with the real router, a scoped database and the broker. Capture test logs and compare actual history tails before promoting any item to verified.
## Regression assets worth retaining

| Area | Existing anchors | Target family | Proof needed |
|---|---|---|---|
| Legacy compiler and reducer | [internal/compiler/compiler_test.go#L20](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/compiler/compiler_test.go#L20), [internal/kernel/reducer_test.go#L31](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/kernel/reducer_test.go#L31) | K01–K02 | Retain wf/v1 vectors and replay keys. Add a sibling profile reader and compare ready sets, diagnostics and output validation. |
| Transaction and attempts | [internal/store/store_test.go#L19](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/store_test.go#L19), [internal/store/leases.go#L74](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/leases.go#L74) | K02–K03 | Keep stale epoch and duplicate-result rejection. Verify target receipts under concurrent restarts. |
| NATS and Runtime | [internal/transport/broker_test.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/broker_test.go#L1), [cmd/worker/staging.go#L49](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/worker/staging.go#L49) | K03, X01–X04 | Build per-scope RPC and credentials around the durable dispatch boundary. Keep HTTP inside the local application boundary. |
| Workflow and decisions | [internal/compiler/extended.go#L52](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/compiler/extended.go#L52), [internal/decision/table.go#L54](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/decision/table.go#L54) | K04, B03 | Keep child and decision regression vectors. Add the versioned case interpreter and replay explanations. |
| Effects | [internal/transport/effects_test.go#L218](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/effects_test.go#L218), [internal/erp/fixture.go#L100](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/erp/fixture.go#L100) | K05 | Keep provider-commit crash and lookup tests. Separate the generic provider boundary from procurement. |
| Identity and human tasks | [internal/store/identity.go#L95](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/identity.go#L95), [internal/store/human.go#L243](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/human.go#L243) | B01–B02 | Test authority revocation, task revision and reviewer exclusions across direct and adapter entry points. |
| Agent and publication | [internal/transport/agents_test.go#L179](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/agents_test.go#L179), [internal/store/packages.go#L77](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/packages.go#L77) | B04–B05 | Keep expired-model holds. Validate signed package closure and usage provenance under new identities. |
| Operations | [internal/store/operations.go#L163](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/operations.go#L163), [design/backlog.md#L531](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/backlog.md#L531) | R01–R04 | Preserve recovery tests and replay evidence. Rerun with independent failure domains and load control. |

## Why ticket and test IDs need namespaces

The pinned repository contains 38 legacy T rows. The frozen table contains 32. For example, source T01 compiles fork.yaml twice and moves coordinates. Frozen T01 shuffles mapping keys and checks four ready sets. Both are useful, neither proves the other. Prefix IDs by source commit, frozen edition or profile. The same distinction applies to backlog R03, where staging evidence cannot discharge the frozen Studio and SDK milestone. test-crosswalk.json records the original test statements separately, 227 core C references and six Bridge gates. The five integrated profiles add 212 C rows in traceability.json.

## Change control

Preserve the expanded 0.6.0 tree under spec/ unchanged. Its source-access status is historical. Use this supplement for implementation decisions. A name-only schema check found eight same-name byte differences and 356 targets without a same-name standalone file. Some schemas may be embedded in the legacy OpenAPI file or expressed in Go. These figures cannot be interpreted as a missing-feature count. A source change invalidates path evidence until refreshed.
