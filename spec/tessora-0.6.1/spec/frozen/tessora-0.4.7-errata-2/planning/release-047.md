# ADR 047 · Final kernel errata and freeze

Effective 19 December 2026. The M0 and M1 core design is frozen at 0.4.7. The independent 0.4.6 review closed C45-01 through C45-06 and identified no new P0 or P1. C46-01 (P2) exposed a manual deadline race. C46-02 (P3) lacked executable input descriptions. C46-03 (P3) admitted a nonexistent hold target. All three are accepted in design. Evidence remains open, including the independent verifier V40-03. Prior SQL and signature results belong to the prior edition.

| Decision | Review | Contract change | Owner | Primary input | Test |
|---|---|---|---|---|---|
| D47-01 | C46-01 | Automatic settlement | K05 | contracts/recovery-policy.schema.json | C207 |
| D47-02 | C46-01 | System identity | K05 | contracts/incident-command.schema.json | C208 |
| D47-03 | C46-01 | Independent guards | K05 | contracts/event-catalog.json | C209 |
| D47-04 | C46-01 | Output adoption | K05 | contracts/adoption-command.schema.json | C210 |
| D47-05 | C46-01 | Resolution race | K05 | docs/recovery.md | C211 |
| D47-06 | C46-01 | Lookup bounds | K05 | docs/007-recovery.sql | C212 |
| D47-07 | C46-01 | Process loss | K05 | examples/history-publish-crash.json | C213 |
| D47-08 | C46-02 | Scheduled inputs | F12 | contracts/intervention-schedule.schema.json | C214 |
| D47-09 | C46-02 | Clock ordering | F12 | acceptance/golden-matrix.json | C215 |
| D47-10 | C46-02 | Independent counts | F12 | contracts/observation-log.schema.json | C216 |
| D47-11 | C46-03 | Hold referential integrity | F11 | contracts/retention-hold.schema.json | C217 |
| D47-12 | C46-03 | Hold concurrency | F11 | docs/maintenance.md | C218 |

## Freeze rule

Pin the archive digest, catalog and reader together. Freeze DSL v1alpha3, interpreter 0.4.1, Runtime 1.3, mandatory NATS, storage 001–007, the control API, recovery rules, identities, limits and fixtures. Profile 3 gains RecoveryAccepted only for runs pinned to edition 0.4.7. Refuse startup on unknown catalog digest. Preserve the original catalog and reader for older runs. Never send the new event to an older reader. Install on an empty store only.

Only a demonstrated security issue, integrity failure or impossibility of implementation may reopen a frozen contract. Require a reproducer, owner, signed architecture decision, impact closure, version and migration plan, negative and positive controls, re-signed affected examples and independent review. Queue ordinary improvements in the engineering backlog. Future agent and business work extends explicit boundaries. No application dependency is introduced.

Start with F11 and F12 against the isolated core, then satisfy each prerequisite in readiness.json. Verify fork K01–K04 before the integrated K05 gate and run X01–X04 under their dependencies. A frozen design gives no production authorization. Preserve the 0.1 repository until the 0.6 gap assessment.

The machine-readable freeze record in planning/core-freeze.json binds the catalog, history schema and golden matrix by H (SHA-256 over RFC 8785 canonical JSON). Verify archive files against SHA256SUMS first. Record the edition and catalog digest with the run admission evidence.
