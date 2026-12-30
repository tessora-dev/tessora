# Design sequence and implementation boundary

[Existing implementation based on 0.1](https://github.com/tessora-dev/tessora) is a reference supplied by the project owner. Preserve it unchanged through specification 0.6. No compatibility audit has been assumed. Specification editions and delivery milestones are independent. The following editions are planned, with entry evidence required before the associated implementation tickets.

| Edition | Deliverable and design exit test | Blocks |
|---|---|---|
| 0.3.3 | Review dispositions, amended machine contracts, payment recovery, independent stream ownership, lock protocol and incident commands. Classify every negative fixture against a repaired control. | F01, F06, F08, F11, F12 review |
| 0.4 | Runtime foundation and 002 DDL. Replay a fork across worker loss with duplicate, missing and reordered deliveries. Trace every mutation to a table, authority and event. | K02–K05 |
| 0.4.1 | Runtime contract hardening, two review reports and causal replay controls. | F06, F12, K01–K05 |
| 0.4.2 | Runtime, sidecar, NATS RPC, Conductor subset and Temporal connector contracts. | X01–X06 |
| 0.4.3 | Trust, upload, replay and Runtime 1.1 contracts. | H01–H26 |
| 0.4.4 | WorkerSets, operational leases and Runtime 1.2. Freeze 0.4.x functional scope. | S01–S14 and C159–C172 |
| 0.4.5 | Domain-neutral core, heartbeat retention and isolated reference gates | D01–D20 |
| 0.4.6 | Core publication proof, retention and operational resilience | D46-01 through D46-14 corrections, C193–C206 |
| 0.4.7 | Frozen core with C46 dispositions and controlled recovery | F11, F12 and K05, C207–C218 |
| 0.4.7 Errata 1 | Shared components, diagnostic consistency, guarded lookup and combined loss replay | C219–C227, frozen M0 and M1 |
| 0.5 | Business and AI orchestration. Walk a complete procurement case with delegation, disputed evidence, budget exhaustion and recovery. | B01–B05 |
| 0.6 | Authoring, developer experience and lifecycle. Round-trip a generated workflow through editor, compiler, simulation and migration dry run. | R01–R04 |

## 0.4 design coverage and pending engineering evidence

* K01 requires a typed literal and reference grammar, diagnostics, metadata exclusions and deterministic dependency locks. Distinguish capability interface, signed implementation and mutable deployment. Compute effective retry, duration, concurrency and cost limits from capability defaults, node tightening and administrative ceilings. Reject widening or empty intersections. Persist resolved values and the policy digest.
* K02 requires a revisioned event catalog, transition table and token truth tables for joins, skipped edges, generations, cancellation and terminal recovery. Define 002 before any writer uses attempts, inbox, outbox, timers, relay cursors or quarantine. Supply indexes, grants, retention, upgrade and restore cases. Unsupported grammar stays disabled.
* K03 requires registration, attestation, renewal, drain, compatible pools, class isolation, subject ACLs, durable consumer ownership, ACK and dead-letter rules. Keep JetStream mandatory. Measure renewal writes per active lease and test broker loss. Specify immutable artifact read and renewal grants with exact request binding. Specify trace propagation, bounded metrics and alert thresholds.
* K04 requires scoped scheduler projections without payloads, quota ownership, fair admission, map item keys, child inputs, parent projections, exclusions, stable ordering, empty and failed joins. Test adversarial tenants and prove no cross-scope reads.
* K05 requires the generic effect contract, a fake external adapter, independent recovery evidence and one confirmed operation after reply loss. Applications have separate optional suites.

## 0.5 and 0.6 design backlog

B01 and B05 separate service start, authorship, publication and deployment rights. Pin provenance and require a provider-neutral identity adapter. B02 and B03 specify case-relative roles, manager changes, typed forms, reassignment, veto, delegation, inbox commands and decision tables. Model compensation as a new linked authorized effect. B04 pins agent, model, prompt, tools and pricing. Define memory selection, checkpoint, turn, observation, tool authorization and atomic budget accounting. Resume at turn 41 without repeating paid work.

R01 defines migration preconditions, dry-run diffs, incompatible histories and rollback boundaries. R02 supplies isolated simulation, debugging and redacted traces. R03 specifies an LLM generation profile, visual layout separate from executable content, SDK conformance, capability publication and marketplace trust, plus n8n import with explicit losses. R04 defines benchmarks, recovery drills and certification. Require a rejected unsafe generated workflow and a lossless supported editor round trip.

## After the 0.6 baseline is accepted

Record the repository commit, build a requirement-to-code gap matrix and classify each difference as compatible, adapter, migration, replacement or deferred. Start with durable identity, persisted state, NATS subjects, message versions and replay safety. Preserve old execution semantics for in-flight runs. Before corrective changes specify a dual-read window, rollback point, backup restore test and operator sign-off for irreversible migrations. Do not infer that any schema here can be applied directly to the existing database.



