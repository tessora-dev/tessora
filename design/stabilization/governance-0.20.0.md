# Workflow runtime governance · 0.20.0

## ADR-010 · Keep event identity stable through operational changes

Accepted for local integration. This extends [ADR-009](events-0.19.0.md).
The engine owns admission, scheduling, evidence and recovery. A Domain
Pack supplies application rules. Producers own their original events.
This change covers triggered roots. Child budgets, manual starts,
worker leases and external effects retain their own controls.

### Upgrade a cell

1. Back up the database, trusted rules, secret references and the history
   of key fingerprints together. Stop producers, drain broker deliveries,
   then stop every old trigger writer. Keep old release readers available
   for existing runs using the new host. A 0.19 writer can ignore quota
   changes, accept a retired key or fail to read an archived receipt.
   Never mix writers or roll back to one after enabling governance.
2. Apply [025](../../migrations/025_trigger_governance.sql) once after 024
   with the table owner. Refresh [login isolation](../../deploy/tenant-isolation.sql)
   and check each login binding before starting the new hosts. Compose
   initialization only installs these on new volumes. Keep PostgreSQL
   transactions at READ COMMITTED. Admission and installation reject
   stale snapshot modes because a waiting transaction must see the
   previous holder's changes after acquiring the scope lock.
3. Load the current unchanged profile and key once on the upgraded
   host. Its immutable definition pin authenticates the initial key
   fingerprint recorded as generation zero. Preserve the bootstrap
   quota in every profile. Start producers only after checking readiness
   and the control status for each scope.
4. Before adding any new key, backfill any missing earlier generation
   zero records. 024 stored only the definition digest. For each earlier
   external revision, use the original typed rule and its independently
   retained lowercase SHA-256 fingerprint of the 32 raw key bytes. Never
   supply key bytes to the history tool. If the evidence is unavailable,
   keep the current key and recover the records before rotating.

An example history record using a synthetic fingerprint follows.

```json
{"tenant":"acme","namespace":"lab","reference":"OPS-25",
 "fingerprint":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
 "rule":{"id":"prior","kind":"webhook","version":1,"limit":1,"release":"archived_private"}}
```

Generate a scoped psql plan offline, review it, then apply the unmodified
plan using the approved non-superuser login for that cell. Use the
normal protected connection configuration. Keep the plan under the same
change control as the original rules.

```sh
set -eu
umask 077
plan=$(mktemp ./historical-rule.XXXXXX)
go run ./deploy/trigger-history < historical-rule.json > "$plan"
test -s "$plan"
mv "$plan" "$plan.psql"
printf 'Review %s before applying it\n' "$plan.psql"
```

In the same shell, after review, run the following command. Require
exit zero and either `recorded` or `already recorded` in the output.
An empty file provides no proof of registration.

```sh
psql -X -f "$plan.psql"
```

The tool recomputes the original definition pin. The transaction checks
it against the retained version in the selected scope, requires a newer
revision, and records only the missing historical anchor. An exact repeat
returns `already recorded`. A mismatched digest, wrong scope or conflicting
anchor stops before commit. The pin comparison belongs
to the tool and its reviewed plan. SQL administrators and bound runtime
logins are trusted. A runtime login has direct INSERT in its own scope.
Never expose that credential to workers or event producers. A ticket
identifies a change record and does not prove its external approval.

### Operator commands

Use the existing bearer session of a `workflow-operator` at
`POST /trigger-control/v1/{rule}`. Secondary lanes use their configured
tenant prefix. Send one JSON object per request. The authenticated
session and mounted rule select identity, tenant and namespace.
Keep credentials and signing keys out of JSON. Use the current rule
`version` in every request, including zero for a legacy definition.

| Action | Example body |
|---|---|
| Inspect | `{"action":"status","version":1}` |
| Change shared root quota | `{"action":"quota","version":1,"expected":0,"capacity":128,"reference":"OPS-25"}` |
| Begin overlap | `{"action":"stageKey","version":1,"expected":0,"fingerprint":"<new SHA-256>","reference":"OPS-26"}` |
| Mark producer cutover | `{"action":"cutoverKey","version":1,"expected":1,"fingerprint":"<new SHA-256>","reference":"OPS-26"}` |
| Retire the previous key | `{"action":"retireKey","version":1,"expected":2,"fingerprint":"<new SHA-256>","reference":"OPS-26"}` |
| Archive up to 100 closed receipts | `{"action":"archive","version":1,"batch":100,"before":"2026-12-01T00:00:00Z","reference":"OPS-27"}` |

