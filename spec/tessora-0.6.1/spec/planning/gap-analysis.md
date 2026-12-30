# Tessora 0.6.0 | Implementation gap analysis

**Source comparison blocked · 20 December 2026**

The requested repository is https://github.com/tessora-dev/tessora. Repository and README lookups returned 404. The authorized repository list yielded no match and the public GitHub page displayed 404. No source tree, commit or test log was available in the project. A previous description associates this implementation with 0.1. That statement establishes no present behavior. Private visibility, a rename and a removed repository cannot be distinguished here.

The middle column records specification gaps or open evidence requirements. All 18 implementation dispositions are UNVERIFIED. None is an observed code defect. See planning/repository-matrix.json for the individual route inventory. The frozen Runtime, Bridge and broker protocols require additional inspection against their own manifests.

| Stream | Established baseline or change | Source evidence required |
|---|---|---|
| W01 v0.5.5 Review Resolution | One parent with an implicit three-way spawn could not satisfy unique activation. See integrity/acceptance/verifier.md | Reconstruct five signed admissions and the publication lock from fixture bytes. Bind both schedules to the ordered inputs. |
| W02 Typed Dataflow & Artifact References | Fixed inputs and ordering edges cannot transmit fresh results. See dynamic/contracts/plan.schema.json | Locate parser and dispatcher. Add opt-in typed compilation and content-addressed resolution before the final dispatch fence. |
| W03 Hierarchical Budget Enforcement | Namespace siblings bypassed delegation ceilings. See storage/060-engineering.sql | Trace ledger transaction boundaries. Persist verified caps and serialize full ancestor postings including dispositions. |
| W04 Database Integrity Hardening | Some lineage and scheduler transitions depended on service code. See storage/055-integrity.sql | Inventory DDL and service roles. Exercise every new FK and deferred trigger as the actual writer. |
| W05 Host Preparation & Lifecycle | Abandoned preparations had no owner throttle. See integrity/contracts/host.schema.json | Trace host creation and sweeper. Add per-owner serialization, tombstones and authorized diagnostics. |
| W06 Release Manifest Consolidation | A historical baseline looked current. See edition.json | Inventory build inputs. Pin edition, prior archive, independent profile APIs and immutable core before generating clients. |
| W07 Executable Contract Verifier | No independent executable evidence producer shipped. See engineering/acceptance/verifier.md | Identify CI entry points. Deliver isolated verification commands later with per-suite evidence and fixture mutation tests. |
| W08 Existing GitHub Implementation Gap Analysis | The reported early implementation has no verified source snapshot here. See planning/gap-analysis.md | Pin source SHA, inspect routes, call sites, migrations, tests and deployment files. Bind every comparison row to evidence. |
| W09 Kernel Implementation Reconciliation | Compatibility with frozen semantics requires executable proof. See frozen/tessora-0.4.7-errata-2/bridge | Trace command, transaction, history, receipt and outbox through Bridge. Port adapters only after gap classification. |
| W10 Worker SDK & Runtime | The runtime wire baseline needs SDK and resource tests. See frozen/tessora-0.4.7-errata-2/contracts/local.proto | Trace session bootstrap, lease and cancellation. Map HTTP and gRPC local clients to the same scoped NATS session. |
| W11 NATS Integration & Recovery | Broker delivery alone cannot certify execution. See frozen/tessora-0.4.7-errata-2/contracts/nats-operations.json | Inspect broker ACL, outbox relay, ACK and redelivery code. Rebuild pending work from durable receipts. |
| W12 Identity & Authorization Integration | A provider adapter must preserve effective identity and separation of duties. See docs/identity-api.md | Map issuer, directory, policy head and object ACL to each route. Exercise B01 and protected approvals with synthetic identities. |
| W13 Capability Registry | Published membership does not imply Host eligibility. See registry/contracts/openapi.json | Trace signature verification and dependency closure. Compare pinned binding to Host entry on each dispatch. |
| W14 Visual Workflow Editor & DSL Round-trip | Canvas layout and LLM drafts require a canonical boundary. See docs/business.md | Inspect parser, serializer and renderer. Keep layout in a detached document and regenerate graph from authoritative source. |
| W15 AI Agent Runtime & Governance | Model estimates cannot authorize spend or tool use. See docs/agent.md | Trace model gateway, tool routing, checkpoint and settlement. Enforce maximums at reservation and recheck approval before effects. |
| W16 Observability & Explainability | Cross-plane diagnosis needs authorized evidence links. See docs/privacy.md | Inspect trace boundaries and audit persistence. Link receipts, policy, artifacts and postings under scoped read checks. |
| W17 Performance & Concurrency Benchmark | No runtime capacity measurements exist in the specification. See engineering/docs/operations.md | Identify load drivers and telemetry. Run reproducible cold and hot ancestor matrices with failure injection. |
| W18 Migration & Deployment Strategy | Empty-store DDL cannot upgrade existing history. See planning/road-to-0.6.md | Inventory stored readers, active runs, subjects and deployment manifests. Rehearse isolated restore, shadow replay and rollback. |

