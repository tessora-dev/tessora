# Architecture · durable work and bounded agents

This is the target architecture. See [implementation status](IMPLEMENTATION-STATUS.md) for the observed source.

~~~mermaid
flowchart TD
  A["Human or agent proposal"] --> B["Scoped API and authorization"]
  B --> C["Planner and registry"]
  B --> H["Case and human tasks"]
  C --> H
  C --> M["Meter and holds"]
  H --> J["Frozen Bridge"]
  J --> K["Kernel and durable history"]
  K --> N["NATS and JetStream"]
  N --> R["Scoped Runtime"]
  R --> L["Local HTTP or gRPC handler"]
  L --> R
  R --> N
  N --> K
  K --> E["Effect service"]
  M --> E
  E --> P["External provider"]
~~~

Arrows show logical dependencies and traffic. The diagram does not grant a database or transport permission.

| Boundary | Durable decision | Recovery rule |
|---|---|---|
| Planner and registry | Pin revision, binding, schema, Host and effective authority | Recheck eligibility at the final dispatch fence |
| Case and decision services | Bind votes and decisions to a revision and evidence | Restore the wait and reauthorize before acting |
| Meter | Hold the maximum for a concrete operation on the entire budget path | Keep unknown usage held until reconciliation |
| Bridge and kernel | Bind origin and run, commit receipt, transition and outbox | Recover the same logical command after reply loss |
| Runtime | Own a scoped execution session and local capacity | Fence replaced sessions and reject stale completions |
| Effect service | Control provider writes under a verified grant | Look up an ambiguous result using its original key |

## Follow one execution

A proposal is validated against the signed registry and budget. Preparation creates an inert case. Admission establishes a scoped run. The controller schedules ready branches independently. Each committed result carries its producing run, generation, node and schema. A typed consumer resolves only approved artifacts. A legacy dependency provides order alone.

The research trial uses three separately admitted reads and a new revision for the ordered merge. A human approves the pinned report and recipients. A lost mail reply triggers lookup. A revoked mandate blocks sending. Follow [execution contracts](spec/engineering/docs/execution.md), [research inputs](spec/engineering/fixtures/research.json) and [the two trial schedules](spec/integrity/acceptance/golden-matrix.json).

For protocol details see [Runtime wire](spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md), [Bridge](spec/frozen/tessora-0.4.7-errata-2/bridge/specification.md) and [operating criteria](spec/engineering/docs/operations.md).
