# Tessora 0.6.0 | AI development plan

**Design only.** Work from the canonical ZIP. Scope one change to one ticket and one pinned source revision. Confirm the frozen files and reader versions first. Never edit frozen contracts to fit an implementation. No application change is authorized by this document alone.

## Delivery sequence

1. Establish W06 integrity, W01 research replay inputs and W08 source inventory. Specify W07 independently. Deliver its offline checks before relying on runtime results.
2. Reconcile the kernel under W09, including K04/K05 and BR01–BR06. Start B01 through B05 in their original dependency order as soon as their gates allow. Verify identity, waits, history and protected effects before admission or agent work.
3. Exercise the storage and authorization paths before enabling dispatch. Build NATS recovery and the local SDK alongside publication and preparation. Keep the typed profile disabled until its negative suite passes.
4. Connect the editor, AI runtime and authorized trace views. Run load and restoration rehearsals last. No production cutover until all applicable gates have independent evidence.

## AI task contract

Read the ticket, both input paths, its fixtures, all linked gates and all dependency evidence. Resolve manifest paths from the archive root and scenario paths from engineering. Produce a failing test before the smallest compatible change. Preserve old readers and pin fixture time. Keep live credentials and irreversible providers out of tests. Return the source SHA, changed paths, commands, test results, before and after history tails, authority review, residual risks and rollback instructions. A blocked dependency stops the affected change. Escalate any need to alter a frozen reader with a minimal failing fixture. Never auto-accept regenerated expected output.

## W01 · v0.5.5 Review Resolution

Prerequisites include W06. Read integrity/acceptance/verifier.md and engineering/contracts/research.schema.json.

Reconstruct five signed admissions and the publication lock from fixture bytes. Bind both schedules to the ordered inputs.

- **C394** Drop the accepted mail reply. Require 3 child keys, 210 tokens, 285 microUSD, 4 provider operations.
- **C395** Revoke revision before approval. Require 3 reads and zero sends.

## W02 · Typed Dataflow & Artifact References

Prerequisites include W09, W13. Read dynamic/contracts/plan.schema.json and engineering/contracts/flow.schema.json.

Locate parser and dispatcher. Add opt-in typed compilation and content-addressed resolution before the final dispatch fence.

- **C396** Resolve /status into record. Require The second input hashes the projected record.
- **C397** Substitute producer generation. Require Reject before delivery.

## W03 · Hierarchical Budget Enforcement

Prerequisites include W04. Read storage/060-engineering.sql and engineering/contracts/ceiling.schema.json.

Trace ledger transaction boundaries. Persist verified caps and serialize full ancestor postings including dispositions.

- **C398** Reserve four lots of 100 against 300. Require Only three commits, no partial fourth leg.
- **C399** Race sibling holds at 200 used or held. Require One remaining 100 succeeds.
- **C400** Settle a child below its reservation then replay. Require Each ancestor reflects actuals once.

## W04 · Database Integrity Hardening

Prerequisites include W09. Read storage/055-integrity.sql and engineering/contracts/provenance.schema.json.

Inventory DDL and service roles. Exercise every new FK and deferred trigger as the actual writer.

- **C401** Insert a matching allocation and run. Require Exactly one accepted child.
- **C402** Change root generation to seven. Require SQLSTATE 23514 and no run.
- **C403** Insert an edge for a missing allocation. Require 23503.
- **C404** Insert an older overdue tick. Require 23514.
- **C405** Move SUSPENDED to PAUSED. Require 23514.
- **C406** Insert another owner’s schedule. Require 23503.
- **C407** Triage a bundle. Require 23514.
- **C408** Commit a dynamic posting without its operation link. Require 23514.
- **C409** Reuse the current tick concurrently. Require One insert and one 23505.

## W05 · Host Preparation & Lifecycle

Prerequisites include W03, W12, W13. Read integrity/contracts/host.schema.json and engineering/contracts/preparation.schema.json.

Trace host creation and sweeper. Add per-owner serialization, tombstones and authorized diagnostics.

- **C410** Retry the same preparation after timeout. Require One case and one envelope.
- **C411** Admit past expiry. Require Reject with no dispatch.
- **C412** Prepare five distinct simultaneous activations as one owner. Require Four active preparations and one 429.
- **C413** Inspect a genuinely absent binding with registry visibility. Require registry_missing.

## W06 · Release Manifest Consolidation

Prerequisites include the original archive. Read edition.json and engineering/contracts/verification.schema.json.

Inventory build inputs. Pin edition, prior archive, independent profile APIs and immutable core before generating clients.

- **C414** Recompute inventory from ZIP. Require One current edition and 571 frozen members.
- **C415** Alter one frozen byte and refresh outer sums. Require Reject against independent baseline.

## W07 · Executable Contract Verifier

Prerequisites include W06, W01. Read engineering/acceptance/verifier.md and engineering/contracts/verification.schema.json.