## Evidence and disposition rules

Record the branch, immutable Git SHA, archive digest, submodules, generated files and build constraints. Enumerate modules, service entry points, transport registrations, handlers, stores, deployment config and tests. For each operation trace authentication → authorization → command key → transaction → journal or outbox → retry and effect. Inspect negative cases on the same revision. Cross-check undocumented routes in reverse. Map each table, index, FK, role, grant and migration to the five ordered SQL references. Examine pending work and historical interpreter versions before proposing data changes.

Use KEEP only for matching semantics with passing positive and negative tests. Use ADAPT for a measured wire or storage difference with preservable behavior. Use REPLACE for a proven invariant violation that an adapter cannot contain. Use MISSING only after a complete tree search and entry-point inspection. Use UNVERIFIED for all weaker evidence. Capture path, symbol, line, test, command, environment, output digest, confidence and proposed action. A passing unit test cannot establish race safety. Block rollout on missing history, fencing, authority, financial or effect evidence.

## Route inventory

| Operation | Verb and path | Permission | Implementation |
|---|---|---|---|
| compile | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/drafts/compile | m2.compile | UNVERIFIED |
| publish | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/releases | m2.publish | UNVERIFIED |
| deploy | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/deployments | m2.deploy | UNVERIFIED |
| start | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases | m2.start | UNVERIFIED |
| browse | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases | m2.browse | UNVERIFIED |
| case_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId} | m2.case_get | UNVERIFIED |
| case_command | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/commands | m2.case_command | UNVERIFIED |
| signal | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/signals | m2.signal | UNVERIFIED |
| assert_fact | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/assertions | m2.assert_fact | UNVERIFIED |
| inbox | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/tasks | m2.inbox | UNVERIFIED |
| task_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task} | m2.task_get | UNVERIFIED |
| task_command | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/commands | m2.task_command | UNVERIFIED |
| evaluate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/decisions/evaluate | m2.evaluate | UNVERIFIED |
| session_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/sessions/{session} | m2.session_get | UNVERIFIED |
| session_command | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/sessions/{session}/commands | m2.session_command | UNVERIFIED |
| budget_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/budgets/{budget} | m2.budget_get | UNVERIFIED |
| fund | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/budgets | m2.fund | UNVERIFIED |
| govern | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/policies/commands | m2.govern | UNVERIFIED |
| policy_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/policies/{policy} | m2.policy_get | UNVERIFIED |
| release_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/releases/{release} | m2.release_get | UNVERIFIED |
| deployment_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/deployments/{environment} | m2.deployment_get | UNVERIFIED |
| journal_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/journal | m2.journal_read | UNVERIFIED |
| timeline_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/cases/{caseId}/timeline | m2.timeline_read | UNVERIFIED |
| turns_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/sessions/{session}/turns | m2.turns_read | UNVERIFIED |
| postings_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/budgets/{budget}/postings | m2.postings_read | UNVERIFIED |
| audit_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/audit | m2.audit_read | UNVERIFIED |
| liability_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/liabilities/{liability} | m2.liability_get | UNVERIFIED |
| liability_resolve | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/liabilities/{liability}/commands | m2.liability_resolve | UNVERIFIED |
| scope_get | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/scope | m2.scope_get | UNVERIFIED |
| scope_change | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/scope/commands | m2.scope_change | UNVERIFIED |
| registry_validate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/validate | registry.validate | UNVERIFIED |
| registry_publish | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles | registry.publish | UNVERIFIED |
| registry_inspect | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles/{digest} | registry.inspect | UNVERIFIED |
| registry_head | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles/{digest}/head | registry.head | UNVERIFIED |
| registry_transition | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/bundles/{digest}/commands | registry.transition | UNVERIFIED |
| registry_discover | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/discover | registry.discover | UNVERIFIED |
| registry_project | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/project | registry.project | UNVERIFIED |
| registry_ingest | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/registry/imports | registry.ingest | UNVERIFIED |
| dynamic_propose | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans | dynamic.propose | UNVERIFIED |
| dynamic_read | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest} | dynamic.read | UNVERIFIED |
| dynamic_validate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/validate | dynamic.validate | UNVERIFIED |
| dynamic_simulate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/simulate | dynamic.simulate | UNVERIFIED |
| dynamic_revise | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/revisions | dynamic.revise | UNVERIFIED |
| dynamic_admit | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/plans/{digest}/admissions | dynamic.admit | UNVERIFIED |
| dynamic_status | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run} | dynamic.status | UNVERIFIED |
| dynamic_control | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run}/commands | dynamic.control | UNVERIFIED |
| dynamic_delegate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run}/delegations | dynamic.delegate | UNVERIFIED |
| dynamic_lineage | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/dynamic/runs/{run}/lineage | dynamic.lineage | UNVERIFIED |
| integrity_host | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/hosts | integrity.host | UNVERIFIED |
| integrity_dispatch | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/dispatch | integrity.dispatch | UNVERIFIED |
| integrity_reserve | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/operations/reserve | integrity.reserve | UNVERIFIED |
| integrity_settle | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/operations/finish | integrity.settle | UNVERIFIED |
| integrity_create_schedule | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/schedules | integrity.create_schedule | UNVERIFIED |
| integrity_change_schedule | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/schedules/{id}/commands | integrity.change_schedule | UNVERIFIED |
| integrity_triage | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/imports/triage | integrity.triage | UNVERIFIED |
| integrity_audit | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/audit | integrity.audit | UNVERIFIED |
| integrity_list_runs | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/runs | integrity.list_runs | UNVERIFIED |
| integrity_list_plans | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/plans | integrity.list_plans | UNVERIFIED |
| integrity_list_allocations | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/allocations | integrity.list_allocations | UNVERIFIED |
| integrity_list_imports | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/imports | integrity.list_imports | UNVERIFIED |
| integrity_list_schedules | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/schedules | integrity.list_schedules | UNVERIFIED |
| integrity_list_investigation | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/integrity/investigation | integrity.list_investigation | UNVERIFIED |
| engineering_compile | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/flows/compile | engineering.compile | UNVERIFIED |
| engineering_inspect | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/preflight | engineering.inspect | UNVERIFIED |
| engineering_estimate | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/estimate | engineering.estimate | UNVERIFIED |
| engineering_resolve | POST /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/resolutions | engineering.resolve | UNVERIFIED |
| engineering_artifact | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/provenance/{digest} | engineering.artifact | UNVERIFIED |
| engineering_explain | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/explanations/{digest} | engineering.explain | UNVERIFIED |
| engineering_status | GET /m2/v1/tenants/{tenant}/namespaces/{namespace}/engineering/preparations/{digest} | engineering.status | UNVERIFIED |


