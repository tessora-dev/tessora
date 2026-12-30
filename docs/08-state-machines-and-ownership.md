# State machines and ownership

> **Status · Partly superseded · 0.1 baseline for `wf/v1`.** The claim endpoint below is the legacy HTTP binding. `RETRY_WAIT` is specified here and in the frozen catalog, but `main` does not implement it. Target design: [transitions](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md), [runtime](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md), [runtime-wire](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-wire.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## Execution state
|From|Input|To and effect|
|---|---|---|
|CREATED|Start accepted|RUNNING with initial token|
|RUNNING|Only durable waits remain|WAITING, release worker capacity|
|WAITING|Valid message, timer or decision|RUNNING on one successor|
|RUNNING or WAITING|Pause|PAUSING blocks new dispatch. PAUSED after active attempts settle or expire.|
|PAUSED|Resume|Reevaluate persisted timers and queued facts in sequence.|
|Any active state|Cancel|CANCELLING fences queued work. Cancel children and reconcile started effects.|
|CANCELLING|Outstanding undo|COMPENSATING then CANCELLED or INCIDENT|
|Active|Unresolved fault|INCIDENT until authorized resolution|
|RUNNING|Root completion|COMPLETED, REJECTED or FAILED as defined by the root outcome|

## Task and lease
A task moves READY → QUEUED → RUNNING. A worker calls the claim endpoint before work. The server validates dispatch ID and pool, locks the task and issues an attempt ID, monotonically increasing epoch and grant. Default lease is 60 seconds with renewal every 20 seconds. Renewal requires the current worker and epoch before expiry. JetStream progress ACKs never renew a database lease.

Accept completion only for a live matching lease and an open execution generation. Commit SUCCEEDED once. Retryable failures enter RETRY_WAIT and requeue after exponential delay with jitter, capped at 60 seconds and three total attempts by default. A known permanent failure follows a fault edge or opens an incident. Uncertain external writes enter UNKNOWN_OUTCOME.

## Races
Cancel, timeout, resume and completion compete through the same serialized transition. Record the winner. Subsequent operations return the stored result for identical requests or a conflict for a different action. Preserve late evidence for reconciliation.
