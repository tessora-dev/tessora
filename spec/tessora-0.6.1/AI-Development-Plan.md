# Tessora 0.6.1 | AI development plan

Source pin d06cdbba0b289d38a408caab6b28cdc68ec47cb6 · Design pin c3804d39d1638996d06616d152af2a9ced11846c8ebe2c564c89b7679d2ebc83 · No application changes in this edition

## First handoff

Start from a clean, isolated copy of the pinned main revision. Verify the source file digests against source-index.json. Read AGENTS.md and the target edition first. Keep legacy instructions and tickets in their original scope. Use planning/readiness.json inside spec/frozen/tessora-0.4.7-errata-2/ for kernel dependencies. Use the extension tickets for the five profile suites. Namespaces distinguish similarly numbered tests. A workstream is a planning unit, not an authorization to deploy.

**First proposed PR** should add a reproducible contract inventory check with a route-parity regression. Scope it to test tooling and documentation. The baseline must identify resolveIncident as the one declared route without an observed registration. Exercise the actual router under the execution-only and full fixture compositions with synthetic identities. Keep old and new manifests independent. Record all three prior checksum differences. Do not regenerate the old sums, invent a successful response or automatically map the procurement action. A reviewer must decide whether to formally deprecate the old declaration or add an authorized adapter.

**Second proposed PR** should deliver the offline verifier slice for signed controls, schemas and history commitments. Add independent mutation tests, blocked prerequisites and stable JSON output. A successful digest check cannot count as observed runtime replay. Build the database and integration drivers as separate follow-ups. W07 in the planning graph gates development on the offline verifier only. Its integration pass is a release condition after services exist.

**First vertical slice** should compile the frozen fork in a separate reader, publish an immutable release, bind a case through Bridge, start once, lose the reply and restart. Complete two branches in both orders, redeliver one result and compare one join, one terminal continuation and the original scoped receipt. Include a mismatched identity and revoked origin. No live effects, model or procurement service is required.

## Delivery graph

The frozen dependency graph always applies within a workstream. W09 comprises reconciliation of the kernel baseline and the Bridge contract. Its prerequisite for W11 is the command, history and outbox slice. Completing K03 still needs the broker work in W11. W01 supplies offline expected inputs before the live research trial. W08 is complete only for the pinned commit.

| Wave | Owner and scope | Exit evidence |
|---|---|---|
| A | Verification, W06 W08 W01 and offline W07 | Clean pin, historical checks documented, independent failure controls and report schema |
| B | Kernel, W09 foundation, F01–F12 then K01 and K02 under their dependency graph | Separate reader dispatch, canonical bytes, command conflict and fork replay |
| C | Execution, W12 service identity, W11 and W10 with K03, K04, K05 and X01–X04 | Real NATS subjects and private RPCs, capacity, cancellation, provider ambiguity drill |
| D | Bridge and M2, W09 closure, W04 W12 human authority W03 W13 | BR01–BR06, B01–B05 prerequisites, role audit and sibling races |
| E | Authoring and AI, W05 W02 W14 W15 | Typed provenance, detached layout, host expiry, one approved send and one revoked run |
| F | Operations, W16 W17 W18 and full W07 | Authorized trace, independent replay, restore, measured performance and rollback rehearsal |

Complete the W12 service identity slice before W10. Finish human authority in wave D. Introduce telemetry alongside every wave. Keep X05 and X06 optional and uncertified. Budget Credit Lease, Parallel Tool Batch and Multi-column Decision Profile stay deferred. A failure to satisfy a frozen interface opens a decision record and blocks only that path. Never change a frozen fixture to match an observed failure.

## Instructions for each coding agent