## Frozen surfaces

The following operations are a contract inventory only. Compare the same source revision with each transport separately. Preserve the optional status of the Conductor facade.

| Surface | Operation | Route | Source |
|---|---|---|---|
| applications/payment/openapi.json | publishAccount | POST /accounts/revisions | UNVERIFIED |
| applications/procurement/openapi.json | submitRequest | POST /requests | UNVERIFIED |
| bridge/openapi.json | bridge_create | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/cases | UNVERIFIED |
| bridge/openapi.json | bridge_start | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs | UNVERIFIED |
| bridge/openapi.json | bridge_read | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/read | UNVERIFIED |
| bridge/openapi.json | bridge_suspend | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/suspend | UNVERIFIED |
| bridge/openapi.json | bridge_resume | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/resume | UNVERIFIED |
| bridge/openapi.json | bridge_cancel | POST /bridge/v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/cancel | UNVERIFIED |
| contracts/conductor.openapi.json | poll | GET /api/tasks/poll/{taskType} | UNVERIFIED |
| contracts/conductor.openapi.json | batchPoll | GET /api/tasks/poll/batch/{taskType} | UNVERIFIED |
| contracts/conductor.openapi.json | updateTask | POST /api/tasks | UNVERIFIED |
| contracts/gateway.openapi.json | read_artifact | GET /v1/artifacts/{ref}/revisions/{revision} | UNVERIFIED |
| contracts/gateway.openapi.json | upload_part | PUT /v1/uploads/{output}/{revision}/parts/{part} | UNVERIFIED |
| contracts/local.openapi.json | health | GET /v1/health | UNVERIFIED |
| contracts/local.openapi.json | invoke | POST /v1/invocations | UNVERIFIED |
| contracts/local.openapi.json | inspect | GET /v1/invocations/{invocation} | UNVERIFIED |
| contracts/local.openapi.json | cancel | DELETE /v1/invocations/{invocation} | UNVERIFIED |
| contracts/openapi.json | create_case | POST /v1/tenants/{tenant}/namespaces/{namespace}/cases | UNVERIFIED |
| contracts/openapi.json | start | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs | UNVERIFIED |
| contracts/openapi.json | query | GET /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run} | UNVERIFIED |
| contracts/openapi.json | command | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/commands | UNVERIFIED |
| contracts/openapi.json | signal | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/signals | UNVERIFIED |
| contracts/openapi.json | assertion | POST /v1/tenants/{tenant}/namespaces/{namespace}/runs/{run}/assertions | UNVERIFIED |
| contracts/openapi.json | decide | POST /v1/tenants/{tenant}/namespaces/{namespace}/human-tasks/{humanTaskId}/decisions | UNVERIFIED |
| contracts/openapi.json | claim | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/claim | UNVERIFIED |
| contracts/openapi.json | renew | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/renew | UNVERIFIED |
| contracts/openapi.json | release | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/release | UNVERIFIED |
| contracts/openapi.json | stage | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/outputs | UNVERIFIED |
| contracts/openapi.json | complete | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/outputs/{output}/complete | UNVERIFIED |
| contracts/openapi.json | begin | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/begin | UNVERIFIED |
| contracts/openapi.json | record | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/receipts | UNVERIFIED |
| contracts/openapi.json | effect_status | GET /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect} | UNVERIFIED |
| contracts/openapi.json | reconcile | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/reconcile | UNVERIFIED |
| contracts/openapi.json | retry | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/retry | UNVERIFIED |
| contracts/openapi.json | resolution | POST /v1/tenants/{tenant}/namespaces/{namespace}/effects/{effect}/resolutions | UNVERIFIED |
| contracts/openapi.json | incident_command | POST /v1/tenants/{tenant}/namespaces/{namespace}/incidents/{incident}/commands | UNVERIFIED |
| contracts/openapi.json | register | POST /v1/tenants/{tenant}/namespaces/{namespace}/workers/register | UNVERIFIED |
| contracts/openapi.json | advertise | POST /v1/tenants/{tenant}/namespaces/{namespace}/workers/advertise | UNVERIFIED |
| contracts/openapi.json | drain | POST /v1/tenants/{tenant}/namespaces/{namespace}/workers/drain | UNVERIFIED |
| contracts/openapi.json | artifact_access | POST /v1/tenants/{tenant}/namespaces/{namespace}/tasks/{task}/artifact-access | UNVERIFIED |
| contracts/openapi.json | incident_list | GET /v1/tenants/{tenant}/namespaces/{namespace}/incidents | UNVERIFIED |
| contracts/openapi.json | incident_get | GET /v1/tenants/{tenant}/namespaces/{namespace}/incidents/{incident} | UNVERIFIED |
| contracts/openapi.json | runtime_describe | GET /v1/tenants/{tenant}/namespaces/{namespace}/runtimes/{worker} | UNVERIFIED |
| contracts/openapi.json | runtime_apply | PUT /v1/tenants/{tenant}/namespaces/{namespace}/runtimes/{worker} | UNVERIFIED |

