# Start workflows from schedules and events · 0.18.0

## ADR-008 · Persist trigger receipts in the start transaction

Accepted for local integration. A trusted scheduler binds a rule to an
immutable release in one tenant and namespace. Every delivery starts at
most one root for its rule ID and event ID. A row lock serializes starts
across scheduler replicas. In the same PostgreSQL transaction the host
checks the restore fence, active reader, pack permit, release retirement,
input and dependency admission, then persists the run, history, initial
work, firing receipt and any cursor advance. The normal relay delivers
the work. Broker acknowledgement follows commit. An application can still
see duplicate deliveries. Reuse the original event ID and input on retry.

The platform owns scheduling and admission. Device protocols, external
services and domain data transformations belong in external source
adapters. The new path accepts pure tasks, basic fork/join and end nodes,
including typed pure Domain Pack tasks. Calls, human and agent steps, waits,
custom joins, effect processing and case-linked input are excluded from
this entry profile. The normal Start API is unchanged.

## Installation

1. Apply [023](../../migrations/023_triggers.sql) after 022 with the migration
   role. Refresh [login isolation](../../deploy/tenant-isolation.sql) and
   check the scheduler binding before restarting server and control. This is
   required even with ingress disabled. Existing Compose volumes need the
   upgrade. Fresh volumes install 023 before login isolation and binding.
2. Publish the target and any completion source first. Use the returned
   release IDs. The lab server uses the primary scheduler scope acme/lab.
   Secondary scheduler lanes do not automatically get ingress.
3. Mount a trusted read-only JSON array of 1–64 rules, at most 1 MiB. Set
   TESSORA_TRIGGERS_FILE to its path on each server. An unset path leaves
   all triggers off. Use a separate, random 32-byte binary key for each
   external rule at /server/trigger-ID, replacing ID with the rule ID.
   Mount only that key on the matching producer. Never put it in JSON,
   source, process arguments, logs or a workflow input. Use authenticated
   TLS beyond loopback and grant broker publishers only their exact subject.
4. The first installation records a definition digest including a hash of
   the key. A mismatched ID fails startup. Validate configuration before
   rollout. Earlier rules can remain installed after a later rule fails.
   No new trigger loops start on that host until all rules validate.

Replace example IDs and choose the first UTC slot deliberately. A historic
start time requests all due slots, processed oldest first.

```json
[
  {"id":"hourly","kind":"cron","release":"TARGET","limit":3,"from":"2027-01-01T00:00:00Z","cron":"0 * * * *","batch":5,"input":{"text":"hourly"}},
  {"id":"poll","kind":"interval","release":"TARGET","limit":2,"from":"2027-01-01T00:00:00Z","seconds":60,"batch":10,"input":{"text":"poll"}},
  {"id":"after","kind":"completion","source":"SOURCE","release":"TARGET","limit":2,"from":"2027-01-01T00:00:00Z","batch":4,"input":{"text":"next"}},
  {"id":"hook","kind":"webhook","release":"TARGET","limit":4},
  {"id":"queue","kind":"jetstream","release":"TARGET","limit":4},
  {"id":"device","kind":"custom","release":"PACK_TARGET","limit":2}
]
```

Rule IDs are 1–64 lowercase letters, digits, underscores or hyphens.
Limit is 1–64 active roots per rule including paused work. This is not a
tenant quota. Batch is 1–64 per scheduler pass. A full batch yields for
25 ms. A busy schedule retries after 200 ms. A slow target can build an
unbounded backlog. No due slot is intentionally dropped. The cursor remains
unchanged on failure. Interval is fixed at 1–31536000 seconds. Cron fields
are numeric minute, hour, day of month, month, weekday (Sunday 0). Use
stars, lists, ranges and steps on stars or ranges. Keep either day field
as a plain star. All scheduled times use UTC whole seconds.

