# Planned workflow handoff 0.22.0

## ADR-012 · Bind one sealed workflow database to one destination

Accepted for local integration. This replaces the handoff procedure of
[ADR-011](distributed-0.21.0.md) after migration 027. It leaves the public
workflow, event and HTTP contracts unchanged. The new seal uses
`tessora/pure/v2` and requires a separately provisioned witness database.

### Trust and availability

This procedure moves one offline database on one writable PostgreSQL
cluster. The source, every destination and the fixed `tessora_witness`
database must be on the same primary. A live process ID and random
application name bind the recovery connections to that server. The
witness has its own scope UUID and survives a workflow dump and restore.
It records one permanent winner per source digest.

Trust the cluster administrator, the recovery operator, the external
inventory custodian and the purity of registered workers. Treat access
to the recovery login as authority to recover the cell. Never distribute
it to runtime workers. Freeze directory, ACL, object, pack, producer and
broker changes. Keep all traffic off both databases during transfer.
Use READ COMMITTED and synchronous_commit=on. Keep every old writer
stopped, including clients that can write directly to PostgreSQL.

A started destination checks its local seal, matching activation, target
row, database name and OID when admitting work. The witness participates
in sealing and activation only. Both a seal and the existing regional recovery fence
remove the host from normal readiness. Give authorized operators a
separate maintenance path during regional containment. Independently protect its backups and
never rewind, replace or clone this authority. Whole-cluster PITR, a
writable cluster clone, promotion of a lagging primary, administrator
tampering and partition failover are outside this guarantee. If any is
suspected, isolate all writers and reconcile against independent records.
Never activate by elapsed time, deleting a seal or clearing a reservation.

### Install and preflight

1. Stop old binaries before 027. Apply the migration as owner, then
   refresh [login isolation](../../deploy/tenant-isolation.sql) and verify
   the bindings. Existing Compose volumes need this explicitly. A 026
   database with an existing seal or activation cannot be upgraded in
   place. Leave it on its original version and isolated pending a
   separately reviewed conversion. Do not erase its journal.
2. Use a dedicated, non-superuser, non-BYPASSRLS `recovery` login in
   `tessora_runtime`. Bind it and every runtime login to the same tenant
   and namespace. Independently verify the complete database has no
   dormant scopes. As the deployment owner, provision the witness once
   with a single scope per cluster. Use protected PostgreSQL connection
   settings for these commands.

   ```sh
   createdb -T template0 tessora_witness
   psql -X -d tessora_witness -v tenant="$TENANT" -v ns="$NS" -f deploy/recovery-witness.sql
   ```

3. Verify the source and current authorization. Stop producers and drain
   ordinary work sufficiently to admit pending events. Stop schedulers,
   workers and API hosts. Keep the original JetStream readable and the
   evidence objects immutable. Ensure that the target can reconstruct
   the same versions of all required readers and retained object bytes.
   Verify the application configuration separately. A seal hashes the
   listed workflow ledgers, including case, identity, trigger, history,
   compensation and pack state. It cannot authenticate DDL, binaries,
   administrative actions or producer receipts independently.

### Producer evidence and replay

Journal each SDK `trigger.Event.Receipt()` at its acknowledged stream
sequence. The digest covers the canonical event ID and input. Retain
the stream creation timestamp and resolve ambiguous publishes with the
producer before sealing. Keep repeated deliveries in their original
sequence slots. Provide `TESSORA_CHECKPOINT_INVENTORY` as a protected
JSON file containing an array of `store.EventCut`. For example, the
shape for a single JetStream rule is

```json
[
  {
    "Rule": {"id":"ingress","version":1,"kind":"jetstream","release":"RELEASE_ID","limit":8,"input":null},
    "Created":"2026-12-01T12:00:00Z",
    "Events":[{"ID":"event-1","Digest":"REPLACE_WITH_CANONICAL_EVENT_SHA256"}]
  }
]
```

Use the actual pinned rule, creation instant and one entry per PubAck
from sequence 1 through LastSeq. The CLI accepts at most 4 MiB, 64 cuts
and 10,000 sequence entries in total. Larger histories need a separate
transfer procedure. Never truncate a ledger to fit. For completion
rules include the exact installed Rule with its Source, From and mapping,
and omit Created and Events. Their pending input is durable SQL state.
Restart the same rules on the winner to continue completion chains.
Schedules, canonical webhook and custom sources use their SQL records.
Their producers must independently confirm the stop.

