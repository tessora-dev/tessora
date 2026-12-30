# Design decisions and limits

This register summarizes existing decisions. It introduces no new protocol or approval.

| Decision | Consequence for implementers | Authority |
|---|---|---|
| Freeze 0.4.7 Errata 2 including Bridge | Separate new readers and retain old receipt semantics. Escalate incompatibilities instead of changing the frozen fixture. | [Frozen release](spec/frozen/tessora-0.4.7-errata-2/README.md) |
| Keep NATS mandatory on the worker plane | Broker rights stay with Runtime. HTTP and gRPC serve local application handlers. | [Execution plane](spec/frozen/tessora-0.4.7-errata-2/docs/execution-plane.md) |
| Separate capability from exposure | Tools, skills and agents cannot self-authorize by discovery or prompt. | [Registry](spec/registry/docs/specification.md) |
| Keep identity providers replaceable | NewChat remains optional. Enforce authority at the business operation. | [Identity](spec/docs/identity-api.md) |
| Pin typed input provenance | Legacy needs means order. New output references require the negotiated dataflow profile. | [Execution](spec/engineering/docs/execution.md) |
| Share ancestor ceilings | Charge a logical operation once. Preserve its full ledger path and unresolved holds. | [Budget guards](spec/storage/060-engineering.sql) |
| Separate reference applications | Keep payment and procurement policy outside the generic effect boundary. | [Effects](spec/frozen/tessora-0.4.7-errata-2/docs/effects.md) |
| Separate evidence classes | Archive checks, static source findings, runtime replay and independent certification have different proof requirements. | [Verifier](spec/engineering/acceptance/verifier.md) |

## Open decisions

Issue #1 leaves the legacy resolveIncident disposition for owner review. Optional Conductor and Temporal profiles still need independent certification. Budget Credit Lease, Parallel Tool Batch and Multi-column Decision Profile remain [research proposals](spec/planning/road-to-0.6.md). No production cutover or live-store migration is authorized by this package.