Identify CI entry points. Deliver isolated verification commands later with per-suite evidence and fixture mutation tests.

- **C416** Validate a signed control then mutate its payload. Require Control passes and altered payload fails.
- **C417** Omit required database. Require Exit 2 with a blocked reason.

## W08 · Existing GitHub Implementation Gap Analysis

Prerequisites include W06. Read planning/gap-analysis.md and engineering/contracts/verification.schema.json.

Pin source SHA, inspect routes, call sites, migrations, tests and deployment files. Bind every comparison row to evidence.

- **C418** Supply a complete pinned tree and test log. Require Every disposition cites paths and evidence.
- **C419** Supply only a README or inaccessible remote. Require UNVERIFIED with no inferred absence.

## W09 · Kernel Implementation Reconciliation

Prerequisites include W07, W08. Read frozen/tessora-0.4.7-errata-2/bridge and engineering/contracts/verification.schema.json.

Trace command, transaction, history, receipt and outbox through Bridge. Port adapters only after gap classification.

- **C420** Lose the Bridge start reply. Require Recover one durable run under the original key.
- **C421** Reuse key with changed input. Require Conflict without a second effect.

## W10 · Worker SDK & Runtime

Prerequisites include W09, W11, W12. Read frozen/tessora-0.4.7-errata-2/contracts/local.proto and engineering/contracts/worker-offer.schema.json.

Trace session bootstrap, lease and cancellation. Map HTTP and gRPC local clients to the same scoped NATS session.

- **C422** Run two tasks within a two-slot envelope. Require Both leases tracked independently.
- **C423** Replace session then submit old completion. Require Fence result and deny new work on old grant.

## W11 · NATS Integration & Recovery

Prerequisites include W09. Read frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json and engineering/contracts/golden.schema.json.

Inspect broker ACL, outbox relay, ACK and redelivery code. Rebuild pending work from durable receipts.

- **C424** Crash between commit and ACK. Require One result after redelivery.
- **C425** Publish on a foreign subject. Require No authorized consumption or mutation.

## W12 · Identity & Authorization Integration

Prerequisites include W09. Read docs/identity-api.md and engineering/contracts/explanation.schema.json.

Map issuer, directory, policy head and object ACL to each route. Exercise B01 and protected approvals with synthetic identities.

- **C426** Rotate authority after task claim. Require Reauthorize at decision and effect.
- **C427** Let a worker impersonate Bob. Require Deny without revealing the task.

## W13 · Capability Registry

Prerequisites include W12. Read registry/contracts/openapi.json and engineering/contracts/diagnostic.schema.json.

Trace signature verification and dependency closure. Compare pinned binding to Host entry on each dispatch.

- **C428** Inspect a visible binding omitted by Host. Require host_not_allowed with no preparation.
- **C429** Inspect a hidden binding. Require 404 invisible without existence disclosure.

## W14 · Visual Workflow Editor & DSL Round-trip

Prerequisites include W02. Read docs/business.md and engineering/contracts/layout.schema.json.

Inspect parser, serializer and renderer. Keep layout in a detached document and regenerate graph from authoritative source.

- **C430** Move a node and export twice. Require Canonical source and digest stay identical.
- **C431** Open an unknown language. Require Read-only diagnostic without lossy save.

## W15 · AI Agent Runtime & Governance

Prerequisites include W05, W10, W02. Read docs/agent.md and engineering/contracts/estimate.schema.json.

Trace model gateway, tool routing, checkpoint and settlement. Enforce maximums at reservation and recheck approval before effects.

- **C432** Resume after an unknown model response. Require Outstanding hold and original op retained.
- **C433** Let a model grant itself mail permission. Require No new capability or provider call.

## W16 · Observability & Explainability

Prerequisites include W12, W11. Read docs/privacy.md and engineering/contracts/explanation.schema.json.

Inspect trace boundaries and audit persistence. Link receipts, policy, artifacts and postings under scoped read checks.

- **C434** Explain a fenced delivery. Require Reason, authority version and permitted evidence.
- **C435** Read a foreign ancestor. Require Truncated response without hidden identifiers.

## W17 · Performance & Concurrency Benchmark

Prerequisites include W15, W16. Read engineering/docs/operations.md and engineering/contracts/benchmark.schema.json.

Identify load drivers and telemetry. Run reproducible cold and hot ancestor matrices with failure injection.

- **C436** Compare 1 and 8 workers at fixed demand. Require Five raw windows each and invariant checks.
- **C437** Observe a duplicate effect. Require Fail regardless of throughput.

## W18 · Migration & Deployment Strategy

Prerequisites include W14, W17. Read planning/road-to-0.6.md and engineering/contracts/verification.schema.json.

Inventory stored readers, active runs, subjects and deployment manifests. Rehearse isolated restore, shadow replay and rollback.

- **C438** Restore snapshot into isolated staging. Require Counts and tails match with egress disabled.
- **C439** Find unresolved sends at cutover. Require Freeze writes and reconcile before routing.