## NATS operation bindings

For each binding inspect the exact subject template, scoped principal, task-grant rule, response mapping and redelivery handling.

| Operation | Request | Response | Source |
|---|---|---|---|
| claim | #/components/schemas/ClaimRequest | openapi:claim | UNVERIFIED |
| renew | #/components/schemas/RenewRequest | openapi:renew | UNVERIFIED |
| release | #/components/schemas/ReleaseRequest | openapi:release | UNVERIFIED |
| stage | #/components/schemas/StageRequest | openapi:stage | UNVERIFIED |
| complete | #/components/schemas/CompleteRequest | openapi:complete | UNVERIFIED |
| begin | #/components/schemas/BeginRequest | openapi:begin | UNVERIFIED |
| effect_status | empty | openapi:effect_status | UNVERIFIED |
| register | #/components/schemas/worker-register | openapi:register | UNVERIFIED |
| advertise | #/components/schemas/worker-advertise | openapi:advertise | UNVERIFIED |
| drain | #/components/schemas/worker-drain | openapi:drain | UNVERIFIED |
| artifact_access | #/components/schemas/artifact-read | openapi:artifact_access | UNVERIFIED |
| sync | empty | runtime-desired | UNVERIFIED |
| observe | runtime-observed | runtime-desired | UNVERIFIED |
| cancel_ack | runtime-cancel | empty | UNVERIFIED |
| call_read | empty | adapter-call | UNVERIFIED |
| call_update | adapter-call-update | adapter-call | UNVERIFIED |

