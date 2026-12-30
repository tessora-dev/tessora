# 0.48.0 · Distributed fair dispatch

The optional shared scheduler in `cmd/server` coordinates **dispatch grants**
across replicas of one database cell. A grant authorizes one publication
attempt. It does not promise a worker slot, a completed workflow, or a
successful external operation. An uncertain commit, expired delivery or
failed publication can consume capacity. Never refund that capacity or
infer that an external write failed.

## Rollout

1. Follow the [0.45 procedure](fairness-0.45.0.md) for credentials,
   weights, subject limits and binding checks. Keep a single namespace,
   2–64 explicitly provisioned plain-engine tenants, one shared writable
   PostgreSQL database and matching JetStream endpoints. Secondary
   logins retain their own database scope and broker credentials.
   Three-replica streams and Pack hosts remain outside this profile.
2. Drain and stop **all** writers that can dispatch from this cell.
   Include older binaries, recovery tools and independent relays. A
   standalone `cmd/control dispatcher` does not participate. Do not mix
   these writers with a distributed cohort.
3. Reapply [tenant isolation](../../deploy/tenant-isolation.sql) as the
   schema owner before starting replicas. The script preserves existing
   state. There is no change to workflow tables, commands or SDK payloads.
   The bound `scheduler` login coordinates a single protected
   `wf_security.dispatch_gate` row. Regular secondary logins cannot see or
   update it. The trusted scheduler can modify accounting state and must
   remain isolated from authors and workers.
4. Configure every replica identically. For example, with primary acme
   and one secondary, use the following environment.

```sh
export TESSORA_SCHEDULER_TENANTS=beta
export TESSORA_SCHEDULER_FAIR='16,32,acme:1:8,beta:3:16'
export TESSORA_SCHEDULER_DISTRIBUTED=1
```

   The grant ceiling is 16/s across the cell, 8/s for acme and 16/s
   for beta. Weight 1 versus 3 applies when both have eligible work.
   The subject pressure threshold is 32 observed pending messages.
   The broker check and publish are separate operations. The broker
   enforces its own hard limit. Neither check caps API admissions.

5. Start one scheduler and check the pin, slot mapping and probes before
   adding peers. The first successful insert pins either local mode or
   the distributed configuration. An unset flag selects local mode.
   A nonempty value other than 1 fails startup. Missing distributed
   storage, changing the tenant order, changing the raw policy string
   or silently reverting to local mode is rejected. Legacy databases
   without the table support only the old local mode. Never use a
   missing table to downgrade a live cohort.

For a deliberate configuration change or rollback, first quiesce ingress,
stop and fence every dispatcher, check broker and outbox evidence, retain
the pin and counters, and allow all leases and rate windows to expire.
Only then can a trusted administrator clear the singleton under exclusive
maintenance and initialize a new cohort. Use the same procedure for an
existing local pin. Never clear the gate to resolve a transient outage.
A configuration change starts a new accounting window.

## Runtime and recovery

Each process uses a fresh boot identifier. Before taking work, a lane
claims a three-second lease in its slot. The claim and grant check
database time after locking the row. A takeover advances the epoch.
The weighted choice uses the same virtual start tags and sorted tenant
tie break as the process-local gate. Contenders publish short-lived demand
only for eligible work. Cancelled waits clear demand on a best-effort
basis. A lost waiter expires within 100 ms of its last demand update.
Both rate clocks, the tag and the grant counter commit together. Spacing
rounds up to whole microseconds. A late process must still own its
five-second outbox lease before publishing. A broker or database failure
triggers best-effort slot surrender. No coordinator lock spans broker I/O.

A replacement may have to wait for an old outbox lease. Rebuild may
republish a queued unclaimed delivery using its original message ID.
Reconcile grants, outbox rows, broker delivery, attempts and completed
roots separately. Existing claim and result deduplication still applies.
A scheduler pause cannot recall a publish already in flight.

The metadata pool reserves up to four connections per process, independent
of the primary work pool. A lock wait is limited to 200 ms, a statement
to one second and an idle transaction to 1.5 seconds. A failed coordinator,
revoked primary login or lost writable database can stop all grants.
Do not substitute local quotas. Restore the authority, validate the binding
and clock, then examine pending work. The row is a serialization point.
Clock jumps, stale database restores, network partitions, throughput at
64 tenants and independent site failover have no acceptance claim here.

## Observe

Continue to scrape [existing metrics](fairness-0.45.0.md). Deployment
slot 0 is the primary. Other positions follow the configured order.
Database accounting uses **sorted** names internally. Keep the mapping
with the deployment. Do not publish tenant names as metric labels.

| Metric | Meaning |
| --- | --- |
| tessora_scheduler_standby | This process last observed another dispatch owner for the slot. Check health before interpreting the sample. |
| tessora_scheduler_slot_ready | Turn and scope probe within 15 seconds with no detected starvation. A healthy standby can take over. |
| tessora_scheduler_healthy_slots | Number of ready slots in this scrape. Compare with the configured count. |
| tessora_scheduler_ready | At least one ready slot in this process. This does not certify every tenant. |

HTTP `/ready` continues to check the primary database and broker. In
distributed mode it also requires recent primary scheduling and sampling.
An isolated secondary fault does not withdraw the primary. Keep workers
able to drain an already published backlog during starvation. For a
stalled tenant check its own slot on every replica, its broker and oldest
queued age. No standby can establish the active owner's health.

## Reproduce

Use the [local service prerequisites](pilot-0.44.0.md).

```sh
GOPROXY=off go test -race -count=1 -run 'Choose048|Health048|Health045|Gate045|DispatchPolicy045' ./internal/transport ./cmd/server
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -v -run '^Test(DistributedHost048|DistributedProcess048|DistributedFailures048|SchedulerHost|Weighted045|Pressure045)$'
```

Require explicit PASS lines. The three-process exercise uses the actual
server scheduling function inside test binaries on one machine. It
splits ownership, adds a standby, kills an owner and checks committed
clock intervals, weighted choice and epoch takeover. Five more primary
workflows enter after the crash and restart, bringing the two totals to
30 and 25. A sequence outside transaction rollback records violations. The
consumer uses real JetStream messages and calls Claim and Apply in
the harness, including duplicate results. It does not exercise an
independent production worker fleet. See [the backlog](../backlog.md)
for measurements and the distinction between local and hosted checks.