Completion rules scan committed successful roots of a different source
release with a RUN_COMPLETED history timestamp at or after the requested
lower bound. They use fixed input and the source run ID as the delivery ID.
They exclude all trigger-created runs and child runs, including successful
ones, to prevent automatic cycles. Historical successes are eligible.
This scan and the active count depend on retained database history.
Measure query costs against real retention volumes before large deployments.

## Producer protocol

Use [sdk/go/trigger](../../sdk/go/trigger/event.go) from a separate process.
Implement Source.Run with an emit callback, saving a source checkpoint only
after acceptance. The host loads no producer code. For a custom HTTP event
the callback can use the following pattern with a trusted origin and a
client configured with a timeout and redirects disabled.

```go
addr := trigger.Address{Tenant: "acme", Namespace: "lab", ID: "device", Kind: "custom"}
event := trigger.Event{ID: "reading-91", Input: map[string]any{"asset": "A", "defect": true}}
req, err := addr.Request(ctx, origin, event, key, time.Now())
if err != nil { return err }
resp, err := client.Do(req)
if err != nil { return err }
defer resp.Body.Close()
if resp.StatusCode != http.StatusOK { return fmt.Errorf("trigger status %d", resp.StatusCode) }
return nil
```

HTTP uses POST /triggers/v1/{id} outside legacy OpenAPI. The response is
the initial run receipt, including id, status and revision. A matching
retry returns that receipt even after the release retires. A different
input for an accepted ID is quarantined and returns 409. Reject missing or
invalid authentication (401), oversize bodies (413) and invalid workflow
input (422). On 429 honor Retry-After. On 503 check target status and
retry with the same ID and input and a fresh timestamp.

The SDK signs the exact compact JSON bytes of id and input. Event IDs
allow 1–128 ASCII letters, digits, dot, underscore, colon and hyphen.
Use portable JSON values that round-trip through Go encoding/json.
The body limit is 64 KiB. Tessora-Time is decimal Unix seconds.
Tessora-Signature is hex HMAC-SHA256 over subject, kind, timestamp and
body, joined by one LF between each pair. The subject is
trigger.v1.{tenant}.{namespace}.{id}. A timestamp within 300 seconds of
HTTP receipt or JetStream storage is required. Queue delay does not
invalidate stored deliveries. Never sign a user-selected scope or route.

For JetStream set Kind to jetstream and use Address.Encode. Copy both
returned headers to a NATS message on Address.Subject(). Require a PubAck.
Avoid broker message-ID suppression of conflicting deliveries. The host
creates a dedicated file-backed work queue per subject, 64 MiB, discard
new, explicit acknowledgements and durable consumer start. Authenticate
brokers and isolate producer permissions. Malformed messages are terminated
with sequence and digest diagnostics. Conflicting IDs are quarantined.
Transient errors and capacity pressure use delayed negative acknowledgement.
A disabled or retired rule can accumulate pending deliveries. A PubAck
only confirms broker storage. Inspect trigger_firing for workflow creation.

## Operation and rollback

Inspect wf.trigger_cursor and wf.trigger_firing with a scoped authorized
account. Check oldest next_at, consumer lag, pending deliveries and delayed
rule diagnostics. Disabled cursors stay disabled across host restarts.
An authorized database operator can pause a rule under its scoped policies.

```sql
UPDATE wf.trigger_cursor SET enabled=false
WHERE tenant='acme' AND ns='lab' AND id='poll';
```

Check exactly one row changed. Pause at the database before removing a
rule from all hosts. In-flight commits serialize on that row. Stop external
producers, reconcile accepted IDs and preserve queues and receipts. Re-enable
the same definition to resume. For a new key, release or schedule choose a
new ID and explicitly coordinate the cutoff. Deduplication does not cross
rule IDs. The scheduler cannot delete cursors, modify enabled or rewrite
firing receipts. No automatic receipt pruning is provided. To roll back
disable rules first, stop the new hosts and retain 023 and all evidence.
No public deployment, third-party callback, sustained throughput or physical
host failover is established by the local suite.
