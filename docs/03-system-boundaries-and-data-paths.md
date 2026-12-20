# System boundaries and data paths
The server owns four entry points. HTTP handles commands and queries. The inbox applies verified results. Timers deliver durable deadlines. The reconciler repairs missed work. All four call the same transition code.

![system diagram](../design/system.svg)

## Deployment responsibilities
|Boundary|Owns|May write|
|---|---|---|
|API and policy|Sessions, resource checks, projections|Validated domain commands|
|Kernel|Tokens, joins, decisions, leases|Runtime state, history and outbox|
|Dispatch|Quota admission, pool selection, publish retry|Reservations and delivery records|
|Worker SDK|Local admission, execution, progress|Scoped staging objects and result messages|
|Artifact broker|Digest checks and scoped reads|Object metadata and access audit|
|Telemetry|Sampled diagnostics|Telemetry backends only|

## Trust boundaries
Browsers and authenticated channel adapters call the API. Workers cannot open database connections to the kernel. Only control services can publish work. An external identity provider authenticates people. A credential broker resolves references at use time. Each external adapter must expose a reconciliation strategy before a write capability is admitted.
