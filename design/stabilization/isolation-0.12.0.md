# Tenant scheduling and recovery metadata in 0.12.0

This release changes the server and staging control processes. The workflow
wire format, worker API and task identifiers stay unchanged. Only the
deployment selects the schedule. An HTTP request cannot add tenants or
choose credentials.

## Upgrade an existing database

1. Back up the cell and stop old writers, readers and schedulers. Keep the
   recovery fence active as appropriate. Retain the 0.11 child generations.
2. Apply the normal migrations through 015, followed by
   [016](../../migrations/016_sweep_cleanup.sql) and
   [017](../../migrations/017_retry_policy.sql) in order. Apply 017 as
   the owner of `wf.sweep_retry` or an administrator with equivalent
   privileges. The staging migration role owns the table created by 015.
   Skip 016 if its index and grant are already present. 017 is safe to reapply, including
   on a development database with the combined 016 policy. Do not admit
   traffic between these steps.
3. As a trusted administrator that owns the workflow tables or has their
   owner privileges, apply [tenant-isolation.sql](../../deploy/tenant-isolation.sql)
   with `psql -X -v ON_ERROR_STOP=1`. It installs the binding registry and
   an additional restrictive policy on every workflow table. Rerun this
   script offline after adding tables or upgrading PostgreSQL. It refreshes
   the locally deparsed reference and preserves login assignments.
4. Enroll each existing runtime login in exactly one scope. Use
   [the lab assignment](../../deploy/local/tenant-binding.sql) or
   [the cell assignments](../../deploy/staging-binding.sql), with the
   cell's tenant and namespace as `-v tenant=` and `-v ns=`, for the
   corresponding fresh cell. Run only the matching file. Review existing
   rows before adding an assignment. Conflicting inserts abort. The
   migration job does not hold the registrar's authority.
5. Start all new services. Server and control fail startup and readiness
   checks on missing bindings, wrong login or scope, missing cleanup guards,
   and missing or changed login policies. Check service readiness and each
   configured scheduler slot separately. On failure keep the cell stopped
   and correct the mapping or refresh the policies. Never remove isolation
   to get a green probe. A binary rollback requires compatible readers and
   the same database restrictions.

A new Compose volume runs the scripts in order for `scheduler` in
`acme/lab`. Existing volumes require the explicit upgrade. The staging
drill installs the guard and the three `acme/staging` bindings after the
migration job. Kubernetes operators must arrange this administrative step
before deploying the application processes.

## Trust and scope

PostgreSQL uses the authenticated session login and role OID. The login must
match both transaction settings. Existing scoped row policies and explicitly
addressed package exports continue to apply. Changing the effective role
to `tessora_runtime` does not change the authenticated login. The guard
reference detects policy drift against owner-controlled DDL. The database
administrator, role and schema owners, and hosts holding credentials are
trusted. Keep dedicated cells separate. Restrict database CONNECT, network
access and role memberships so these logins cannot enter another cell,
assume privileged roles, create roles, bypass RLS or administer bindings.

For a second scheduler called `north`, provision the restricted login and
broker credentials through the deployment secret store. Run this assignment
as the trusted registry owner after creating the login.

```sql
INSERT INTO wf_security.binding(login,login_oid,tenant,ns)
VALUES ('scheduler_north','scheduler_north'::regrole,'north','lab');
```

Use one login per scheduler with only the required runtime membership.
To revoke access, stop the lane, disable the login, terminate its sessions
and remove its binding. Review retained work before retiring the role.
Do not recycle a tenant identifier. PostgreSQL snapshots and publications
already in flight require reconciliation. Revoking the binding cannot
recall a message already sent to a broker.

## Tenant failure isolation

The plain lab server supports `TESSORA_SCHEDULER_TENANTS=north,south`
with up to 63 additional tenants. It requires one namespace per tenant,
single-replica JetStream and no domain pack. The stock Compose stack
provisions only its primary tenant. For every extra tenant, supply
`/server/scheduler_<tenant>.db` and `/server/scheduler_<tenant>.broker`
as private credential files with no trailing newline. Configure a separate
JetStream account per tenant with no cross-account imports. Preconfigure
its streams, consumers, workers and result processor. For example, the
secondary echo-only publisher in the test has the following permissions.

```text
publish = ["$JS.API.STREAM.INFO.WORK", "cmd.v1.north.echo.pure"]
subscribe = ["_INBOX.scheduler_north.>"]
```

Grant only the additional subjects required by that tenant's work.
The host cannot audit broker account ownership or ACLs through a publisher
login. Validate permissions during provisioning. The primary still hosts
the API and results. Secondary workers and result consumers run separately.

After primary startup each tenant has an independent scheduling loop.
Each turn attempts one timer, one lease expiry and one dispatch. Sweep
and publish each have a two-second budget. A failed secondary startup
retries with a delay from one to 30 seconds. Three consecutive failed
probes reopen the secondary connections and reread credentials.
A successful rebuild runs once per secondary per host lifetime. Transient
reconnects preserve outbox marks. If a stream is lost, restore it under
the recovery procedure before restarting the scheduler. The embedded
`TenantScheduler.Round` still supports sequential rotations.

The primary database and broker remain startup dependencies. This setup
does not protect against a shared database outage, broker outage, host
failure or resource exhaustion. It makes no per-tenant throughput guarantee.

## Monitoring and cleanup

Use loopback `/metrics` in multi-tenant mode. Slot 0 is the primary. Slots
1 through 63 follow the configured list in order. Map slot numbers using
the deployment configuration. Tenant names, workflow IDs and errors
containing payloads are excluded. `/ready` covers the primary service.
Scraping metrics never opens a database connection.

| Metric suffix after `tessora_scheduler_` | Meaning |
|---|---|
| `up` | Successful turn and health sample in the last 15 seconds. A reported failure clears the success signal. |
| `errors_total` | Reported lane errors, including initialization failures. |
| `pending`, `oldest_seconds` | Count and oldest age of eligible queued echo and length tasks, including those already dispatched. Both are NaN while down. |
| `sample_timestamp_seconds` | Last successful scope, reader, broker and queue probe. Normal cadence is five seconds. |
| `pruned_total`, `cleanup_errors_total` | Removed retry rows and failed maintenance passes. |

Alert on a down slot, stale samples, increasing failures or persistent
backlog. Probe state may lag a revocation. PostgreSQL enforces the row
policies on each statement. A successful sample cannot certify worker
availability, publish permission or backend durability.

Each scheduler checks up to 64 retry records at startup and once a minute
with a two-second timeout. The cursor is local and disposable. SQL skips
locked rows and checks the generation and retry time at deletion.
A row must be older than 24 hours past its retry time and obsolete.
An unfired, uncancelled timer with the current parent revision and a running
task with the current lease epoch remain protected. Database time provides
an independent retention floor. Cleanup never deletes workflow evidence,
updates deadlines or retries a business operation.

## Reproduction

```sh
go vet ./...
go test -race -count=1 ./...
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 6m -v
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=mixed TESSORA_MIXED_DURATION=60s sh tests/integration.sh -race -timeout 4m -v -run '^TestMixedSoak$'
sh tests/load.sh full
```

The temporary filesystem option is for functional tests only. Full T35
requires a disk-backed database. T35 measures one bound echo tenant with
100 outstanding workflows, two dispatchers and two workers. The gate
checks 30 consecutive minute totals, aggregate throughput, p95 outbox
dispatch delay, unique accepted task successes, completed runs and drain.
It does not test provider effects. The separate mixed exercise uses the
embedded scheduler. See the [evidence record](../backlog.md) for measured
revisions and exclusions.
