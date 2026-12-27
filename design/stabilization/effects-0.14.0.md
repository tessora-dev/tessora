# External operations and supervised recovery 0.14.0

A completed workflow and an external receipt answer different questions.
Read the root for the workflow outcome and the effect series for the
provider outcome. A trusted host can attach one immutable series of 1–32
operations to a completed non-service root. The series also owns the
business key in its tenant and namespace. Another root cannot take over
that key. Graph authors, HTTP clients and workers have no submission API.
Procurement retains its [separate B04 ledger](../b04-effects.md).

## Install and bind

1. Stop writers and back up the cell. Apply migrations through
   [019](../../migrations/019_effect_series.sql) and
   [020](../../migrations/020_effect_approval.sql) with the migration owner
   that created 018. It needs REFERENCES on the scoped run key and CREATE
   on the workflow schema. 020 also handles the early combined 019. Approvals without an
   authenticated issuer and timestamp remain inactive. Have the authority
   review them again before granting access. Compose initialization only runs for fresh volumes.
2. Refresh [tenant isolation](../../deploy/tenant-isolation.sql) offline
   as the deployment owner. Bind every runtime login before starting the
   new server and control binaries. Readiness checks include the new tables,
   forced policies, three unique indexes and the revocation policy. They
   cannot certify every index definition or administrator privilege.
3. Follow the [0.13 enrollment guide](incidents-0.13.0.md) for scoped
   OIDC, workflow recovery and the independent reconciliation key. Enroll
   separate people as `workflow-operator` and `effect-reconciler`.
   Neither may be the root initiator or series creator. Keep the authority
   that signs statements separate from the evidence custodian.
4. Give the custodian a dedicated, unprivileged login outside the runtime
   group. Run the following once through a trusted administrator connection.
   The SQL binds a single scope, grants access to operation coordinates and
   permits registration and revocation of evidence in that scope, including
   workflow evidence. It grants no ability to submit operations or sign.

```sh
psql -X -v tenant="$TENANT" -v ns="$NS" -v custodian="$LOGIN" -f deploy/effect-custodian.sql
```

## Host contract

Register immutable versioned [providers](../../sdk/go/effect/provider.go)
in [EffectRuntime](../../internal/store/effect_series.go). Use a scoped,
dedicated service identity. The host is trusted code. Its authorization
callback must verify current approvals, pin the exact materials and lock
against cancellation. Never obtain the principal from user input.
The built-in ApprovedEffect checks an administrator-issued grant against
the database login, OID, scope, release, plan, run, revocation and expiry.
Keep provider mappings and material archives stable across restarts.

Call PrepareEffects with the ordered plan. EffectProgress reads the
cursor. AdvanceEffects takes its expected revision and advances at most
one operation. The event position is the cursor *after* the event.
Identify the operation that produced an event by its operation key.
The key covers scope, business identity, zero-based position and direction.
Retries of a command must retain the original revision.

- Prepare is read-only. A durable RESERVED event sets UNKNOWN_OUTCOME
  before Submit. The host checks authorization again before sending. A
  crash between reservation and transmission can leave an unknown with
  no provider record. Never assume a missing record means nonexecution.
- The provider must enforce durable idempotency, exclusive deadlines,
  unique receipt identifiers and bounded calls. Submit and read-only
  Lookup must agree on the exact request and final fact. The host gives
  each send and its lookup a shared budget of at most five seconds.
  I/O holds a scoped transaction and the provider must honor cancellation.
- CONFIRMED advances the plan. Only an authoritative final NOT_EXECUTED
  receipt permits reversal. Such a receipt precludes any later execution
  even before the deadline. A timeout, HTTP status or empty search cannot
  provide that guarantee. Providers lacking it must return unknown.
- Reversals run one at a time, newest confirmed step first, and carry the
  original receipt. Lost responses block the remaining stack. Successful
  completion yields SETTLED, STOPPED for a negative first step, or REVERSED
  after all required reversals. Expiration before sending, a missing undo
  or a refused reversal stops in CORRECTION_REQUIRED. Escalate for
  independent handling. This version cannot clear that state manually.

## Run the reservation example

Use an unmanaged disposable cell. Configure the trusted host with
`TESSORA_RESERVATION_DATABASE` through its secret manager, the bound
`TESSORA_TENANT` and `TESSORA_NAMESPACE`, and the pinned public
`TESSORA_RECONCILIATION_KEY`. Assign `TESSORA_RESERVATION_DIR` a
dedicated, private 0700 directory at a physical absolute path. Give the
lab server read access to the same fixture directory for lookup. Never
store credentials or customer data there. The fixture records synthetic
reservations on disk. It accepts reserve, refuse and reverse release.

For example, save the following as a test plan. Action fields are case
sensitive. Include Undo explicitly, using null for an irreversible step.

