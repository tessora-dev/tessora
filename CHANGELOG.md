# Changelog

Product releases of the `wf/v1` line, newest first. Each entry links to its full
[release record](design/stabilization/README.md). These numbers are unrelated to
specification editions. A release here does not imply conformance to the
[specification](spec/README.md). See [implementation status](docs/implementation-status.md).

[Distributed fair dispatch 0.48.0](design/stabilization/distributed-fairness-0.48.0.md)
shares dispatch limits across scheduler replicas in one PostgreSQL cell.
Install tenant isolation and review the mode pin before enabling
`TESSORA_SCHEDULER_DISTRIBUTED=1`. The default gate remains process-local.

[Domain Pack developer preview 0.47.0](design/stabilization/developer-preview-0.47.0.md)
adds a standalone project initializer, source review and an operator
rehearsal for new pure tasks. Export the offline SDK with
`python3 -B tests/developer047/preview.py export preview.zip`.

[Workflow recovery and operator handoff 0.46.0](design/stabilization/handoff-0.46.0.md)
rehearses worker interruption, lost acknowledgements, external reconciliation
and database cutover. Use `python3 -B tests/recovery046/handoff.py run` in a
clean lab checkout and verify the resulting evidence offline.

[Fair tenant scheduling 0.45.0](design/stabilization/fairness-0.45.0.md)
adds opt-in weighted dispatch, local rate limits, broker backpressure
and per-slot alerts. Run `sh tests/fair045.sh smoke` for a short service
check. The sustained comparison takes about two hours.

[Dual-tenant workflow pilot 0.44.0](design/stabilization/pilot-0.44.0.md)
runs isolated workers through mixed Map, human decision, signal and
upgrade paths. Use `sh tests/pilot044/run.sh` for a disposable rehearsal
with per-root SQL reconciliation.

[Coordinated workflow traffic 0.43.0](design/stabilization/traffic-0.43.0.md)
adds scoped percentage routing and coordinated future child upgrades.
Install 035 and refresh isolation before replacing all writers.

[Automatic workflow upgrades 0.42.0](design/stabilization/automatic-upgrades-0.42.0.md)
adds operator delegation, tenant scheduling, replica takeover and manual
recovery. Install 034 and refresh login isolation before starting servers.

[Dynamic workflow upgrades 0.41.0](design/stabilization/upgrade-0.41.0.md)
adds release-wide checks, admission drain, resumable batches and audit.
Apply migration 033 and refresh isolation policies before use.

[Workflow continuity 0.40.0](design/stabilization/continuity-0.40.0.md)
adds opt-in automatic continuation at settled mixed call and Map barriers,
upgrade preflight and compatible suffix changes, whole-tree pause and
resume, and a paginated view of execution trees across generations.

[Workflow lifecycle and recovery 0.39.0](design/stabilization/lifecycle-0.39.0.md)
adds a scoped execution tree, targeted recovery inside nested and parallel
flows, and manual continuation at settled child checkpoints. A pure
reversal workflow can consume carried receipts in reverse order.

[Advanced composition 0.38.0](design/stabilization/composition-0.38.0.md)
combines typed case-bound calls and Map windows with human decisions,
signals and quorum joins. Run `go run ./cmd/tessora validate examples/nested-batch.yaml`
for a bounded nested loop with per-item recovery. Sequential root calls
can register a pinned handler for each settled result.

[Internal pilot 0.37.0](design/stabilization/pilot-0.37.0.md)
rehearses a drained database upgrade, an in-flight application change,
a Pack downgrade and a witnessed restore on disposable local services.
Run `sh tests/pilot/accept.sh` from a clean checkout with the listed prerequisites.
Independent human acceptance remains open.

[Independent developer kit 0.36.0](design/stabilization/developer-kit-0.36.0.md)
exports two offline Go modules for equipment inspection and document
classification. Run `python3 -B tests/export_pack_kit.py kit.zip` with a
fresh path. The trusted lab exercises signed upgrades and revocation.