1. Select exactly one ticket and its current wave slice. Read its source anchors, target inputs and named tests. Verify the source pin again. Use a separate working branch when implementation is authorized.
2. Write a failing regression test and an old-reader control. Preserve source data, signatures, hash encodings and in-flight grants. Never let two writers own the same operation. Keep test providers isolated from external networks.
3. Implement the narrowest approved change. Report added paths as proposals until merged. Do not change frozen contracts, tenant boundaries, external vendor dependencies or production credentials.
4. Attach command, tool versions, source revision, old and new outcomes, redacted logs, state digests, policy and role review, residual risks and rollback instructions. Require a second reviewer for identity, ledger, migration or effect ownership.
5. Use PASS, FAIL or BLOCKED. Missing Go, PostgreSQL, NATS, browsers or sandbox prerequisites must remain BLOCKED. Retain non-executed status for every unobserved gate.

## Work cards in dependency order

### W06 · Release Manifest Consolidation

**ADAPT** · Depends on baseline verification · PLANNED

Read [SHA256SUMS#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/SHA256SUMS#L1), [contracts/openapi.json#L1055](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/contracts/openapi.json#L1055), [tests/verify.py#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/tests/verify.py#L1) and the existing regression area tests/verify.py. Target inputs are edition.json and engineering/contracts/verification.schema.json relative to spec/.

Preserve the old list. Generate separate source and design manifests with explicit exclusions and immutable commit linkage.

**Evidence to return** — Change one frozen file and refresh outer checksums. The independent comparison must still fail.

- C414 — Recompute inventory from ZIP. Require One current edition and 571 frozen members.
- C415 — Alter one frozen byte and refresh outer sums. Require Reject against independent baseline.

### W01 · v0.5.5 Review Resolution

**ADAPT** · Depends on W06 · PLANNED

Read [internal/store/agent_case.go#L16](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agent_case.go#L16), [internal/store/agents.go#L39](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L39), [internal/store/purchase.go#L312](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/purchase.go#L312) and the existing regression area internal/transport/agents_test.go. Target inputs are integrity/acceptance/verifier.md and engineering/contracts/research.schema.json relative to spec/.

Build a synthetic research driver outside procurement. Join each branch by admission, activation and receipt, then revise and reauthorize the merge.

**Evidence to return** — Lose the mail response and revoke before approval in separate runs. Require 285 microUSD in both, one and zero sends respectively.

- C394 — Drop the accepted mail reply. Require 3 child keys, 210 tokens, 285 microUSD, 4 provider operations.
- C395 — Revoke revision before approval. Require 3 reads and zero sends.

### W08 · Existing GitHub Implementation Gap Analysis

**KEEP** · Depends on W06 · ANALYSIS_COMPLETE

Read [AGENTS.md#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/AGENTS.md#L1), [README.md#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/README.md#L1), [design/backlog.md#L531](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/backlog.md#L531) and the existing regression area tests/verify.py. Target inputs are planning/gap-analysis.md and engineering/contracts/verification.schema.json relative to spec/.

Preserve this source inventory and commit. Regenerate evidence links on any change of base before editing.

**Evidence to return** — Verify every source digest and reject a mixed revision evidence bundle.

- C418 — Supply a complete pinned tree and test log. Require Every disposition cites paths and evidence.
- C419 — Supply only a README or inaccessible remote. Require UNVERIFIED with no inferred absence.

### W07 · Executable Contract Verifier

**ADAPT** · Depends on W06, W08, W01 · PLANNED

Read [cmd/tessora/main.go#L26](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/tessora/main.go#L26), [tests/verify.py#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/tests/verify.py#L1), [contracts/embed.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/contracts/embed.go#L1) and the existing regression area cmd/tessora/main_test.go. Target inputs are engineering/acceptance/verifier.md and engineering/contracts/verification.schema.json relative to spec/.

Add the seven specified verifier suites in stages. Keep validate compatible. Require isolated database and provider prerequisites.

**Evidence to return** — A mutated signature fails and an unavailable mandatory integration suite reports BLOCKED.

- C416 — Validate a signed control then mutate its payload. Require Control passes and altered payload fails.
- C417 — Omit required database. Require Exit 2 with a blocked reason.

### W09 · Kernel Implementation Reconciliation

**ADAPT** · Depends on W07, W08 · PLANNED

Read [internal/kernel/reducer.go#L74](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/kernel/reducer.go#L74), [internal/store/store.go#L87](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/store.go#L87), [internal/store/persist.go#L16](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/persist.go#L16), [internal/store/effects.go#L185](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/effects.go#L185) and the existing regression area internal/transport/effects_test.go. Target inputs are frozen/tessora-0.4.7-errata-2/bridge and engineering/contracts/verification.schema.json relative to spec/.

Preserve legacy readers. Implement versioned commands and Bridge authorization on a separate path. Extract generic effects behind a durable handoff.

**Evidence to return** — Replay the fork, lose a Bridge start reply and interrupt after provider acceptance. No second start or write.

- C420 — Lose the Bridge start reply. Require Recover one durable run under the original key.
- C421 — Reuse key with changed input. Require Conflict without a second effect.

### W04 · Database Integrity Hardening

**ADAPT** · Depends on W09 · PLANNED

Read [design/kernel.sql#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/kernel.sql#L1), [internal/store/store.go#L62](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/store.go#L62), [cmd/control/main.go#L226](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/control/main.go#L226) and the existing regression area internal/store/store_test.go. Target inputs are storage/055-integrity.sql and engineering/contracts/provenance.schema.json relative to spec/.

Add an isolated bootstrap and role audit using the ordered profile SQL. Prove rollback before proposing an upgrade.

**Evidence to return** — Reproduce all original negative SQL probes with scoped roles and the sibling contention tests.

- C401 — Insert a matching allocation and run. Require Exactly one accepted child.
- C402 — Change root generation to seven. Require SQLSTATE 23514 and no run.
- C403 — Insert an edge for a missing allocation. Require 23503.
- C404 — Insert an older overdue tick. Require 23514.
- C405 — Move SUSPENDED to PAUSED. Require 23514.
- C406 — Insert another owner’s schedule. Require 23503.
- C407 — Triage a bundle. Require 23514.
- C408 — Commit a dynamic posting without its operation link. Require 23514.
- C409 — Reuse the current tick concurrently. Require One insert and one 23505.

### W11 · NATS Integration & Recovery

**ADAPT** · Depends on W09 · PLANNED

Read [internal/transport/broker.go#L25](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/broker.go#L25), [internal/store/persist.go#L94](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/persist.go#L94), [internal/store/recovery.go#L62](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/recovery.go#L62), [sdk/go/worker.go#L209](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L209) and the existing regression area internal/transport/broker_test.go. Target inputs are frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json and engineering/contracts/golden.schema.json relative to spec/.

Retain durable outbox semantics. Add dedicated scoped streams, private RPC replies, cancellation and broker ACLs. Keep old consumers isolated.

**Evidence to return** — Replay commit-before-ACK, cross-namespace delivery and controller replacement using actual JetStream.

- C424 — Crash between commit and ACK. Require One result after redelivery.
- C425 — Publish on a foreign subject. Require No authorized consumption or mutation.

### W12 · Identity & Authorization Integration

**ADAPT** · Depends on W09 · PLANNED

Read [internal/transport/oidc.go#L30](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/oidc.go#L30), [internal/store/identity.go#L95](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/identity.go#L95), [internal/store/human.go#L156](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/human.go#L156), [internal/transport/access.go#L128](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/access.go#L128) and the existing regression area internal/transport/oidc_test.go. Target inputs are docs/identity-api.md and engineering/contracts/explanation.schema.json relative to spec/.

Extract a generic interaction adapter contract. Keep NewChat optional. Bind fresh actor, peer and object checks at every sensitive transition.

**Evidence to return** — Revoke after claim and attempt a decision via both channels. Reject a worker identity presented as a human.

- C426 — Rotate authority after task claim. Require Reauthorize at decision and effect.
- C427 — Let a worker impersonate Bob. Require Deny without revealing the task.

### W03 · Hierarchical Budget Enforcement

**REPLACE** · Depends on W04 · PLANNED

Read [internal/store/budget.go#L16](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/budget.go#L16), [internal/store/budget.go#L66](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/budget.go#L66), [migrations/008_agents.sql#L3](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/migrations/008_agents.sql#L3) and the existing regression area internal/store/budget_test.go. Target inputs are storage/060-engineering.sql and engineering/contracts/ceiling.schema.json relative to spec/.

Retain lock ordering and duplicate-call tests. Add separate M2 posting and liability writers. Drain legacy holds in their original ledger.

**Evidence to return** — Race a fourth 100-token hold under 300 and repeat after rollback. Reject missing operation links on commit.

- C398 — Reserve four lots of 100 against 300. Require Only three commits, no partial fourth leg.
- C399 — Race sibling holds at 200 used or held. Require One remaining 100 succeeds.
- C400 — Settle a child below its reservation then replay. Require Each ancestor reflects actuals once.

### W10 · Worker SDK & Runtime

**REPLACE** · Depends on W09, W11, W12 · PLANNED

Read [sdk/go/worker.go#L28](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L28), [sdk/go/worker.go#L101](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L101), [sdk/go/worker.go#L140](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/go/worker.go#L140), [sdk/python/tessora.py#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/sdk/python/tessora.py#L1) and the existing regression area sdk/go/worker_test.go. Target inputs are frozen/tessora-0.4.7-errata-2/contracts/local.proto and engineering/contracts/worker-offer.schema.json relative to spec/.

Reuse resource accounting. Move broker credentials, leases, cancellation and desired state to the Go Runtime. Add local HTTP and gRPC handler ports.

**Evidence to return** — Run two eligible tasks concurrently, replace the session and reject the late result. Check the handler has no controller credentials.

- C422 — Run two tasks within a two-slot envelope. Require Both leases tracked independently.
- C423 — Replace session then submit old completion. Require Fence result and deny new work on old grant.

### W13 · Capability Registry

**ADAPT** · Depends on W12 · PLANNED

Read [internal/registry/catalog.go#L18](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/registry/catalog.go#L18), [internal/registry/signature.go#L10](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/registry/signature.go#L10), [internal/store/packages.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/packages.go#L1), [internal/transport/access.go#L152](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/access.go#L152) and the existing regression area internal/transport/studio_test.go. Target inputs are registry/contracts/openapi.json and engineering/contracts/diagnostic.schema.json relative to spec/.

Keep the old digest reader. Introduce purpose-bound registry verification, immutable versions, dependency closure and scoped discovery.

**Evidence to return** — Distinguish a visible unpublished binding from a Host omission and conceal foreign entries.

- C428 — Inspect a visible binding omitted by Host. Require host_not_allowed with no preparation.
- C429 — Inspect a hidden binding. Require 404 invisible without existence disclosure.

### W16 · Observability & Explainability

**ADAPT** · Depends on W04, W11, W12 · PLANNED

Read [internal/telemetry/queue.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/telemetry/queue.go#L1), [internal/store/studio.go#L185](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/studio.go#L185), [migrations/011_links.sql#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/migrations/011_links.sql#L1), [cmd/server/main.go#L210](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/server/main.go#L210) and the existing regression area internal/telemetry/queue_test.go. Target inputs are docs/privacy.md and engineering/contracts/explanation.schema.json relative to spec/.

Correlate case, operation, generation and receipt. Add permission-filtered evidence projections and bounded metrics.

**Evidence to return** — Show the permitted denial reason and suppress a hidden ancestor, raw prompt and credentials.

- C434 — Explain a fenced delivery. Require Reason, authority version and permitted evidence.
- C435 — Read a foreign ancestor. Require Truncated response without hidden identifiers.

### W02 · Typed Dataflow & Artifact References

**ADAPT** · Depends on W09, W13 · PLANNED

Read [internal/compiler/compiler.go#L248](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/compiler/compiler.go#L248), [internal/compiler/extended.go#L148](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/compiler/extended.go#L148), [internal/store/artifacts.go#L54](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/artifacts.go#L54) and the existing regression area internal/transport/evidence_test.go. Target inputs are dynamic/contracts/plan.schema.json and engineering/contracts/flow.schema.json relative to spec/.

Keep legacy binding checks. Introduce a profile-specific compiler and planner resolution transaction with immutable proof order.

**Evidence to return** — Project first.status to second.record and reject a producer generation substitution before dispatch.

- C396 — Resolve /status into record. Require The second input hashes the projected record.
- C397 — Substitute producer generation. Require Reject before delivery.

### W05 · Host Preparation & Lifecycle

**MISSING** · Depends on W03, W12, W13 · PLANNED

Read [internal/store/cases.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/cases.go#L1), [internal/store/timers.go#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/timers.go#L1), [cmd/server/main.go#L190](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/server/main.go#L190) and the existing regression area internal/transport/workflow_test.go. Target inputs are integrity/contracts/host.schema.json and engineering/contracts/preparation.schema.json relative to spec/.

Add a planner-owned preparation record, case provisioning port and sweeper using activation identity. Authenticate before diagnostics.

**Evidence to return** — Run five distinct concurrent preparations by one owner, allow four and reject one without creating a case.

- C410 — Retry the same preparation after timeout. Require One case and one envelope.
- C411 — Admit past expiry. Require Reject with no dispatch.
- C412 — Prepare five distinct simultaneous activations as one owner. Require Four active preparations and one 429.
- C413 — Inspect a genuinely absent binding with registry visibility. Require registry_missing.

### W14 · Visual Workflow Editor & DSL Round-trip

**ADAPT** · Depends on W02 · PLANNED

Read [internal/studio/patch.go#L108](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/patch.go#L108), [internal/studio/import.go#L60](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/import.go#L60), [internal/studio/import.go#L164](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/import.go#L164), [internal/studio/design.go#L86](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/studio/design.go#L86) and the existing regression area internal/transport/studio_browser_test.go. Target inputs are docs/business.md and engineering/contracts/layout.schema.json relative to spec/.

Keep import diagnostics. Add explicit dialect negotiation, a detached layout and graph round-trip checks with authority diff.

**Evidence to return** — Moving a node preserves the source digest. Unsupported constructs block save without losing the original bytes.

- C430 — Move a node and export twice. Require Canonical source and digest stay identical.
- C431 — Open an unknown language. Require Read-only diagnostic without lossy save.

### W15 · AI Agent Runtime & Governance

**ADAPT** · Depends on W02, W03, W05, W10, W12, W13 · PLANNED

Read [internal/store/agents.go#L131](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L131), [internal/store/agents.go#L160](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L160), [internal/store/agents.go#L255](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/agents.go#L255), [internal/transport/agents.go#L31](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/agents.go#L31) and the existing regression area internal/transport/agents_test.go. Target inputs are docs/agent.md and engineering/contracts/estimate.schema.json relative to spec/.

Separate model gateway, runtime session and planner responsibilities. Bind the maximum quote, capability closure, context and original operation before dispatch.

**Evidence to return** — Recover unknown usage without issuing a second key. Reject self-authorized publication or mail.

- C432 — Resume after an unknown model response. Require Outstanding hold and original op retained.
- C433 — Let a model grant itself mail permission. Require No new capability or provider call.

### W17 · Performance & Concurrency Benchmark

**ADAPT** · Depends on W15, W16 · PLANNED

Read [internal/transport/load_test.go#L40](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/transport/load_test.go#L40), [tests/load.sh#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/tests/load.sh#L1), [design/r03-evidence.json#L1](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/design/r03-evidence.json#L1) and the existing regression area internal/transport/load_test.go. Target inputs are engineering/docs/operations.md and engineering/contracts/benchmark.schema.json relative to spec/.

Keep the harness and split recovery from matched benchmark windows. Record the actual image, source revision, storage and broker settings.

**Evidence to return** — Run the seed-60 matrix. A duplicate effect fails any series. An absent comparison baseline yields no regression verdict.

- C436 — Compare 1 and 8 workers at fixed demand. Require Five raw windows each and invariant checks.
- C437 — Observe a duplicate effect. Require Fail regardless of throughput.

### W18 · Migration & Deployment Strategy

**ADAPT** · Depends on W14, W17 · PLANNED

Read [deploy/kubernetes/workloads.yaml#L27](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/deploy/kubernetes/workloads.yaml#L27), [cmd/control/main.go#L142](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/control/main.go#L142), [cmd/control/main.go#L226](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/cmd/control/main.go#L226), [internal/store/operations.go#L69](https://github.com/tessora-dev/tessora/blob/d06cdbba0b289d38a408caab6b28cdc68ec47cb6/internal/store/operations.go#L69) and the existing regression area internal/transport/operations_test.go. Target inputs are planning/road-to-0.6.md and engineering/contracts/verification.schema.json relative to spec/.

Bind immutable images in reviewed overlays. Rehearse isolated restore, regional fencing, shadow reads and a single-writer canary with separate stores.

**Evidence to return** — Abort on divergent tails or unresolved sends. After new writes reconcile forward before any routing reversal.

- C438 — Restore snapshot into isolated staging. Require Counts and tails match with egress disabled.
- C439 — Find unresolved sends at cutover. Require Freeze writes and reconcile before routing.

## Bridge acceptance before activation

| Gate | Stimulus | Expected |
|---|---|---|
| BR01 | Send valid service token with no certificate, then a mismatched workload and a human | 403 peer_required, 403 denied, 403 denied. No mutation |
| BR02 | Create twice, lose first response and reuse source case from a different scope | One scoped case and original receipt. Foreign case invisible |
| BR03 | Start fork and drop reply, retry after expiry with fresh proof, then change inputs under same key | One run, replay then 409 key_reuse. Missing origin gives 400 |
| BR04 | Suspend, finish drain, resume, cancel. Repeat under stale version, foreign run and migrate action | Only owned commands commit. 409 stale_version, 404 invisible, unsupported operation absent |
| BR05 | Try forged origin, substituted audience and protected start without approval | No dispatch. Reject invalid signature or audience with 401 and missing protected evidence with 422 |
| BR06 | Revoke before a matching retry, clear reply cache and race two fresh proofs for one activation | 403 before replay. Durable mapping survives cache loss. At most one run and one committed command |


## Execution and rollback

Use a maintained Go toolchain compatible with go.mod, the pinned go.sum and dependency caches verified in an isolated builder. Run the legacy checks below before new-profile tests. Use disposable PostgreSQL and JetStream and the fixture ERP only. Review environment prerequisites in design/r03-operations.md before invoking any external integration driver.

~~~sh
go version
go vet ./...
go test -race ./...
python tests/verify.py
(cd sdk/python && python -m unittest -v)
go run ./cmd/tessora validate examples/fork.yaml
~~~

Then reproduce the integration, staging and load commands in the source operations guide in separately approved test environments. Run every new verifier suite defined in engineering/acceptance/verifier.md when available. Keep synthetic replay separate from live observations. For the budget race capture both backend IDs, waiting lock, commit and rollback variants, and authoritative path totals.

Deploy only after separate approval. Maintain independent stores and subject prefixes. Route new admissions by explicit profile. Keep old histories, unknown outcomes and unexpired leases with the old owner. Shadow replay has no outbound writes. Before canary, compare event tails, grants, task versions, pending outbox, unsettled amounts and provider keys. Reversal before a new write uses fresh fences and restored routing. After a new write stop dispatch, reconcile effects and plan forward recovery. Never restore an old snapshot under active provider keys.
