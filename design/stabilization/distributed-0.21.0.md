# Distributed workflow execution · 0.21.0

## ADR-011 · Coordinate trigger versions and seal a pure workflow cell

Accepted for local integration. This extends [ADR-010](governance-0.20.0.md).
The engine owns execution and receipt identity. Application semantics and
provider reconciliation stay with the Domain Pack and its custodian.

### Database upgrade

Back up first. Stop all older writers, apply [026](../../migrations/026_distributed.sql)
after 025 as the schema owner and refresh [login isolation](../../deploy/tenant-isolation.sql)
including the registrar function. Verify login bindings, key history and
the current profile before enabling producers. Existing Compose volumes
need this upgrade explicitly. Do not mix pre-026 binaries, roll back a
writer or leave an old host with direct broker access. Older code cannot
enforce these fences.

### Change an external rule while serving traffic

Use the existing trusted `TESSORA_TRIGGERS_FILE` or its tenant override.
The original array remains the bootstrap format. Once the current rule is
installed, use a separate fleet profile for each replica. Each object
profile owns only the listed external rules. Keep timers, case-bound rules
and completion sources on their original hosts. The fleet and the original
array cannot be combined on one mount. The following is a template.

```json
{
  "Replica": "east",
  "Fleets": [{
    "Current": {"id":"build","kind":"webhook","version":1,"release":"OLD","limit":8,"input":null},
    "Next": {"id":"build","kind":"webhook","version":2,"previous":"CURRENT_DEFINITION_SHA256","release":"NEW","limit":8,"input":null},
    "CurrentKey":"ACTIVE_MAC_KEY_SHA256",
    "NextKey":"NEXT_MAC_KEY_SHA256",
    "Replicas":["east","west"],
    "Producers":{"source":"SOURCE_ED25519_PUBLIC_KEY_HEX"}
  }]
}
```

Use the control status definition pin. Copy the complete current definition.
Keep the original scope, rule ID, kind and bootstrap capacity. Advance the
version by one. Supply both 32-byte keys as protected files named
`/server/trigger-ID.SHA256`. Use the current active fingerprint even after
an earlier same-version rotation. Finish that rotation before enrolling.
The installed anchor remains part of the old definition. After enrollment, same-version key commands are denied. The successor can
retain the active key or use a fresh one. Keep identical roster order and
profile values except for Replica. A trusted deployment assigns one name
per process. Do not remove a missing member to make a rollout pass.

1. Start the replicas. The old profile serves until the last ready vote.
   Each member rereads local files every three seconds before renewing
   a 15-second database lease. The admission transaction checks the plan,
   replica, boot ID, lease and version. A returning process can renew
   after a database outage until a replacement takes its slot. A conflicting
   boot retries startup after lease expiry. Failed broker probes cannot
   roll back successful renewals. Retired workers must still have their
   broker credentials revoked by the deployment owner.
2. Read `GET /trigger-drain/v1/ID` through the private ingress. A pending
   plan returns 503. Step 1 accepts both versions. Each producer must
   verify Plan against its intended deployment, switch signing versions,
   permanently stop old publishes and account for every in-flight old
   response or PubAck. Resolve ambiguous deliveries using stable event IDs.
   Only then sign `trigger.DrainMessage(Plan, Challenge, producer)` with
   the producer's distinct Ed25519 key. POST JSON with `Producer` and
   `Signature` (hex) to the same path. Success returns 204. Never send
   private material. A signature is a source attestation. The engine cannot
   detect a dishonest producer or rotate broker ACLs for the operator.
3. Step 2 freezes the JetStream prefix after all proofs. Step 3 requires
   the durable acknowledgment floor to cover that prefix. New messages
   can continue. HTTP relies on the signed source drain and serialized
   admission. The old definition loses admission at retirement. Keep
   the two-definition profile on disk. The old secret may now be removed.
   For the next rollout use the retired plan's successor as Current.
   Never delete the stream or reset its durable during this procedure.
   Reconcile original events with their producers if broker storage is lost.

### One planned transfer of a pure cell

This is an **offline single-scope handoff**. It requires a dedicated
non-superuser, non-bypass login named `recovery` in `tessora_runtime`
bound to the same tenant and namespace as every other login in that
database. Keep the directory and bindings frozen. Never grant workers
database access. Keep old and new clients offline, drain inbound producers
and restrict network access until verification. Verify that the entire
database belongs to this scope, with no dormant tenant or external operation
history outside this database. Verify the original source, current
authorization and the latest backup independently. Appoint one destination
only. Multiple disconnected restores cannot prove uniqueness to each other.

1. Set `TESSORA_CHECKPOINT_DATABASE` via protected runtime configuration
   for the source. Run `go run ./cmd/checkpoint seal TENANT NS EPOCH`.
   Store the returned digest independently. The seal blocks scoped
   operations. Repeat the identical command to retrieve a lost response.
   The original regional recovery fence remains one-way.
2. Use trusted PostgreSQL tools to create a complete `pg_dump -Fc`
   of the sealed database and restore with `pg_restore -e` to a new,
   differently named database. Preserve ownership and verify role OIDs,
   grants and binding rules. The drill uses a new database on the same
   cluster. Protect the dump as sensitive data. Never expose copies.
3. Switch the protected configuration to the new database. Run
   `go run ./cmd/checkpoint resume TENANT NS EPOCH SHA256`. This checks
   scoped execution rows and hot and cold receipts, revokes old sessions
   and grants, fences incomplete leases and reconstructs eligible pure
   dispatches. Failure leaves the destination isolated. Inspect the
   append-only restore journal after an ambiguous activation response.
4. Start compatible hosts against a fresh isolated JetStream. Startup
   rebuilds dispatch eligibility. The ordinary scheduler resumes timers,
   children and queued compensations. Check the new cell and only then
   route traffic. Keep the source offline. Preserve archived receipts.

This profile rejects other mapped scopes, earlier activations, managed
trigger fleets, JetStream trigger sources (including idle ones), unversioned
legacy cursors, noncanonical external source pins, completion triggers,
agents, artifacts, effect ledgers, service runs and tasks outside the built-in pure echo/length pools. Active last-attempt and
pausing leases must settle before sealing. For cursors without a next
time the allowlist only accepts canonical webhook and custom identities.
A completion source also lacks a next time and is excluded. It does not authorize recovery
after an unplanned loss of committed rows or replay external writes.
Provider-backed scopes require their own inventory and reconciliation.
The digest covers the selected workflow and trigger ledgers, not a
signature over DDL, directory policy, executable files or broker storage.

### Reproduction

Run from the repository root with local Docker images and nats-server.
Tests use synthetic identities and isolated data.

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=target sh tests/integration.sh -race -v -run '^TestFleet'
TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^TestPureHandoff$'
TESSORA_DISTRIBUTED=1 TESSORA_LOAD=target sh tests/integration.sh -race -timeout 6m -v -run '^TestDistributedLoad$'
```

The process drill uses two tenants on a shared local PostgreSQL and
JetStream instance. Each has two real HTTP listeners, two scheduler
processes and two SDK worker processes after replacement. They are
test executables using library paths and development sessions. An
additional worker is killed after a committed claim. A full tenant
must see HTTP 429 while the peer completes. The one-minute window
excludes prefill and drain. The driver limits outstanding requests.
Both durable backlogs must clear and each admitted event must have a
single task, output and completion. See the [evidence log](../backlog.md)
for measured results and limitations.