[Long workflow capacity 0.35.0](design/stabilization/capacity-0.35.0.md)
checks each inline event against the scoped history in place. The
disposable comparison covers 100,000 events, a 65 MiB history,
10,001 generations and a two-tenant 30-minute soak.

[Workflow failure recovery 0.34.0](design/stabilization/portability-0.34.0.md)
tests lost external replies, budget and report recovery, and guarded
rollback in 15 isolated scenarios. Run `sh tests/portability/run.sh`.
The existing engine and storage contracts are unchanged.

[Streaming workflow history 0.33.0](design/stabilization/streaming-history-0.33.0.md)
verifies large generations in ledger order. Cold pages, tracing and
checkpoint verification can now read more than 64 MiB of events in
one generation. It uses the existing 032 storage format.

[Workflow execution and terminal history 0.32.0](design/stabilization/terminal-history-0.32.0.md)
reads selected events during ordinary execution and keeps eligible closed
roots compact. Verified readers can follow a growing prefix without
retrying each append. Drain old binaries before applying migration 032.

[Active workflow history 0.31.0](design/stabilization/live-history-0.31.0.md)
keeps long-running roots small by storing the event prefix once in the
ledger. Verified cursors follow new events across ordinary appends.
Drain old readers and writers before applying migration 031.

[Dense workflow history 0.30.0](design/stabilization/dense-history-0.30.0.md)
adds verified same-generation event ranges, a structural startup index
and a resumable background compaction and restore command. Apply migration
030 before upgrading readers or writers. Reserve a maintenance window
for the runs table rewrite.

[Long workflow chains 0.29.0](design/stabilization/long-chains-0.29.0.md)
adds indexed generation lookup, scoped cursors, incremental event summaries
and resumable compaction and restore. Existing installations need migration
029 and scoped position backfill before enabling recovery.

[Workflow chain retention 0.28.0](design/stabilization/chain-0.28.0.md)
lets operators trace a root workflow from any generation and reversibly
compact duplicate history in completed chains. Every checkpoint and the
authoritative event ledger remain available.

[Subworkflow checkpoints 0.27.0](design/stabilization/barriers-0.27.0.md)
lets a root continue on the same release after a typed call or Map batch
succeeds. The next run retains input order, completed work and the original
deadline. Recovery can be operator-driven or automatic.

[Subworkflows and parallel data processing 0.26.0](design/stabilization/composition-0.26.0.md)
adds typed calls, bounded parallel Map batches, ordered results and operator
restarts for individual failed items. Start with [the child](examples/echo-row.yaml)
and [the batch workflow](examples/ordered-batch.yaml).

[Workflow control 0.25.0](design/stabilization/control-0.25.0.md)
adds typed conditions, bounded loops, branch variables and recovery
within an iteration. See [the runnable example](examples/control.yaml).

[Workflow dataflow 0.24.0](design/stabilization/dataflow-0.24.0.md)
adds typed nested mappings, missing-only defaults and lease-bound
object inputs for Go workers. See [the example](examples/dataflow.yaml).
Apply migration 028 and refresh tenant isolation before enabling new graphs.

[Workflow continuity 0.23.0](design/stabilization/continuity-0.23.0.md)
adds operator migration at a signal wait, automatic segmentation and
targeted retry of confirmed pure task failures. Upgrade all writers before
enabling these recovery actions. Existing runs keep their original pins
unless explicitly migrated.

[Planned workflow handoff 0.22.0](design/stabilization/recovery-0.22.0.md)
binds one destination in a separate database on the same PostgreSQL
primary. The new seal checks producer receipts and supports nested
approvals, parallel waits and pure Domain Packs. Stop old writers and
apply 027 before use. Keep external writes in provider reconciliation.

