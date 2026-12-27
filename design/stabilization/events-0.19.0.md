# Workflow events and recovery · 0.19.0

## ADR-009 · Preserve event identity through rule changes

Accepted for local integration. [ADR-008](triggers-0.18.0.md) continues to
define UTC scheduling, producer signatures and the legacy rule shape.
A rule keeps one event history across key changes and target updates.
Deduplication uses tenant, namespace, rule ID and event ID. A second
delivery with the same digest gets the original receipt. A conflicting
digest is quarantined. Only authenticated deliveries enter this history.

PostgreSQL serializes admission per tenant and namespace before taking
the cursor lock. Run creation, work, history, ancestry, receipt and
cursor updates commit together. Immutable decisions survive restarts.
The event ledger stores digests and references. Normal workflow inputs
still live with runs. Producers must archive original events for replay.
Keep IDs opaque and free of personal data. Keep receipts for the lifetime
of a rule ID. Deleting old rows would reopen deduplication and can
retrigger historical completions. There is no automatic purge in this version.

## Install and rotate

1. Quiesce producers, let old consumers drain and stop old trigger hosts.
   Do not mix 0.18 writers with 0.19. Apply [024](../../migrations/024_trigger_events.sql)
   after 023 and refresh [login isolation](../../deploy/tenant-isolation.sql)
   as the database owner. Existing volumes require this step. Verify
   CheckBinding before restarting server and control. Back up database,
   profiles and key references together before migration.
2. Load the unchanged legacy profiles once to adopt their original
   cursor pins as version zero. No key, ID or quota change belongs in that
   step. New rules can begin at version 1. Set TESSORA_TRIGGERS_FILE to a
   trusted JSON array. Use one to 64 rules. Keep the default quota of 256
   active triggered roots per scope, or set the same quota (1–4096) on
   every rule at first installation. A different capacity needs a planned
   administrative migration. Children use the engine's separate tree budget.
3. For each change, read the current definition digest via status, set
   previous to that value and increase version by one. Keep ID, kind,
   source, from, seconds and cron unchanged. To roll back a target, publish
   a higher revision pointing at the old supported target. Keep the old
   release reader for runs in progress. SQL rule changes in one host
   profile commit together. NATS streams created during setup may remain
   if SQL validation fails. Removing a rule from one profile does not
   disable other hosts. An administrator can set enabled=false on its
   scoped wf.trigger_cursor row. Restarts preserve the flag.
4. Rotate the 32-byte key file and configuration together. Bind the SDK
   address to the version once via address.Versioned(2) before Encode or
   Request. Subject and path remain stable. A nonempty JetStream stream
   prevents rotation. Freeze producers through cutover because the stream
   check and PostgreSQL commit cannot be atomic across services. A late
   invalid signature is quarantined by stream sequence and body digest
   before termination. Re-sign retained originals using the current
   version. Never trust a rejected wire message as a replay command.

Example profile with placeholder release IDs

```json
[
  {"id":"intake","kind":"webhook","version":1,"release":"FIRST","limit":8,
   "match":{"meta.accepted":true},"map":{"text":"data.message"}},
  {"id":"follow","kind":"completion","version":1,"release":"SECOND","limit":4,
   "source":"FIRST","from":"2026-12-27T00:00:00Z","batch":5,"input":{},
   "chained":true,"map":{"text":"text"}}
]
```

Match requires all paths to equal a string, number or boolean. Use up to
32 tests and 32 output fields. Paths traverse up to eight named object
fields. Map assigns destination fields from source paths. External input
is passed through when map is empty. A completion reads the upstream
Summary and overlays mapped fields onto static input. Unmatched events
are permanently filtered. Missing mapped fields or invalid start inputs
become dead letters. No expressions, shell evaluation or domain-specific
transformations run in the engine.

Completion starts from successful manual roots. Opt in with chained to
include tracked triggered roots. The host excludes all children and
pre-024 triggered runs, repeated release IDs and paths exceeding eight
releases including the target. A cycle exclusion has no firing receipt.
Versioned workflow=true enables pinned calls and maps. The host checks
the dependency tree at install and start. Custom joins, compensation,
restart directives, agents, external effects and approval actions that
start outside work remain excluded. Use Domain Packs for domain rules.

## Issuing a case grant

Use workflow=true and case=true on a signed external rule targeting an
extended workflow. Human and signal waits require this option. Include
address.CaseRef(owner, caseID) as the event input caseRef. It binds
the intended owner and case without conferring permission. Omit caseId
and revision from sender input. The active owner must authorize the exact
event through a scoped session. The grant is valid through its recorded
session expiry, subject to current membership and case revision. Signing
out alone does not revoke an existing grant. Re-grant with a current session
on expiry. Use a new grant when the rule changes. The host supplies the
case ID and revision from locked records. A grant cannot decide a human
task. Existing signal and decision authorization still applies.

## Control API

POST /trigger-control/v1/{id} with Authorization Bearer and a local
session token for this scope. Use a trusted TLS gateway. Control does
not accept ambient cookies or sender signatures. Examples

```json
{"action":"status","version":1}
```

```json
{"action":"grant","version":1,"caseId":"CASE","revision":1,
 "event":{"id":"EVENT","input":{"caseRef":"REF","text":"sample"}}}
```

```json
{"action":"replay","version":2,"event":{"id":"EVENT","input":{"text":"original"}}}
```

Only workflow-operator can read status or replay. Status reports current
definition, enablement, active roots, capacity, cursor and overdue state,
filtered count, unresolved dead count and up to 50 oldest references.
Completion adds eligible pending count. JetStream adds pending, unacked
and wireRejected. HTTP senders own their backlog. Counters are operational
samples and can change during a request.

For external dead letters supply the original full event. For completion
send only the upstream run ID in event.id. The host reloads the committed
summary and checks the digest and ancestry. Clock replay requires the
original slot ID and unchanged input. Replay needs an exact DEAD decision
and current authorization. It cannot create a new delivery, reinterpret
a filtered event or advance a clock. Grant after early arrival requires
operator replay. A successful replay records replay_actor and preserves
the dead decision for audit. Repeating it returns the receipt.

Ingress returns 200 with a receipt, 204 for a filter, 401 for a bad MAC,
409 for a conflicting ID, 422 for rejected input and 429 for capacity.
Retry 429 and transient 503 responses with the original identity. Broker
consumers acknowledge accepted and filtered messages after commit.
Invalid wire data is kept separate from authenticated dead letters.

## Tenant routing

The primary host keeps its original paths and /server/trigger-ID key
files. In plain-engine multi-tenant mode, each allowlisted secondary
uses TESSORA_TRIGGERS_FILE_NAME (replace NAME with its exact lower-case
tenant name), /server/scheduler_NAME.trigger-ID and a private database
login and broker connection. Prefix both HTTP paths with /tenants/NAME.
The URL selects a mounted handler only. The MAC and session are checked
against that handler's scope. Provision scoped sessions separately.
JetStream requires permissions to provision and inspect its dedicated
stream and durable consumer. A failed secondary profile is logged and
leaves scheduling running. Reload by restarting that lane or server.
Primary readiness does not prove readiness of a secondary ingress.

See the [evidence log](../backlog.md) for commands, measured coverage
and remaining deployment work.
