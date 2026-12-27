# Workflow incident review 0.13.0

An operator can locate a stopped root, request a signed disposition and
ask a second operator to approve or reject it. The only final transition
is from `INCIDENT` to `FAILED`. The failure remains visible. Closing an
incident never resumes work, emits a success, generates a provider
receipt, or republishes an earlier task.

Review requires terminal descendants and task pools limited to the
pure `echo` and `length` catalog entries. Review eligibility is checked
during preparation, proposal and approval. A listed incident can still
require escalation.

Native service tasks and any execution tree containing an external
effect require their own provider-specific reconciliation. Continue to
use the [B04 process](../b04-effects.md) for the procurement example.
A human review cannot authorize a repeated payment. The historical
`resolveIncident` operation stays unmounted.

## Upgrade and enroll

1. Stop writers and take a recoverable backup. Apply migrations through
   [018](../../migrations/018_incident_review.sql) as the migration owner
   with ownership of `wf.history` and CREATE on `wf`. Existing runs need
   no rewrite. Run [tenant isolation](../../deploy/tenant-isolation.sql)
   again as the trusted deployment owner before restarting. Preserve all
   existing login assignments. See the [cell guide](isolation-0.12.0.md).
   Compose runs initializers only for fresh volumes. The migration job
   alone cannot administer scope bindings.
2. For an enrolled cell, provision two distinct active `workflow-operator`
   directory members, separate from the original run initiator. Use
   immutable identity mappings with one actor per person. The server
   cannot tell whether a person controls several accounts.
3. Obtain the lowercase 64-hex Ed25519 public key of an independent
   reconciliation authority through an authenticated channel. Keep
   its private key outside the cluster, separate from release signing,
   OIDC, workflow authoring and operator accounts. The service accepts
   no private key. The deployment owner registers a pin for this scope.
   Use bound arguments, for example in a trusted psql session with
   ON_ERROR_STOP and previously validated variables.

```sql
INSERT INTO wf.incident_policy(tenant, ns, public_key)
VALUES (:'tenant', :'ns', :'public_key');
```

4. Configure the lab server's existing scoped OIDC settings,
   `TESSORA_WORKFLOW_RECOVERY=1` and `TESSORA_RECONCILIATION_KEY` with the
   matching public hex. Restart all readers together. Check `/ready`.
   A missing or different key in an enrolled scope refuses startup.
   API calls also compare the key inside their transaction. A restrictive
   insert policy rejects the previous single-operator waiver in enrolled
   scopes, rolling back the run mutation even on an old reader. Do not
   run mixed versions. The staging control command has no human API.
5. An unenrolled cell with no key retains the [0.11 recovery
   contract](recovery-0.11.0.md), including single-operator waivers.
   Never remove a policy row to resolve an incident. For rotation, stop
   writers, replace the registered key and update all servers together.
   Reject outstanding proposals made under the old key and collect new
   statements. Preserve prior public keys for historical verification.
   Restore database, registry and key version together during recovery.

## Independent evidence

After checking the source record, the trusted evidence custodian retains
the exact bytes in the independent archive and records their SHA-256
under a unique ticket. The procedure below runs under the existing
trusted administrative channel with appropriate row access. Never give
those privileges to the service, operators or workers.

```sql
INSERT INTO wf.reconciliation_record
    (tenant, ns, reference, run_id, evidence_sha256)
VALUES (:'tenant', :'ns', :'reference', :'run', :'evidence_sha256');
```

The ticket is scoped to one root. It can support successive reviews for
that root, each with a different signed statement. To revoke the record,
set its `revoked_at` and retain the row. Corrections require a new ticket.
The runtime checks the registered digest and current validity at prepare,
proposal and approval, holding shared row locks through commit. It cannot
register evidence or change the pin. The external custodian must check
that the record is genuine, complete and applicable. The platform does
not query a live archive or authenticate a real provider in this path.

## Wire procedure

POST to `/v1/namespaces/{namespace}/registry/incidents` using the
[reviewIncidents v1 schema](../../contracts/workflow-incidents.schema.json).
Use a scoped OIDC session and an Idempotency-Key of 1 to 128 bytes.
Cookie requests require X-CSRF-Token. Operation bodies contain no actor,
tenant, provider receipt, destination state or replacement graph.

| Action | Required fields beyond action | Behavior |
|---|---|---|
| list | none | Up to 50 current roots ordered by ID. Use optional after from the preceding response. Refresh from the start to discover earlier IDs. |
| inspect | run | Original incident ID and code, run revision, state and remaining cleanup depth. A pending review includes its statement and proposal digest. |
| prepare | run, revision, reference, evidence, expires | Return a statement and its SHA-256. No change to the run. |
| propose | Same fields plus signature | Establish one pending review and advance the revision. |
| approve | run, revision, proposal | A second operator confirms the exact proposal at the new revision. |
| reject | run, revision, proposal | A second operator cancels the proposal and leaves the incident open. |

The reference follows the ticket pattern in the schema. Evidence is
lowercase hex. Expires is an exclusive UTC Unix second within 24 hours.
The authority checks the exact UTF-8 bytes of the returned `statement`
string after JSON decoding. Never reserialize the statement, append
a newline or sign the proposal digest instead. Sign with Ed25519 and
supply the 128 lowercase hex characters of the detached signature.
The key ID is SHA-256 over the ASCII hex public key string. Verify protocol
`tessora.workflow.incident.v1`, scope, pinned release, run, incident,
revision, actor, membership revision, deadline, evidence record, target
and action independently before authorizing. The snapshot and ledger
hashes are opaque change detectors, including child generations,
task attempts and output digests. Reviewers should compare the pending
statement to the signed one and the archived ticket.

With remaining cleanup work, the only action is `waive_top`. It removes
one item in reverse order, appends `COMPENSATION_WAIVED` and keeps the
incident open. It never records `COMPENSATION_COMPLETED`. A fresh review
is required to close as failed. `close_failed` appends
`INCIDENT_CLOSED_FAILED`. The original incident, attempts, child states
and unresolved outcomes stay in history. Child incidents may continue
to pin their own readers. Recovery does not change their outcomes.

A stale, expired or revoked proposal can be rejected if the proposal
event itself remains intact. Repair damaged evidence using the recovery
runbook before proposing again. A missing or damaged proposal event
requires escalation. Concurrent decisions serialize on the run lock.
Only an identical mutation with the same actor, run and key returns a
stored receipt after current access checks. Reusing a key for changed
content conflicts. Use a fresh key for each distinct mutation.

Successful calls return 200. Missing sessions return 401, authority or
signature failures 403, hidden objects 404, changed revisions, reused
keys and inconsistent evidence 409, and malformed commands 422.
The audit log stores authorization outcomes. History retains the signed
statement and operator attribution. Do not place personal or confidential
payloads in identifiers.

## Verification

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=target sh tests/integration.sh -race -v -timeout 150s -run '^TestIncident'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

The tests use disposable PostgreSQL with local identities and ephemeral
Ed25519 test keys. They provide no external attestation or deployment
authority. See the [engineering record](../backlog.md) for the measured
commit and remaining limits.