```json
[{"Forward":{"Provider":"reservation@1.0.0","Name":"reserve","Digest":"1111111111111111111111111111111111111111111111111111111111111111","Deadline":4102444800},"Undo":null}]
```

Compute the canonical plan digest with
`go run ./examples/reservation/cmd digest < plan.json`. The command
prints a JSON string. Independently verify the exact root, release digest,
plan, identity and expiry. Only the deployment authority can grant approval
through its scoped administrative session, using previously verified psql
variables. Use a stable service login distinct from the initiator.

```sql
INSERT INTO wf.effect_approval
 (tenant,ns,run_id,login,login_oid,release_digest,plan_digest,expires_at)
 SELECT :'tenant',:'ns',:'run',rolname,oid,:'release',:'plan',:'expires'
 FROM pg_roles WHERE rolname=:'service' AND rolcanlogin AND NOT rolsuper
 AND NOT rolbypassrls;
```

```sh
go run ./examples/reservation/cmd prepare "$RUN" < plan.json
go run ./examples/reservation/cmd status "$RUN"
go run ./examples/reservation/cmd advance "$RUN" "$REVISION"
```

Use the READY revision observed by status. Inspect again after any
interruption. The lab server has lookup capability only. The command
runs one step on demand. There is no background sender.

## Escalate and reconcile

Use the [reviewEffects contract](../../contracts/workflow-effects.schema.json)
at `POST /v1/namespaces/{namespace}/registry/effects`. Follow the
0.13 session, CSRF and Idempotency-Key rules. Never send an actor,
payment material, receipt or private key in the body.

1. List unresolved series with `{"action":"list"}` and use the returned
   after cursor for additional pages. Inspect by run. An operator sends
   escalate with run, revision and a ticket reference such as OPS-14.
   This creates one referral and notification. Unknown operations move
   to ESCALATED. A correction stays stopped.
2. The custodian independently obtains the full final Fact, validates
   the authority, checks its request against the operation and retains
   the original evidence. Use Fact.EvidenceDigest, SHA-256 of Go
   json.Marshal(Fact) without a trailing newline. The registry stores
   the digest. It cannot prove how the custodian obtained it.
3. Register the independent evidence with a fresh reference. To revoke
   before settlement use action=revoke with the same scope, run, reference
   and digest. A revocation cannot be undone by this login. Revoking
   after a committed settlement does not reverse the event.

```sh
psql -X -v action=register -v tenant="$TENANT" -v ns="$NS" -v run="$RUN" \
  -v operation="$KEY" -v revision="$REVISION" -v reference=REC-14 \
  -v digest="$DIGEST" -f deploy/effect-evidence.sql
```

4. The reconciler sends observe with run, current revision, reference
   REC-14 and expires (Unix seconds, up to 24 hours ahead). The service
   performs Lookup and checks the record. The independent authority
   verifies and signs the exact returned statement bytes using Ed25519.
   Send reconcile with the same fields and lowercase hex signature.
   The service repeats Lookup, checks the record, pin and signature,
   then stores the attestation and advances one cursor in a transaction.
   Neither review action submits a write. Replaying a successful command
   with the same key returns its historical receipt under current session
   and policy checks. Inspect for current state.

For a pure workflow, use escalate on the existing incidents endpoint.
It records a referral without modifying the root history. Active timers
or open human tasks block disposition. Each compensation waiver requires
a separate reference and a fresh signed statement for the current top.
Closure is a separate reviewed failure after the stack is empty.
No waiver creates a success receipt.

## Closing an ambiguous provider key

If a process died after reservation but before Submit, a missing lookup
leaves the outcome unknown. After an independent operator has escalated
the run, the original service can explicitly request permanent closure
of this one key at a provider implementing Sealer. For the example run
`go run ./examples/reservation/cmd seal "$RUN" "$REVISION"`.

Seal and Submit compete for the same immutable provider record. The
winner determines the only fact. Seal preserves an existing successful
receipt. If it wins first, it installs a binding NOT_EXECUTED receipt
and any late delivery sees the same negative fact. The command returns
a digest for comparison. It cannot authorize a new submission, waive
a layer or settle the series. It remains available after the sending
grant expires. Independently archive the fact and follow the normal
signed reconciliation procedure. Any resulting reversal requires current
authorization. Providers without this guarantee must remain escalated.
The fixture assumes exclusive administrative control of its directory.
Removing or replacing a record invalidates that guarantee.

## Recovery boundary

Keep a restored scope fenced. The legacy procurement inventory cannot
certify a scope with a generic provider configured or a recorded series.
Before any recovery decision, inventory all external operations, including
writes after the backup. This version has no automated cross-provider
restore attestation or integration with live financial systems. See the
[backlog](../backlog.md) for the tested revision and reproduction.
