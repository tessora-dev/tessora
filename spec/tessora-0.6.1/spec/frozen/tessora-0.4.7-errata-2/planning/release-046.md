# Release 0.4.6 correction register

C45-01 is a K05 release blocker. C45-02 through C45-05 affect independent verification, cleanup and issuer resilience. C45-06 covers maintenance. The dispositions are accepted at design level. Live evidence is outstanding. Keep execution features frozen. No business feature is added.

| ID | Decision | Review | Ticket | Contract | Case |
|---|---|---|---|---|---|
| D46-01 | Protected write workflow | C45-01 | K01 | examples/publish.yaml | C193 |
| D46-02 | Signed fixture chain | C45-01 | K05 | examples/publish-release.json | C194 |
| D46-03 | Digest consistency | C45-02 | F12 | contracts/cross-contract-invariants.json | C195 |
| D46-04 | Dependency graph | C45-02 | F12 | contracts/fixture-dependencies.json | C196 |
| D46-05 | Semantic invariants | C45-02 | F05 | acceptance/negative.json | C197 |
| D46-06 | Retention permissions | C45-03 | F11 | acceptance/retention-batch.sql | C198 |
| D46-07 | Targeted holds | C45-04 | F11 | contracts/retention-hold.schema.json | C199 |
| D46-08 | Credential availability | C45-05 | X01 | examples/credential-policy.json | C200 |
| D46-09 | Issuer outage recovery | C45-05 | X04 | docs/maintenance.md | C201 |
| D46-10 | Partition lifecycle | C45-06 | F11 | docs/006-operations.sql | C202 |
| D46-11 | Maintenance responsibilities | C45-06 | X04 | examples/maintenance-policy.json | C203 |
| D46-12 | Golden history coverage | C45-01 | K02 | acceptance/golden-matrix.json | C204 |
| D46-13 | Change impact analysis | C45-02 | F12 | planning/change-impact.json | C205 |
| D46-14 | AI readiness gate | C45-01 | F12 | planning/readiness.json | C206 |

## Implementation order

1. F05 and F12 validate the fixture graph and negative controls. F11 verifies the fresh installation and roles. K01 and K02 may start with the fork. Use the same compiler and reducer for the sandbox publication fixture.
2. K03 and K04 require scoped retention and scheduling evidence. K05 requires the entire protected chain, including two success alternatives, two denial alternatives and an independently counted provider. Never replace missing inputs with invented behavior.
3. X01–X04 require real issuer, broker, partition and soak evidence. X05–X06 require independent client certification. Leave application and future profiles separately scored. No proposal in this register authorizes live effects.

The credential example and the 90-day horizon are engineering defaults. Historical decisions stay in planning/history. An earlier test key or fixture cannot authorize a new deployment. No repository migration or implementation is included.
