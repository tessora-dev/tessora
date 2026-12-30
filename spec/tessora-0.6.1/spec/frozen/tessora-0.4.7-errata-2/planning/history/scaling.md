# Historical record only

# Decision record and implementation order

Claude reviewed 0.4.2. Re-evaluate its ten findings against the 0.4.3 contracts before applying these decisions. The CLAUDE prefix distinguishes this report from the older Gemini numbering. Numbers below refer to Claude only. Adoption closes a design question. Evidence remains open until an independent run passes.

| Decision | Scope | Review V42 | Ticket | Contract or evidence | Case |
|---|---|---|---|---|---|
| S01 | WorkerSet architecture | 1 | X01 | worker-set | C159 |
| S02 | WorkerSet manifest schema | 1 | X01 | signed-worker-set | C160 |
| S03 | Instance identity and enrollment | 1 | X01 | enrollment | C161 |
| S04 | Multi-instance sessions | 1 | X02 | worker-session | C162 |
| S05 | Horizontal scaling | 1 | X04 | runtime-desired | C163 |
| S06 | Rolling deployment and revisions | 1 | X04 | runtime-apply | C164 |
| S07 | NATS topology | 8 | X02 | nats-topology | C165 |
| S08 | Instance authorization and fencing | 1 | K03 | signed-task-grant | C166 |
| S09 | Generation continuity | 7 | F11 | 005-scaling.sql | C167 |
| S10 | Operational lease and history | 6 | K03 | lease-entry | C168 |
| S11 | Runtime time errors | 3 | X02 | runtime-time-error | C169 |
| S12 | Multi-key trust | 9 | F12 | fixture-keys | C170 |
| S13 | Other Claude findings | 2,4,10 | X02 | adapter-call-update | C171 |
| S14 | Consolidated execution specification | 5 | F12 | execution.md | C172 |

## Delivery gates

1. F11 and F12 own the five-script empty installation, two history readers, static corpus and independent review of negative diagnostics. Validate scoped grants and generation gaps before K02. F12 defines the harness first. Its live evidence gates close only after the relevant tickets run.
2. K02 and K03 implement the transaction boundaries, receipts, journal and fenced recovery. K04 covers quotas and aging. K05 preserves PR-2026-001 with a fake provider, one submitted payment, lost reply, restart and lookup. Disable live effects. Include C171 scheduling in K04.
3. X01 publishes one shared revision with three independent enrollments. X02 owns all 16 NATS operations, private subjects and replica control. X03 checks HTTP and gRPC parity. X04 must demonstrate cold start, scale-down, rollout failure, scoped cancellation, database failover and broker redelivery. Collect before and after rows, traces, role, server time, configuration, digests and externally observed counts.
4. X05 and X06 require exact client version, pinned dependency and image digests, transport settings, unchanged source diff, configuration diff, redacted captures and negative cases. For Conductor test empty logs, alias, positive callbacks, nonempty logs and update-v2. For Temporal verify wrapper launch, timeout, duplicate start, cancellation and uncertain completion. A shim must be disclosed. No compatibility claim is certified by this package.
5. Freeze feature additions in 0.4.x. Limit follow-ups to defects and evidence. Preserve the business and agent gates in the 0.5 plan and the migration and operational gates in 0.6. Reconcile the existing 0.1 codebase only after the 0.6 baseline.

## Benchmark interpretation

Claude's exploratory renewal comparison motivates a different history profile. The reduced write path in that experiment does not measure the new journal, full receipts, admission locks or production hardware. Do not use its rates for sizing. Run the comparative matrix in hardening.md, with identical fencing, workload, receipt retention and hardware. Publish raw percentiles and failure traces. A faster result with stale acceptance fails.