For JetStream, supply the existing protected `TESSORA_CHECKPOINT_NATS`
connection and absolute `TESSORA_CHECKPOINT_KEYS` directory containing
`trigger-<id>.<current-sha256>` with the current 32 raw bytes. No keys
belong in the inventory. The tool samples the stream and durable before
and after inspection. With publishers paused, it reads the retained
suffix above the acknowledgment floor, checks each signature at broker
storage time, and applies normal admission under the source seal lock.
It leaves the source broker untouched. Both directions of the SQL and
inventory comparison must match on distinct event IDs and digests.
The ledger includes archived firings, dead or filtered decisions and
conflicts with their original disposition. A missing broker frame needs
a matching SQL record. Malformed wire quarantine, missing proof, an
unknown rule or a changed stream blocks sealing. Event IDs remain stable
on the destination. Replaying a duplicate returns the same disposition.

If capacity is exhausted, the entire attempted seal rolls back. Confirm
there is no seal, keep producers stopped and use the original consumers
to drain work. Stop them again, recapture the frozen cut and retry.
Rule upgrades already reject changed source identities, including a
different completion source or start time. Only a single current key
and the pinned version can authenticate the retained suffix. Resolve
older pending frames on the source before the handoff.

### Seal, transfer and activate

1. Supply `TESSORA_CHECKPOINT_DATABASE` for the source through a
   protected environment. For a managed developer bundle provide
   `TESSORA_CHECKPOINT_PACK`, `TESSORA_CHECKPOINT_PACK_SHA256` and
   `TESSORA_CHECKPOINT_EDITION` on both sides. For evidence objects
   supply `TESSORA_CHECKPOINT_S3`, `TESSORA_CHECKPOINT_ACCESS` and
   `TESSORA_CHECKPOINT_SECRET` for read-only TLS access to the existing
   evidence bucket. Native policy hosts must construct their approved
   reader and use `Store.PlannedCheckpoint`. The CLI loads developer
   bundles only. The native approval fixture uses this Go entry point.
2. Choose a fresh, unique epoch of at most 128 bytes.
   Run `go run ./cmd/checkpoint seal "$TENANT" "$NS" "$EPOCH"`.
   Retain the returned SHA-256 independently. On an uncertain outcome
   repeat the identical command. A committed seal freezes scoped writes,
   logins and readiness. A regional recovery fence remains one-way.
3. Securely transfer a complete `pg_dump -Fc` of the sealed workflow
   database, preserving ownership and grants. Restore with
   `pg_restore -e` to a fresh, differently named database created from
   template0. Exclude the witness from this operation. Verify runtime
   roles, object storage, pack pins and scope before exposing any port.
4. Change the protected database configuration to the destination and
   unset the inventory, source broker and key settings. Run
   `go run ./cmd/checkpoint resume "$TENANT" "$NS" "$EPOCH" "$DIGEST"`.
   The target first commits a fresh local UUID. It verifies the seal,
   prepares the workflow changes in a transaction, then reserves the
   digest in the witness against the database OID, name and UUID before
   the local activation commits. A losing copy rolls back. After a crash
   retry on that exact target. A lost success response returns the
   verified receipt with an already-active notice. The Go API returns
   `ErrAlreadyActive`. Loss of a reserved destination requires manual
   containment and independent recovery. This profile allows one handoff.
5. Only start the confirmed winner, with fresh work and trigger streams,
   matching definitions and newly authenticated sessions. Reconcile the
   externally retained ledger before resuming publishers. Keep all other
   copies isolated. Old leases are fenced. Requeued pure tasks retain
   their logical IDs and receive fresh dispatches. A pure task can execute
   again, so every worker must honor its declared effect contract.

The supported scope includes pure work, nested calls, parallel waits,
human decisions, windowed maps, compensation and retained incidents.
The procedure rejects agent turns, service executions, effect approvals,
effect series, external effect ledgers, referrals, managed trigger fleets,
case-bound broker rules, unsupported readers, unverified retained objects,
active final-attempt leases and pausing leases. Unknown external writes
remain isolated. Use the existing [provider review procedure](effects-0.14.0.md)
to reconcile with independent evidence. Never resubmit a write to infer
its outcome. A reconciled effect ledger still requires its own migration.

### Reproduction

Run from the repository root with disposable local PostgreSQL 16,
SeaweedFS and nats-server. The fixture uses synthetic identities and
credentials. Its post-reservation fault injects a transaction abort.

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

See the [acceptance record](../backlog.md) for observed results.
