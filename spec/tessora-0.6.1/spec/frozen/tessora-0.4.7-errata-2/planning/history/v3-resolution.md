# Historical record only

# 0.3.1 review disposition

Each V3 finding has a normative design response. Evidence remains open. The executable checker requested by S1 belongs to the later engineering evidence gate. This specification delivers inputs, expected outputs and diagnostics only. S7 explicitly retains the B03 integration dependency.

| Source | Ticket | Decision | Contract | Acceptance |
|---|---|---|---|---|
| V3-B1 | F11 | Ownership before insertion and tenant-restricted recovery | docs/storage.md and docs/001-reference.sql | C15 |
| V3-B2 | F08 | Final refusal, versioned evidence and receipt handoff | docs/effects.md and effect-record / effect-view | C16 |
| V3-B3 | F03 | Unambiguous preimage and one protected consumer | docs/effects.md and examples/vectors.json | C17 |
| V3-S1 | F12 | Publish declarative corpus and require independent verification later | acceptance/negative.json and examples/vectors.json | C18 |
| V3-S2 | F10 | Persist and expose terminal business outcome | run-view schema and runs table | C19 |
| V3-S3 | F04 | Per-operation principal alternatives with identity binding | OpenAPI and docs/security.md | C20 |
| V3-S4 | F05 | Authenticated, timestamped independent publication | release-lock and signed-release schemas | C21 |
| V3-S5 | F10 | Stable reason codes and recovery instructions | error-registry and docs/runtime.md | C22 |
| V3-S6 | F11 | Protect intent and transaction timestamps | docs/001-reference.sql | C23 |
| V3-S7 | B03 | Prevent sign-off using the payment-only fixture | acceptance/acceptance.tsv | C24 |
| V3-S8 | F09 | Constrain trusted assertions to the match profile | assertion schema and docs/runtime.md | C25 |
| V3-S9 | F01 | Calendar-aware UTC validation | work schema and docs/runtime.md | C26 |
