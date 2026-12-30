# Architecture and ownership

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Boundaries

The proof of external write safety is the standalone publication path in conformance.md. A dedicated retention login discovers only assigned scopes and cleans eligible heartbeat keys. The maintenance owner supplies a rolling horizon of UTC partitions. The issuer is a separate availability dependency with bounded degraded operation. Neither maintenance nor issuer failure can manufacture task ownership.

The control plane stores a WorkerSet per scoped worker and separate immutable packaging revisions. One revision admits multiple attested Runtime instances. A session belongs to exactly one instance. Work is pooled and ownership starts at claim commit. Read execution.md for the admission, rollout and lease transactions.

```mermaid
flowchart TD
    A[Operator] --> B[Kernel]
    B --> C[PostgreSQL]
    B --> D[Shared work consumer]
    D --> E[Runtime A]
    D --> F[Runtime B]
    E --> G[Local handler A]
    F --> H[Local handler B]
    E --> I[Session A results]
    F --> J[Session B results]
    I --> B
    J --> B
```

The Go kernel receives validated commands and recorded inputs. Its transition function has no live network, directory, model, clock or random dependency. The transaction coordinator supplies database time, identifiers and versioned decisions. PostgreSQL owns current state, evidence, receipts and the transactional outbox. NATS JetStream is required for at-least-once work, result and effect delivery. Only the kernel appends run history. The effect service appends its own versioned history as defined in [contract decisions](contract-corrections.md). Core NATS is reserved for expendable progress. S3-compatible storage holds immutable large artifacts. Kubernetes isolates trust zones. Modules may share a deployment except where doing so would expose provider credentials to ordinary workers.

```mermaid
flowchart TD
 A[Studio / CLI / LLM] --> B[Compiler and registry]
 B --> C[Signed release]
 C --> K[Kernel and human tasks]
 D[Identity resolution and live policy] --> K
 K --> S[Admission and scheduler]
 S --> P[(PostgreSQL)]
 K <--> P
 P --> O[Outbox relay]
 O --> N[JetStream]
 N --> W[Worker pools]
 W -->|signed results| N
 N --> I[Durable result inbox]
 I --> K
 W --> F[Effect service]
 F -->|fenced transaction| K
 F --> X[Enterprise provider]
 W --> U[Staging and artifacts]
```

| ADR | Decision and reason | Owner and reopening condition |
|---|---|---|
| D1 | Airflow-style weighted slots plus trust-constrained routing avoid GPU and provider overcommit | Scheduler, reopen on starvation or measured hot quota rows |
| D2 | Stable effect identity and reconciliation separate a completed task from a confirmed business operation | Effects, reopen when provider guarantees change |
| D3 | Separate notifications, reads and validated commands as in Temporal. Add verified assertions | API, reopen on new externally asserted facts |
| D4 | Pin the compiled graph, worker images and policy version while keeping revocation live | Registry, reopen on interpreter incompatibility |
| D5 | Agent checkpoints and pre-authorized tools limit repeated spend and irreversible actions | Agents, reopen on new tool or delegated authority |
| D6 | Case milestones span child runs. Human decisions bind exact revisions | Cases, reopen on directory or authority model change |
| D7 | Pin, mock and compare in isolation. Reprocess bounded datasets without production writes | Studio, reopen on new egress path |
| D8 | Conductor-style distributed tasks use signed, typed capabilities. Visual editing and LLM authoring share one compiler | Compiler, reopen on schema or trust change |

## Delivery map

| Foundation | Required contract evidence | Runtime owner |
|---|---|---|
| F01–03 | Grammar, closed types, workflow, IR, diagnostics and fork example | K01 |
| F04–05 | Principal binding, threat controls, capability and release locks | K02, K03, B05 |
| F06–07 | Signed grant transport, Worker lifecycle, signed results, artifact verification | K03 |
| F08–09 | Effect intent, assertion and approval chain, actor matrix | K05, B01–B03 |
| F10–11 | Error classes, replay rules, database keys and RLS | K02–K05 |
| F12 | Scenario oracles, negative cases and traceability | QA across all milestones |

Scope hierarchy is tenant → namespace → case → run → task → attempt. A case may have many linked runs. A task may have many attempts but only one accepted output. An effect may span attempts and runs. The tenant-wide authority key prevents a second namespace creating another effect for the same document and operation unit. A namespace is distinct from a pool, broker subject, geographical location and security zone.

Scale by independently adding worker pods to compatible pools. One worker may host several handlers under one resource meter. Use separate pods for incompatible trust or resource boundaries. A local transform, timer or pending human task must never require a resident worker.



## Confirmation, incident and graph ownership

```mermaid
flowchart TD
    P["Provider"] --> L["Effect ledger"]
    L --> I["Ordered import"]
    I --> B{"Evidence sufficient?"}
    B -->|No| Q["Bounded lookup or review"]
    Q --> L
    B -->|Yes| A{"Automatic policy and live authority?"}
    A -->|Yes| S["Atomic system resolution"]
    A -->|No| H["Independent human review"]
    H -->|Fenced with verified output| D["Adoption decision"]
    H -->|Live resume| R["Normal inbox gate"]
    S --> R
    D --> G["Kernel promotion guards"]
    R --> G
    G --> T["One committed output"]
```

The kernel imports immutable facts and serializes decisions per run. Confirmation cannot mint execution authority. Fenced adoption bypasses worker submission only under the separate audited decision in [recovery](recovery.md). An external observer measures provider calls independently of the history. Policy snapshots, lookup reservations and decision rows belong to the core database. The application owns provider-specific receipt validation through its registered adapter contract.

## Errata 1 ownership

The registry owns the standalone schemas. F12 derives and compares all shared control components before generating clients. The kernel owns the run policy and incident audit. The effect service alone reserves lookup slots under the effect lock. Storage verifies scope, sequence and time. Network completion and authority at send time remain effect-service responsibilities. See [contract integrity](contract-integrity.md).

```mermaid
flowchart TD
    A["Verified lookup"] --> B["Resolve inc1"]
    B --> C{"Live proposal accepted?"}
    C -->|Yes| D["Normal promotion guards"]
    C -->|Session lost first| E["Fence epoch"]
    E --> F["Open inc2"]
    F --> G["Independent adoption"]
    G --> D
    D --> H["One output"]
```

The combined loss path is a new test of the existing decision model. Two audit decisions share the original effect and epoch. The separate incident IDs and decision modes prevent an ambiguity clearance from authorizing a later adoption.
