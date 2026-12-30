# Verification and release evidence

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [frozen verifier](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/acceptance/verifier.md), [engineering verifier](../spec/tessora-0.6.1/spec/engineering/acceptance/verifier.md), [release verification](../design/release-gates/Verification.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The bundled verifier checks the design package offline. Engineering teams must additionally exercise real database, broker, identity, object and provider boundaries before release.

## Test strategy
|Layer|Required evidence|
|---|---|
|Unit|Deterministic clock, injected IDs and seeded jitter. Cover every state transition, missing data, boundary amount and reducer.|
|Contract|Run identical valid and invalid vectors through Go and Python. Compare normalized data and error pointers.|
|Integration|Use real PostgreSQL and JetStream. Terminate workers before and after commit, after PubAck and during renewal. Submit simultaneous approvals.|
|Scenario|Run a complete application trace. Assert branch generations, document lineage, effective actor, settled budget and provider call count.|
|Isolation|Attempt cross-tenant reads, forged namespaces, stale grants, unauthorized exports and access between unrelated external principals. Inspect telemetry for leakage.|
|Recovery|Advance time through reminders and deadlines. Restore an older backup against newer provider receipts. Verify old approvals cannot be replayed.|
|Load|Measure timeouts, p95 and p99, fair shares and cold starts. Saturate batch work while sending interactive tasks.|

## Evidence contract
For each test ID record build digest, seed, setup, injected fault, expected result, actual result, linked event IDs and reviewer. Redact payloads. Store machine results with CI artifacts. A skipped required check blocks the milestone. Static schema success is insufficient for runtime claims.

## Definition of done
Every work item names its test IDs in design/backlog.md. Add a failing test for the specific behavior, implement the smallest end-to-end slice, run the affected checks and document migrations and remaining limitations. Merge only after compatibility and incident recovery checks pass.
