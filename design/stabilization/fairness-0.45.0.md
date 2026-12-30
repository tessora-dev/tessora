# 0.45.0 · Fair dispatch for provisioned tenants

## Scope and configuration

One multi-tenant scheduler process shares a clock across its primary lane
and up to 63 secondary lanes. Each lane keeps its own credentials, scope,
database pool, broker connection, retry loop and health slot. The existing
multi-tenant host restrictions still apply, including plain-engine scopes,
one namespace and single-replica streams. Provision logins and broker
permissions as in [tenant isolation](isolation-0.12.0.md). This example uses
acme as the primary tenant and beta as the secondary.

```sh
export TESSORA_SCHEDULER_TENANTS=beta
export TESSORA_SCHEDULER_FAIR='32,4,acme:1:8,beta:1:28'
```

| Field | Meaning |
| --- | --- |
| 32 | Upper bound on total grants per second in this process, 1–10000 |
| 4 | Maximum observed WORK messages per subject before deferral, 1–32 |
| acme:1:8 | Tenant name, relative weight (1–64) and grants per second (1 through total) |
| beta:1:28 | Equal weight with a higher ceiling for spare capacity |

Set the policy only through the trusted deployment configuration. List
every provisioned tenant exactly once including the primary. Use canonical
unsigned decimal integers and no spaces. Empty or absent policy keeps the
legacy scheduler. A nonempty invalid policy fails startup, including use
with a single tenant. The lightest share must satisfy
`total × minimum weight >= 4 × sum of weights` to allow scheduling margin
within the bounded wait. A low per-tenant ceiling can intentionally slow
that tenant further.

**Deploy one active scheduler per group for these limits.** More replicas
multiply the grant budget. The broker count is an observation followed by
a publish, so it cannot enforce an atomic cluster-wide cap. The existing
WORK stream limit of 32 remains a separate broker safeguard. Switching or
restarting a process resets its pacing clock. Coordinate writers before
changing a budget. To roll back, remove the policy and restart the
scheduler in a controlled handoff. No migration or change to a workflow,
worker, signed trigger, admission endpoint or provider is required.

## Dispatch and backpressure

1. Drain at most one sweep turn, then take a scoped outbox lease. Each
   phase has its own two-second context. Empty lanes request nothing.
2. For a WORK item, read pending plus unacknowledged work on its subject.
   A full subject returns the owner-guarded lease with a 100 ms delay.
3. Submit one eligible item to the shared gate. Among active waiters below
   their ceilings, the smallest virtual start tag wins. Advance the winning
   lane by the inverse of its weight. Idle tenants cannot bank time and
   unused capacity can go to another tenant up to its own limit.
   The gate admits one item at a time, with minimum spacing at both
   levels. It counts grants including failed publish attempts.
4. Wait at most 500 ms for a grant. A quota timeout defers the same
   dispatch ID. If the request is cancelled before sending, lease cleanup
   gets a separate bounded 250 ms context. A failed cleanup leaves the
   original five-second lease to expire. After publication starts, normal
   PubAck and outbox recovery rules apply. Never infer a failed external
   operation from a broker timeout.
5. Each tenant performs its own broker I/O after leaving the gate. No
   transaction or shared gate lock spans a wait for another tenant. Rates
   measure dispatch grants. An idle worker, slow broker or blocked database
   can limit actual completions. The gate does not revoke active leases,
   throttle API starts or reassign a worker to a different tenant.

## Observing a rollout

Slot 0 is the primary. Slots 1 onward follow TESSORA_SCHEDULER_TENANTS in
deployment order. Keep that mapping with the rollout. No actor, workflow
or tenant name becomes a metric label. Scrape /metrics, and load
[these rules](../../deploy/observability/alerts.yaml) in Prometheus.

| Scheduler metric suffix | How to use it |
| --- | --- |
| dispatched_total | Successful deliveries per slot |
| quota_backoffs_total | Check the tenant and shared caps when this increases |
| broker_backpressure_total | Check consumer health and unacknowledged WORK |
| dispatch_wait_seconds_total | Cumulative grant wait including timed-out waits |
| pending, oldest_seconds | Queued work and age, including already published queued tasks |
| starvation | Healthy, positive backlog at least 30 seconds old and no observed dispatch progress for 30 seconds |
| up | A recent turn and probe are required. A stale slot reports NaN for backlog and starvation |

All names above start with `tessora_scheduler_`. A successful publish
resets starvation. Also monitor age for very slow but nonzero throughput.
A slot outage has a separate alert. Readiness of the primary alone does
not certify all secondary slots.

## Verification

Run these checks from a clean checkout with the [0.44 prerequisites](pilot-0.44.0.md).

```sh
go test -race -count=1 -run 'Gate045|Health045|DispatchPolicy045' ./cmd/server ./internal/transport
sh tests/integration.sh -v -run '^Test(Pressure045|Weighted045|SchedulerHost|T38)$'
sh tests/fair045.sh smoke
sh tests/fair045.sh sustained
```

Check explicit PASS lines. The ordinary service suite tests two saturated
queues at 16 grants/s with 1:3 weights. Of the first 24 deliveries the
small lane must receive 5–7. Check both durable consumers and both
outboxes after 48 grants. Separate tests fill the broker, hit the quota,
cancel a waiting dispatcher, and block one tenant's database. Synthetic
gate tests cover 64 lanes, cancellation and timing boundaries.

The latency experiment uses the 0.44 HTTP servers and restricted SDK
worker subprocesses, one echo workflow per root, independent JetStream
processes and shared PostgreSQL. Both lanes remain running. Only acme
receives arrivals during three baseline periods at one per second.
During period four, beta receives four per second while acme stays at
one. This measures latency under additional load. Saturation and exact
grant shares are checked separately. The runner prints an evidence
directory. Retain run.txt and service.log.

Smoke uses ten-second periods and has no percentile gate. Sustained uses
30 minutes per period plus a 15-second warm-up before each. Exclude
warm-up from latency and include it in receipt reconciliation. Use
nearest-rank p99 across all three baseline samples pooled. Mixed acme p99
must be at most 120% of this baseline. The measurement starts at each
scheduled arrival and ends on observed durable completion. A missed
arrival interval, a minute without completion, a non-completed root,
a missing admission receipt or a missing output fails the run. Preserve
failures and compare only matching resource profiles. Single-host timing
does not qualify a production SLA, multi-replica quota or external
provider behavior.

For the mixed regression run
`TESSORA_PILOT_FAIR=1 TESSORA_PILOT_ROUNDS=5 sh tests/pilot044/run.sh`.
This variant routes the pilot's outbox publications through the same
32/s gate and four-message pending limit. It retains manual sweep
checkpoints for the Map upgrade assertions. Reconcile the generated
reports with the [pilot procedure](pilot-0.44.0.md) using batch 4 and
rounds 5. No manual wait time enters the automatic-task p99 comparison.