## Profile storage targets

The table counts below come from the isolated 0.6 reference installation. Compare by column, constraint, role, policy, trigger, lock order and transactional owner. The machine register includes the actual column UPDATE role observations.

| Reference table | Columns | Source |
|---|---|---|
| tessora_dynamic.accepted_edges | 8 | UNVERIFIED |
| tessora_dynamic.acks | 4 | UNVERIFIED |
| tessora_dynamic.allocations | 10 | UNVERIFIED |
| tessora_dynamic.history | 11 | UNVERIFIED |
| tessora_dynamic.operation_links | 10 | UNVERIFIED |
| tessora_dynamic.outputs | 8 | UNVERIFIED |
| tessora_dynamic.pending | 4 | UNVERIFIED |
| tessora_dynamic.plans | 9 | UNVERIFIED |
| tessora_dynamic.preparations | 14 | UNVERIFIED |
| tessora_dynamic.queue | 7 | UNVERIFIED |
| tessora_dynamic.receipts | 8 | UNVERIFIED |
| tessora_dynamic.records | 6 | UNVERIFIED |
| tessora_dynamic.revocations | 5 | UNVERIFIED |
| tessora_dynamic.runs | 19 | UNVERIFIED |
| tessora_dynamic.schedule_events | 6 | UNVERIFIED |
| tessora_dynamic.schedules | 11 | UNVERIFIED |
| tessora_dynamic.ticks | 6 | UNVERIFIED |
| tessora_m2.audit | 9 | UNVERIFIED |
| tessora_m2.bridges | 10 | UNVERIFIED |
| tessora_m2.budget_liabilities | 13 | UNVERIFIED |
| tessora_m2.budgets | 22 | UNVERIFIED |
| tessora_m2.case_links | 7 | UNVERIFIED |
| tessora_m2.cases | 13 | UNVERIFIED |
| tessora_m2.checkpoints | 6 | UNVERIFIED |
| tessora_m2.delegations | 10 | UNVERIFIED |
| tessora_m2.deployments | 7 | UNVERIFIED |
| tessora_m2.evaluations | 8 | UNVERIFIED |
| tessora_m2.extension_audit | 11 | UNVERIFIED |
| tessora_m2.funding_entries | 9 | UNVERIFIED |
| tessora_m2.inputs | 14 | UNVERIFIED |
| tessora_m2.journal | 12 | UNVERIFIED |
| tessora_m2.liability_events | 8 | UNVERIFIED |
| tessora_m2.outbox | 8 | UNVERIFIED |
| tessora_m2.policy_heads | 7 | UNVERIFIED |
| tessora_m2.postings | 10 | UNVERIFIED |
| tessora_m2.privacy_holds | 8 | UNVERIFIED |
| tessora_m2.receipts | 8 | UNVERIFIED |
| tessora_m2.releases | 8 | UNVERIFIED |
| tessora_m2.scope_directory | 6 | UNVERIFIED |
| tessora_m2.sessions | 13 | UNVERIFIED |
| tessora_m2.tasks | 13 | UNVERIFIED |
| tessora_m2.timers | 8 | UNVERIFIED |
| tessora_m2.turns | 11 | UNVERIFIED |
| tessora_m2.votes | 8 | UNVERIFIED |
| tessora_m2.watermarks | 4 | UNVERIFIED |
| tessora_registry.acks | 4 | UNVERIFIED |
| tessora_registry.dependencies | 5 | UNVERIFIED |
| tessora_registry.history | 11 | UNVERIFIED |
| tessora_registry.members | 7 | UNVERIFIED |
| tessora_registry.pending | 4 | UNVERIFIED |
| tessora_registry.queue | 7 | UNVERIFIED |
| tessora_registry.receipts | 8 | UNVERIFIED |
| tessora_registry.records | 6 | UNVERIFIED |
| tessora_registry.triage | 5 | UNVERIFIED |
| tessora_registry.version_names | 5 | UNVERIFIED |

## Reproducible specification delta

The comparison uses raw member SHA-256 values from the 0.5.5 distribution and the 0.6.0 tree. Exclude the self-referencing report, delta, edition and checksum manifest. See planning/archive-delta.json for paths and both digests. The historical baseline and handoff renames appear as removal and addition. No frozen member changed. This comparison concerns specification artifacts only.

- 108 added files
- 11 modified files
- 2 removed files
