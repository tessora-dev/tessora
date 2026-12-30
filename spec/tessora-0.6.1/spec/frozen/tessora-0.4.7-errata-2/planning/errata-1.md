# Tessora 0.4.7 Errata 1

19 December 2026 · Frozen M0/M1 design · Evidence pending

The independent review accepted the three C46 dispositions and found one P2 and two P3 issues. This correction addresses the P2 shared schema mismatch, the P3 diagnostic registry gap and the P3 missing database guards. It also addresses the phase mismatch found during cross-checking, the combined loss scenario and future version governance.

| ID | Origin | Disposition | Owner | Primary contract | Gate |
|---|---|---|---|---|---|
| E47-01 | C47-01 | Canonical artifact hold | F11 | contracts/openapi.json | C219 |
| E47-02 | C47-01 | Component equivalence | F12 | contracts/component-map.json | C220 |
| E47-03 | C47-02 | Stable diagnostic names | F12 | contracts/error-registry.json | C221 |
| E47-04 | Additional review check | Evidence phase | K05 | acceptance/negative.json | C222 |
| E47-05 | C47-02 | Diagnostic coverage | F12 | acceptance/verifier.md | C223 |
| E47-06 | C47-03 | Lookup sequence and budget | F11 | docs/007-recovery.sql | C224 |
| E47-07 | C47-03 | Lookup lineage and time | F11 | examples/lookup-probe.json | C225 |
| E47-08 | Review observation | Post-resolution loss | K05 | examples/history-publish-post-auto-loss.json | C226 |
| E47-09 | Review observation | Version governance | F12 | planning/core-freeze.json | C227 |

## Freeze disposition

The original 0.4.7 artifact remains immutable. Use edition 0.4.7 with errata 1 as the corrected engineering input. The underlying signed workflows and all pre-existing histories retain their bytes. The control description carries the artifact identifier 0.4.7-errata.1. The API path and protocol versions remain unchanged. The hold component has no bound route. No operation was added.

These changes restore existing invariants. The standalone hold shape and the recovery policy already required the corrected behavior. The new trace exercises the existing execution_lost branch. The diagnostic labels are offline test metadata. The corrected DDL targets an empty installation only. Never apply it as a patch to a live database. No signer, runtime certification or approval is implied. Keep review rows open until independent evidence is recorded.

## Delivery order

1. F11 verifies scoped storage using both hold validation paths and the new slot guard under real independent connections.
2. F12 runs the component and diagnostic preflight before accepting the expanded matrix. V40-03 remains open until an independent checker ships.
3. K02 replays 19 histories. K05 reproduces C222 and C226 with actual authority, crash and provider evidence. Preserve all previous prerequisite gates.
4. Continue the 0.5 and 0.6 design plan without reopening the frozen kernel. Keep the 0.1 repository untouched.

The earlier ADR 047 remains normative for the freeze. This companion controls corrected projections, storage enforcement and test metadata. Use planning/history/freeze-047.json only with the original archive. The active record is planning/core-freeze.json. Verify both the new archive and its predecessor independently.
