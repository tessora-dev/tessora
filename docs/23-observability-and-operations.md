# Observability and operations

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [operations](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/operations.md), [engineering operations](../spec/tessora-0.6.1/spec/engineering/docs/operations.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Propagate traceparent and tracestate through HTTP and NATS. Link message processing to producer spans. A join links contributing branches. Resume long waits with a fresh trace linked to prior work. Rebuild the full timeline by execution ID even when traces are sampled.

## Signals
|Question|Evidence|
|---|---|
|Where did time go?|Record ready, queued, received, started, finished and committed timestamps. Use monotonic worker durations. Separate human wait, retry backoff and provider latency.|
|Which branch matters?|Compute the longest weighted path over actual visits including waits, not static nodes. Report clock uncertainty.|
|Who authorized this?|Record principal, represented party, policy version, resource digest, decision, reason and outcome. Append a correction rather than editing history.|
|What did it cost?|Aggregate provider charge IDs, tokens, GPU seconds, artifact storage and estimated allocations separately.|

Collect OTel through a bounded collector queue. Send metrics to Prometheus, traces to Tempo and redacted structured logs to Loki. Keep IDs out of metric labels. Use bounded pool, class, outcome and environment. Control-plane audit and accounting stay durable even when telemetry backends are unavailable.

## Initial release objectives
On the declared staging hardware, sustain 50 short task completions per second for 30 minutes with 100 concurrent runs. Target p95 ready-to-dispatch under 2 seconds at that load. Exclude intentional quota waits and report them independently. Require zero duplicate accepted effects. These are verification targets. Record hardware, versions, error rate and latency distribution before release.

Page on an unknown external write outcome, cross-tenant violation or data loss. Alert on oldest outbox age above 30 seconds for five minutes, no eligible worker for two minutes or rising redeliveries. Route to the incident procedures.