`expected` matches `quotaGeneration` for the scope or `keys.generation`
for the rule revision. It is independent of the definition version.
A stale value returns 409 even after the value changes back. After any
lost response, read status and compare the generation and decision before
retrying. Each successful change stores the actor, ticket and database
time. Inspect `scopeActive`, `active`, `quota`, `limit`, `archived` and
the key phase. Broker status includes `pending` and `unacked`.

### Admission and backpressure

The scope lock serializes admission, rule installation and mutations.
The override accepts 1–4096 active triggered roots per tenant and
namespace. Rule limits still apply. A reduction below current occupancy
lets admitted work finish and prevents new starts until capacity returns.
Running, waiting, pausing, paused and compensating roots occupy slots.
An incident cannot resume as an active root in this profile and remains
in the hot ledger. A duplicate with the original digest returns its
initial receipt even when capacity is full. A changed digest returns 409.

Each mounted HTTP scope shares 16 in-flight slots across webhook and custom
rules. Excess requests get 429 with Retry-After before body processing or
database use, even for retries. Retry the same event ID and input. Control
calls use a separate route. The database quota is shared across replicas.
The HTTP limit is local per mount. JetStream uses explicit ACKs and up to
32 outstanding deliveries per durable. A slow broker probe under the
scope lock can delay admission in that scope.

### Same-version key rotation with continuous producers

1. Provision the new 32-byte secret at
   `/server/trigger-{id}.{fingerprint}` on **every** replica. Limit access
   to the host identity. Verify distribution before staging. The probe
   checks only its own host. Keep all still-authorized material available
   through retirement. The initial key uses `/server/trigger-{id}`.
2. Stage the new fingerprint. Both current and previous MACs work during
   overlap and draining. Reuse the original event ID and input on retries.
   A missing candidate on a replica returns 503 or defers broker delivery
   if no available key verifies. A host starting with missing required
   material fails closed.
3. Switch all producers to the new key. Confirm old publishers and their
   retries have drained. For HTTP, wait for old requests to finish.
   Cutover records the dedicated stream's last sequence for JetStream.
   New-key publishers may continue. The durable ACK floor must reach
   this barrier before retirement. Do not reset the consumer or stream.
4. Retire the old key. SQL checks the accepted fingerprint again under
   lock. A stale verification cannot start a run. Remove retired files
   and recycle hosts to clear any cached initial secret. Keep the current
   fingerprint-named file for restart. Never reintroduce a retired key.

HTTP has no broker watermark. The operator verifies producer cutover.
The barrier cannot protect old messages published after cutover. Retain
originals to re-sign and retry any late event. A rule version change still
requires quiescing all producers and hosts through the profile update.
The SDK signs the version while preserving the path and subject. Use
the current secret in the base file for the next version. Broker rules
and rules with prior online rotations must carry that key across the
version boundary. Legacy offline webhook changes accept only a fresh
replacement or the current key.

### Receipt lifecycle and fault boundaries

Archive a bounded batch of 1–500 rows fired strictly before the earlier
of the given timestamp and database time. Eligible roots are completed,
rejected, failed or cancelled. Each archived receipt moves to a separate
table in the same database transaction. The hot row keeps the permanent
identity, digest, original run, version, ancestry and replay attribution.
Repeat until `archived` in the action response is zero. Status reports
the cumulative count. Back up both tables together. This is logical
archival within PostgreSQL. It does not delete event identities or cap
total database size.

[Acceptance evidence](../backlog.md) records the measured duration,
commit and commands. The sustained fixture uses a shared ephemeral
PostgreSQL instance, loopback JetStream, in-process signed HTTP requests,
synthetic tenants and test workers. Each cycle launches ten roots,
including parallel joins, windowed maps waiting on children and rejected
calls with compensation. The clock runs in real time with a three-second
target cadence. Cycle latency excludes the pacing sleep and includes
injected failure recovery. The 30-minute check requires at least 540
cycles, p99 at most five seconds and empty work and result consumers.
The result fixture uses a three-second ACK wait. The separate trigger
crash test uses the normal 30-second wait. These checks measure recovery
and consistency at a controlled rate. Peak throughput, production
network behavior and physical failover require separate validation.
