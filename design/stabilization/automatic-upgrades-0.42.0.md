# Automatic workflow upgrades 0.42.0

## Deploy

Follow the [0.41 procedures](upgrade-0.41.0.md) for coordinated writer
replacement, scoped OIDC, workflow recovery and access to pinned readers.
Install 033, then 034 as the migration owner before reapplying
deploy/tenant-isolation.sql. For a separate identity owner grant migration
REFERENCES(tenant,ns,actor) on wf.member. Check binding and readiness for
each scope. Existing volumes need the migration explicitly. Keep older
schedulers and API writers offline while these jobs exist.

The server starts one upgrade loop per configured recovery lane. Additional
plain-engine tenants use their own login, pool and loop. Provision the
recovery API and compatible readers for each tenant separately. Pack-specific
plans require a matching host. An admin must account for pinned dependencies
and route new starts explicitly. No trigger or parent gets silently retargeted.

## Operate

Use the authenticated workflow recovery POST, same anchor, change ticket and
idempotency rules as 0.41. After planUpgrade, review release-wide issues,
inventory and dependencies. Use scanUpgrade for a manual preview if desired.
Authorize the immutable source and destination once with a fresh command key.

```json
{"action":"autoUpgrade","job":"<job>"}
```

The synchronous preview handles up to eight pending or blocked roots.
A small plan can enter draining in the same transaction. Otherwise the job
stays planned during background preflight. Admission stays open until drain
collects intervening roots under the release fence. A competing automatic
approval or manual drain for that source conflicts. Only one action can
own a job row per transaction. Other replicas skip it. Killing a replica
rolls its uncommitted batch back. A lost approval response is replayable
with the original actor, key and body.

The durable grant outlives the interactive session. The worker stores no
session secret. It locks and checks the operator's active role and membership
revision on every batch and keeps per-root separation of duties. An operator
cannot move their own work. Unsafe waits, unknown effects, live approvals and
active leases retain the original 0.41 restrictions. The scheduler never
resends an external operation. An individual lock timeout rolls back that
root and rotates it behind peers. A failed batch rolls back before recording
its failure. On connection loss the transaction rolls back entirely.

Use upgradeStatus with job and limit. Totals and paged item issues accompany
automatic.approvedAt, batches, moved, nextAt and reason. Batches count
background passes including preflight, failures and finish. Moved counts
automatic moves only. estimatedSeconds is elapsed time per move multiplied
by remaining ready roots. It is omitted while blocked, pending or paused.
Scan and advance decisions by the background worker use autoScan and
autoAdvance under the delegating operator. stepUpgrade records the scheduler
principal. Audit decisions together with job and tenant scope.

- During preflight use abortUpgrade to cancel. During drain pauseUpgrade
  preserves the fence and resumeUpgrade continues the job.
- waiting indicates retryable contention or checkpoints. batch_error needs
  investigation. Inspect per-root issues and scheduler logs without payloads.
  A repeated batch error or indefinite wait requires operator intervention.
- needs_operator pauses when only hard exclusions remain. operator_revoked
  stops scheduling even after the same account is reactivated. A different
  authorized operator can take over without reopening admission.

```json
{"action":"takeOverUpgrade","job":"<job>"}
```

An authorized operator can take over a live automatic job before or
after revocation. Check the job phase and the item issues first. A
planned job still reserves its source after revocation or takeover.
If preflight cannot reach drain, for example because no eligible roots
remain, abort the planned job to release the reservation. If a root
remains in an incident, not_waiting may retry indefinitely. Pause a
draining job before investigation. Use abortUpgrade before separate
same-release recovery when that recovery is blocked by the drain.

Takeover permanently switches this job to manual control and leaves its
phase unchanged. Resume if paused, then follow the manual scan, drain,
advance and finish sequence as applicable. No new automatic approval on
that job is allowed. abortUpgrade preserves committed moves and releases
the admission gate. Automatic finish requires every root migrated or
settled and leaves the gate closed until reopenUpgrade.

## Pacing and checks

Batches grow from one up to 32 after passes at or below 250 ms and shrink
above two seconds or on error. A step has a 30 second deadline. PostgreSQL
enforces a 10 ms minimum gap per job, with a shared wait/error delay of
100 ms doubling to 25.6 seconds. Independent polling adds jittered idle
and error delays up to 30 and 60 seconds. These settings bound polling and
batch sizes. They do not guarantee a production latency or throughput.

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestUpgrade042'
TESSORA_UPGRADE_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -timeout 22m -v -run '^TestUpgrade042Capacity$'
```

The scale fixture uses one case, distinct signal waits, a single tenant
and concurrent target starts. It measures local database operations.
The separate tests exercise two connection pools, an interrupted process,
two tenant loops, role changes, operator takeover and lock contention.
