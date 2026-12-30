# Scheduling and admission control

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [transport, capacity and fairness](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transport.md), [runtime-controls](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime-controls.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The global scheduler picks a compatible pool. Each worker controls local concurrency. An idle replica does not guarantee a usable GPU or an available provider budget.

## Accounting
|Class|Scope and behavior|
|---|---|
|Capacity|CPU millicores, bytes, VRAM and slots. Reserve per attempt and release on finish or fenced expiry.|
|Rate|Provider requests and tokens per time window. Gate before sending, including retries.|
|Consumption|Root and namespace spend. Reserve a maximum before invocation, then settle actual usage.|
|Storage|Reserve staged bytes. Count retained data until confirmed deletion.|

Subtract runtime, resident models and safety headroom once. Admit a task only if every resource fits and both worker and capability concurrency allow it. Perform local checks and reservations atomically. A worker with 7 usable cores and 5.5 reserved can admit a one-core parser. A two-core OCR waits. Goroutines share memory. Use process or pod limits for hard isolation.

## Fairness and locality
First filter by namespace export, classification, region, image version, required model and dedicated-pool policy. Apply weighted deficit round robin among eligible namespaces before publication. Charge estimated class cost, age interactive and batch queues and allow borrowing only from unused shares. Prefer warm models and nearby data after hard constraints. Bound in-flight dispatch to avoid a large broker backlog defeating fairness.

## Autoscaling
Scale KEDA against outstanding work by pool and class. Include eligible database backlog in scale-from-zero signals. Keep one warm replica when cold-start latency breaches target. Track model load time, queue age and reservation utilization. Registration capacity is advisory. Final local checks prevent oversubscription.
