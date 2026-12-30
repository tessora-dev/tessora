# Implementation status · reviewed snapshot

[Source commit](https://github.com/tessora-dev/tessora/tree/d06cdbba0b289d38a408caab6b28cdc68ec47cb6) · d06cdbba0b289d38a408caab6b28cdc68ec47cb6

The source review covers 242 files, including 98 Go files and 51 declared legacy tables. Check the current commit before using line references. The distribution contains evidence indexes and no product checkout.

| Observation | Evidence and limitation |
|---|---|
| 43 of 44 legacy operations have static registration matches | [Route register](legacy-routes.json). resolveIncident lacks a distinct registration. Verify each composition before changing the API. |
| The legacy verifier and two Python SDK tests passed during review | No Go build, race, JetStream, source database or benchmark pass is implied. |
| Three historical checksum differences | contracts/openapi.json, design/backlog.md and tests/verify.py. Preserve the baseline for investigation. |
| 113 HTTP and 16 NATS target operations | [Target register](traceability.json). An absent wire match does not establish absent domain logic. |
| 55 profile tables and 72 core and Bridge table candidates | [Legacy declarations](legacy-tables.json). A similar table name cannot justify copying live rows. |
| The reference DDL was exercised separately | [Preparation evidence](spec/planning/edition-checks.md). This was not a test of the GitHub implementation. |

## Disposition by workstream

These recommendations apply to the named component at the reviewed revision. W08 completion is limited to static analysis. No row constitutes production certification.

| ID | Scope | Disposition | Source observation |
|---|---|---|---|
| W01 | v0.5.5 Review Resolution | ADAPT | Procurement ties review to a case and buyer. Its recommendations cannot establish five independent research admissions or a mail grant. |
| W02 | Typed Dataflow & Artifact References | ADAPT | Static source binding and artifact access exist. There is no dataflow-1 envelope or generation-bound resolution receipt in the Go path. |
| W03 | Hierarchical Budget Enforcement | REPLACE | reserveUsage locks namespace and case and uses fixed prices. The two-level fixture cannot express the delegation path, call ceilings or a funding period. |
| W04 | Database Integrity Hardening | ADAPT | The store uses wf transaction settings. The staging migrator checks 010 and 011 only. No five-file M2 installation is registered. |
| W05 | Host Preparation & Lifecycle | MISSING | Case and timer primitives do not supply a signed Host preparation lifecycle, admission quota or abandoned activation tombstone. |
| W06 | Release Manifest Consolidation | ADAPT | The legacy distribution checksum list diverges from three current files. Its historical scope is smaller than the implementation tree. |
| W07 | Executable Contract Verifier | ADAPT | The CLI accepts validate. The Python checker samples fixture shapes and does not replay the integrated suites. |
| W08 | Existing GitHub Implementation Gap Analysis | KEEP | The repository identifies its design baseline as 0.1. Later implementation and staging evidence go beyond that label. |
| W09 | Kernel Implementation Reconciliation | ADAPT | Transactional receipts and fork state exist. The legacy execution interface lacks the frozen Bridge and couples effects to purchase state. |
| W10 | Worker SDK & Runtime | REPLACE | Go reserves CPU, memory and slots but processes a message synchronously per Run loop and admits echo or length. The Python fixture SDK uses HTTP. |
| W11 | NATS Integration & Recovery | ADAPT | JetStream relay and recovery are present. Work and result subjects omit namespace and session components required by the frozen topology. |
| W12 | Identity & Authorization Integration | ADAPT | OIDC and human qualification exist. Named NewChat routes share the human path. The staging API mounts a smaller surface. |
| W13 | Capability Registry | ADAPT | Catalog locks and package comparison exist. The development signature checks an ASCII lock digest. It cannot stand in for a signed dependency bundle and Host eligibility. |
| W14 | Visual Workflow Editor & DSL Round-trip | ADAPT | Studio has patch, simulation, n8n and BPMN import paths and control checks. The legacy workflow schema pins wf/v1. |
| W15 | AI Agent Runtime & Governance | ADAPT | Model and tool stages, claim, completion and recovery exist. Agent HTTP endpoints and fixture capability validation do not supply generic governed delegation. |
| W16 | Observability & Explainability | ADAPT | Queue telemetry, trace linkage and run inspection exist. No engineering explanation endpoint binds visible policy evidence to a decision. |
| W17 | Performance & Concurrency Benchmark | ADAPT | T35 uses a separate load harness. The checked-in staging report describes an earlier environment with no independent sign-off. |
| W18 | Migration & Deployment Strategy | ADAPT | Deployment templates use unbound image references. Recovery fencing exists and the latest backlog still calls out cross-host verification. |

See [the complete review](Gap-Analysis.md), [file inventory](source-index.json) and [test crosswalk](test-crosswalk.json).
