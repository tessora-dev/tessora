# K05 / B03 · Coordinated traffic and workflow upgrades 0.43.0

## Installation

Use the [0.42 operator procedure](automatic-upgrades-0.42.0.md). Apply 035
as the migration owner after 034, reapply tenant isolation and check each
login. Replace all writers including schedulers and retirement tools together.
An older binary cannot protect the new routes. Existing database volumes
require an explicit migration. The API requires workflow recovery, OIDC
for operator commands and provisioned execution principals for starts.

## Route one pair of release trees

1. Publish children before parents. Publish a higher version of the root
   with the same name, namespace and compatible inputs. Each published
   call and Map must have the same node identity, kind and typed input and
   return contract on both sides. Every changed child must itself be a
   compatible higher version of the same pure workflow. Compensation pins
   must stay fixed. A shared child must have one unambiguous replacement
   across the full tree. Unchanged descendants are included. Publication
   and admission enforce the depth, visit, reader and child limits.
2. Choose a root anchor and use planUpgrade. The plan's issues concern
   the root only. Use the same operator endpoint, ticketed job and anchor
   for traffic. Use a distinct Idempotency-Key for each mutation. The
   first setTraffic validates both full dependency trees, reserves this
   source for the job and records immutable revision 1. Only the independent
   workflow operator can change traffic. No scheduler needs a login token.

```json
{"action":"setTraffic","job":"<job>","revision":0,"percent":0}
```

3. Submit routed starts to the endpoint below with an execution bearer
   token, JSON content type and Idempotency-Key. The body follows
   [startRouted v1](../../contracts/traffic-start.schema.json).
   Success returns 202 and the normal run receipt. A request cannot
   provide the tenant, actor, bucket or release. The deployment must
   provision the correct execution and recovery endpoints for each scope.

```http
POST /v1/namespaces/{namespace}/traffic/{job}/executions

{"businessKey":"batch-83","input":{"items":["first","second"]}}
```

4. Set a percentage from 0 through 100 using the last revision. A stale
   revision conflicts. A lost response can be retrieved with the same key
   and body. Read upgradeStatus with a limit for the latest traffic
   revision, percentage, dependency count and sourceStarts and
   destinationStarts for that revision. Counts include committed routed
   starts only. Explicit release starts and pinned triggers are unchanged.
   Changing percentages affects future routed admissions only.

```json
{"action":"setTraffic","job":"<job>","revision":1,"percent":25}
```

   A stable bucket is the first eight bytes of SHA-256 as an unsigned
   big-endian integer modulo 100 over the Go JSON array of tenant,
   namespace, job and business key. Buckets below percent use the target.
   This is a cohort rule, not a rate limit or a guarantee of exact counts.
   Clients control business keys. Do not use the bucket as authorization.
   Different idempotency keys can create multiple runs for one business.
   Replay with the same key returns the original receipt even after cutover.
   Changing the request under the same key conflicts, including switching
   between routed and explicit execution starts.

5. Before drain, roll back by setting 0 or promote to 100. Partial traffic
   prevents both manual drain and automatic delegation. At 100, scan and
   drain or use autoUpgrade. The 0.42 gate collects intervening old roots.
   Each batch verifies the dependency map. At a safe boundary a changed
   pin is permitted only on a future unvisited typed call or Map without
   case inheritance or compensation. The visited prefix, current Map
   window and active children retain their original pins. Let an ineligible
   tree finish on the original version and rescan. A change cannot move a
   live child or invalidate an existing receipt. Hard exclusions may
   require manual intervention. Migration never replays an external write.
6. Active routes block competing drain or retirement of releases they need.
   A finished route keeps serving the target. Once clients have moved,
   stopTraffic on the finished job releases the route while keeping old
   admission closed. Abort and reopen also disable routed admission and
   retain the existing 0.41 effects on the source gate. Fresh requests
   against disabled routes return 409. There is no automatic fallback
   to a different release if admission fails.

```json
{"action":"stopTraffic","job":"<job>"}
```

## Acceptance

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestTraffic043'
TESSORA_TRAFFIC_SCALE=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -timeout 12m -run '^TestTraffic043Scale$'
```

The scale fixture drives two independently scoped schedulers and mixes
single-item and multi-window trees, retries, concurrent destination
starts and migration. It checks tenant-specific assignments, retained
receipts and the successor for every routed source root. It measures
admission and migration on one database. End-to-end worker throughput,
independent deployments and operator rehearsal require separate evidence.