[Distributed workflow execution 0.21.0](design/stabilization/distributed-0.21.0.md)
adds coordinated external trigger upgrades and a one-time offline handoff
for isolated pure workflows. Stop older writers, apply 026 and refresh
login isolation before use. The handoff requires a dedicated recovery
login and excludes broker-backed trigger sources and external effects.

[Workflow runtime governance 0.20.0](design/stabilization/governance-0.20.0.md)
adds live quota changes, overlapping keys, scoped ingress limits and
receipt archival. Stop old writers before 025, refresh login isolation
and load the existing profile first. Recover earlier fingerprints
with the offline trigger-history tool before rotating.

[Workflow events 0.19.0](design/stabilization/events-0.19.0.md)
adds scoped grants, rule versions, mapping, root quotas, bounded completion
chains and operator replay. Drain producers and old hosts, apply 024 and
refresh login isolation before enabling the new host.

[Workflow triggers 0.18.0](design/stabilization/triggers-0.18.0.md)
start pure workflows from UTC schedules, signed webhooks, JetStream,
successful roots and custom sources. Apply 023 and refresh tenant isolation
before upgrading. Enable ingress explicitly with a trusted rule file.

[Developer enrollment and build provenance 0.17.0](design/stabilization/pack-provenance-0.17.0.md)
requires a registered developer and an independent builder for new signed
pack approvals. Apply 022 and refresh login isolation. Preserve 021
approvals for draining. Run the supervised cleanup service separately.

[Signed Domain Packs 0.16.0](design/stabilization/pack-execution-0.16.0.md)
bind pure tasks to approved publishers and local Linux images. Upgrade
through 021 and refresh tenant isolation before starting hosts. Use a
fresh namespace for signed execution and supervise the cleanup watcher.

[Domain Pack SDK 0.15.0](design/stabilization/domain-packs-0.15.0.md)
lets a separate Go module declare and run pure tasks. The equipment
inspection walkthrough covers installation, upgrade, rollback and disablement.
Use the new core database and client profiles for a fresh headless deployment.

[External operations 0.14.0](design/stabilization/effects-0.14.0.md)
adds durable provider operations after root completion, signed
reconciliation, supervised escalation and ordered reversal. The
reservation example uses an isolated fixture directory. Upgrade through
020 and refresh login policies before starting new binaries.

[Incident review 0.13.0](design/stabilization/incidents-0.13.0.md)
adds signed reconciliation, independent operator decisions and scoped
incident discovery. This feature requires migration 018 followed by
an offline refresh of tenant isolation before starting new processes.
The new review API requires explicit enrollment.

[Tenant scheduling 0.12.0](design/stabilization/isolation-0.12.0.md)
isolates scheduler failures and reports queue health per tenant. Before
starting server or control, apply migrations through 020, install the
tenant isolation policies and bind each runtime login to its scope.
These steps supersede the 0.11.0 startup instructions.

[Workflow recovery 0.11.0](design/stabilization/recovery-0.11.0.md)
adds selective retries for confirmed child failures, audited compensation
waivers, retry delays and explicit scheduling across tenants. Install
migration 015 before starting new readers.

[Workflow reliability 0.10.0](design/stabilization/reliability-0.10.0.md)
adds checkpointed map windows, reverse cleanup for confirmed workflow
steps and bounded scheduler sweeps. The guide includes restart and replay
tests, deployment order and limits on external effects.

[Workflow orchestration 0.9.0](design/stabilization/orchestration-0.9.0.md)
supports concurrent human, signal and worker waits, partial joins, pinned
subworkflows, ordered maps and bounded returns. See the guide for reader
upgrade order and the local maintenance agent example.

[Domain pack management in Studio](design/stabilization/packs-0.8.0.md)
adds an opt-in schedule and restart workflow for reviewed editions.
Apply migration 014 before running the updated services, even with the
feature disabled. Review the rollback limits before enrolling a namespace.

See [Workflow versions in Studio](design/stabilization/workflow-0.7.0.md)
for the opt-in 0.7.0 design history, comparison, compatible upgrades and
restore-to-draft procedure.
