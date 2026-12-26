# Workflow recovery and scheduling 0.11.0

This backend extension adds explicit retries for failed pure children, review
of the retained compensation stack and scoped scheduling. The extension is
off by default. The historical resolveIncident route remains unmounted.

## Upgrade an existing cell

1. Stop old scheduler, API and control writers. Take a recoverable backup.
   Apply migrations in order through `015_reliability.sql` using the table
   owner. The staging grants transfer both timers and children to the
   migration role. Compose initializes fresh volumes only. Allow a maintenance
   window for replacing the child primary key.
2. Check that old children have generation zero and all preexisting timers
   have restart_pending false. The retry table requires forced row security.
   The runtime role retains append-only child access.
3. Upgrade every reader and scheduler before accepting graphs that use the
   new option. Older schedulers ignore restart_pending and count old
   generations at barriers. Never mix them with restarted executions.
4. Provision a directory member with role `workflow-operator` in the target
   tenant and namespace, using the existing identity administrator. Maintain
   the issuer, subject and membership revision through the normal directory
   procedure. A workflow initiator cannot operate their own run. Only enable
   `TESSORA_WORKFLOW_RECOVERY=1` on a server with OIDC bound to its scheduler
   scope. The bundled server uses acme/lab. Enable this capability consistently
   for publishers and starters. The control staging cell has no operator API.
5. To suspend new recovery admissions, disable the flag. Existing pinned
   waits and deadlines continue. Keep a compatible operator endpoint until
   open reviews finish, or let the original deadlines fire. Re-enable the
   same reader to resume operator access. Keep the migration and history.
   Rolling a database back to 0.10 after creating generations would discard
   evidence. Restore a coordinated backup only under the recovery runbook.

## Opt in to selective restart

Publish a pure task workflow first. Substitute its 64-character release
digest into the root node.

```yaml
- id: first
  kind: map
  uses: "release:<digest>"
  deadline: 1h
  bind: {items: $input.items, limit: 32, window: 4, restarts: 2}
  edges: {ok: done}
```

A pinned call accepts `bind: {input: $input, restarts: 1}`. Omission retains
the previous behavior. The integer 1–3 limits replacements per ordinal.
Admission charges every generation against the tree and visit budgets.
Only sequential root calls or maps targeting a non-extended pure workflow
can opt in. Legacy aliases, branches, nested restart policies and application
side effects cannot use this mechanism.

After the current window settles, every failed child must have a final
TASK_FAILED incident and matching relational task, history and attempt
evidence of failure. A rejection, expired attempt, unknown outcome or
exhausted retry budget cannot qualify. A held barrier records
CHILD_RESTART_REQUIRED and retains the original deadline. Each command
replaces one selected ordinal with a fresh run ID, preserving input, release
and all earlier generations. Wait for the replacement to settle before
selecting another failed sibling. The barrier reads only the highest
generation for each ordinal. Completed siblings stay complete.

## Operator requests

Use `POST /v1/namespaces/{namespace}/registry/runs/{id}/recovery` with an
authenticated session and an Idempotency-Key. Cookie writes also need the
session CSRF token. The identifier must name a root workflow in that scope.
The [request schema](../../contracts/workflow-recovery.schema.json) limits
fields and reasons. No request supplies a user or a provider receipt.

```json
{"action":"status"}
```

Use the returned revision and one of the restartTargets. After an uncertain
response, repeat the exact command and key under the same identity to read
the stored receipt. Use a fresh key for a distinct action.

```json
{"action":"restart","revision":7,"target":"<failed child ID>","reason":"transient_failure","reference":"OPS-17"}
```

For an incident with retained cleanup work, obtain the top waiverTarget.
Reconcile the outcome outside the engine before authorizing a waiver.
A ticket reference is an audit pointer. The engine checks its format and
does not contact a ticket system or verify the ticket's contents.

```json
{"action":"waive","revision":9,"target":"<forward visit ID>","reason":"manual_reconciliation","reference":"OPS-42"}
```

Each waiver removes one top entry, appends COMPENSATION_WAIVED and leaves
the run in INCIDENT. It never dispatches a handler, changes a provider
ledger, asserts compensation succeeded or resumes business execution.
Query status again for the next entry. Audit history binds the authenticated
actor, target, reason, revision and ticket reference. Missing permission
returns 403, a missing scoped resource 404, invalid input 422 and conflicting
revision, evidence or reused key 409.

## Scheduler operation

A failed timer or expired lease rolls back. A separate scoped transaction
records the item, current run revision or task epoch and a delay of 1, 2,
4, 8, 16, 32 and then 60 seconds. A changed generation supersedes this
delay. The row contains no error payload. A database outage can also prevent
recording the delay. Check the returned sweep error. Rows remain available
for diagnosis. Monitor table size and scope any retention job to obsolete
items. The retry delay never changes a workflow deadline.

Single-scope dispatch remains the default. Embedders can pass explicit
`transport.Broker` bindings to `NewTenantScheduler`. Each rotation starts
at the next tenant and offers each tenant one bounded sweep and one
publication with separate two-second contexts. A slow tenant can still
delay the next turn. There is no throughput guarantee.

The loopback lab server also accepts a deployment-supplied comma-separated
list such as `TESSORA_SCHEDULER_TENANTS=north,south`. It keeps acme/lab
and adds one lab namespace per name, up to 63 extra names. This mode
requires the plain engine and a single-replica broker. Use only preconfigured
lab tenants. For each extra name provide a dedicated PostgreSQL login in
tessora_runtime and a NATS user, both named `scheduler_<name>`. Mount their
respective passwords at `/server/scheduler_<name>.db` and
`/server/scheduler_<name>.broker`. Restrict broker permissions to stream
information, scoped publication subjects and reply inboxes. Pre-provision
the consumers, workers, result processors and their authentication outside
this publisher. The lab provisioner creates only the default account.
An invalid secondary configuration can prevent the process from starting.
Each scheduler login uses the shared tessora_runtime grants. Row security
uses the trusted service's transaction-local scope. Separate login names
alone cannot isolate a compromised scheduler that changes that scope.
The application readiness check covers the primary scope. Monitor the
secondary connections and queue ages independently. Production credentials,
automatic tenant discovery and cross-region fairness are outside this lab.

## Verification record

The [0.11.0 backlog entry](../backlog.md#2026-12-27--b03--b04-t35-and-t38--0110-workflow-recovery-w51w56)
records test revisions, observed results, log digests and exclusions.

## Reproduce

Use an isolated checkout, a local PostgreSQL 16 Docker image, SeaweedFS
and nats-server. Run service tests serially so resource contention does
not distort the pacing measurements.

```sh
sh tests/upgrade_015.sh
sh tests/integration.sh -timeout 6m -v
TESSORA_LOAD=mixed TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 36m -v -run '^TestMixedSoak$'
```

The mixed test paces two tenants at one batch every three seconds. A batch
starts eight roots with unequal echo backlogs, two ordered maps and two
compensation chains. Each result is delivered twice through JetStream.
The test asserts alternating first turns, correct scope, terminal outcomes,
exact output counts and cleanup events. It periodically rebuilds eligible
outbox entries. The separate recovery tests cover corrupt claims, operator
requests and fresh scheduler processes. This exercise does not qualify
the T35 high-throughput target or physical host failover.
