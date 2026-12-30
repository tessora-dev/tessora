# Authorization and execution boundaries · 0.4.7

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


The following rules govern the worker and effect interfaces. A task grant authorizes temporary execution. A protected approval authorizes a particular business operation. A manual resolution permits one disposition of existing evidence. No credential substitutes for another.

## Worker transport

Native claim authenticates the signed Runtime envelope and enrolled broker peer. Carry the complete signed grant in the envelope wherever nats-operations.json requires it. Never send an HTTP grant header on NATS. Use only the signed envelope on the native path. The detached JWS inside the wrapper signs the payload with typ task-grant. The 6144-byte header limit belongs only to the legacy adapter. Keep large object lists in an immutable grant-scoped access manifest. Never truncate permissions.

Verify issuer and key registration, protected header, signature, worker, instance and session from the authenticated peer and server binding, tenant, namespace, task, dispatch, epoch, pool, release, capability, expiry and artifact scope against the current server grant. Reject missing, forged or expired authentication with 401. Return 403 for holder mismatch and 409 for an expired lease or fenced epoch after authentication. Never log the grant, include it in trace baggage or put it in work messages.

Grant expiry is the immutable attempt deadline or an earlier administrative cutoff. Renewal changes the live lease only, capped by grant expiry. The signed grant remains stable during the attempt. Retry a lost renewal response under the same key. A replay returns its previous acknowledgement within the current valid lease and cannot extend it. On release, expiry, suspension requiring a fence or revocation, the online check denies further execution even if the signature remains valid. A new attempt uses a new epoch and grant.

Both SUCCEEDED and FAILED sign capability. Compare with the persisted dispatch and locked node manifest before trusting either outcome. A signed mismatch is quarantined before any output promotion, retry or state change. Broker result delivery does not carry the HTTP grant. The consumer loads the bound grant and disposition by dispatch, holder and epoch. Valid late provider evidence follows reconciliation, never a stale task completion.

Every HTTP operation accepts optional traceparent using the shared version-00 pattern. Missing means start a new trace. Invalid syntax yields 400 malformed_request. Valid input supplies parent context only. Create a child span and propagate its context to asynchronous work. Never forward arbitrary baggage. Use error-registry.json routeReasons for the allowed status and reason pairs. For example, query cannot return lease_expired. OpenAPI component names are stable within this profile.

## Effect commands

All paths below are POST operations beneath the existing tenant and namespace prefix. Apply receipt lookup after authentication and current authority checks. All require Idempotency-Key. A replay returns the original authorized acknowledgement only. For new commands lock the relevant rows, compare expectedVersion to the ledger, and recheck authority. Every effect transition increments version exactly once. An authorization decision alone does not advance the ledger.

| Operation | Caller and input | Result and forbidden action |
|---|---|---|
| /effects/{effect}/reconcile | Authorized recovery service, expectedVersion | UNKNOWN → RECONCILING with one durable lookup request. No effect submission |
| /effects/{effect}/resolutions | Independent human officer, version, disposition, evidence digest, provider reference and rationale | Persist expiring authorization bound to MANUAL_REVIEW. Never directly change ledger state |
| /effects/{effect}/receipts | Certified effect service, expectedVersion and verified evidence | In MANUAL_REVIEW require authorizationRef. Forbid it in all other states. Consume with the matching ledger transition |
| /effects/{effect}/retry | Controlled retry service, expectedVersion, fresh approval ID, task and epoch | FAILED → PENDING. Reserve unused grant for identical intent. Clear prior attempt metadata. No submission |
| /effects/begin | Current worker with live signed task grant and matching approval | Only PENDING → EXECUTING may acquire dispatch ownership. A first call may create PENDING v1 within this transaction |

The service permissions are distinct. A read-only reconciliation database role submits commands through the authenticated service boundary. Human authorization references cannot be supplied to begin. Use 409 stale_effect_version for competing writes, invalid_transition for the wrong state, grant_consumed for a spent grant and target_changed for altered effect inputs. Reject unverified evidence with 422 invalid_evidence. A missing or unauthorized manual decision is 403 permission_denied. In particular, human certainty never substitutes for certified absence.

## Manual review example

An ambiguous attempt enters UNKNOWN at v3. Reconcile moves it to v4. An inconclusive lookup moves it to MANUAL_REVIEW v5. Dana is an independently authenticated resolution officer. She is distinct from requester, buyer, executive, reviewer approver and their delegates. Assume decision time 00:05 UTC on the fixture date. Dana authorizes one certified absence proof for 900 seconds. Compare tenant, namespace, effect, expected version, disposition, evidence digest, provider reference, policy digest, expiry and continuing independence before use. The version in the authorization response is the bound ledger version. Store the rationale as a protected reference. A single successful record consumes the reference in the evidence row and advances to FAILED v6. A second distinct command cannot reuse that decision.

The retry example assumes a separate fresh approval g2 for the unchanged intent and an authorized new task epoch. Reopening moves to PENDING v7. Only a successful begin moves to EXECUTING v8. A confirmed manual result would instead close the effect permanently. No retry is allowed under conflicting or incomplete provider evidence.

## Reservation, consumption and fencing

```mermaid
stateDiagram-v2
 [*] --> Issued
 Issued --> Reserved: bind to operation
 Reserved --> Consumed: winning begin
 Issued --> Invalid: expiry or revocation
 Reserved --> Invalid: expiry or revocation
 Consumed --> [*]
 Invalid --> [*]
```

A scoped grant ID may enter the permanent reservation relation once. It cannot be transferred or resurrected. Separate reservation and consumption records are append-only. Application-level authorization checks validate the original signed decision, expiry and current authority. The database rejects repeated IDs even after the current ledger row points to a different grant. Replacing an expired reserved approval on an already PENDING effect is outside this profile. Freeze dispatch and open an incident. Never bypass the constraint with a new operation key.

Begin must lock the ACTIVE run FOR SHARE and then the current task FOR UPDATE in the same transaction as the effect transition. Validate the live holder, task, epoch, RUNNING state and lease after locking, then check the immutable dispatch binding and scoped approval. Take the effect lock after the task. The service may not depend on a prior standalone RPC to prove that a lease is still current. Commit the reservation if new, consumption, effect version, evidence of dispatch ownership, command receipt and effect history atomically. Only after commit may the winner contact the provider. If the connection dies before that call, treat the outcome as ambiguous. Recovery checks the same provider key first.


## Frozen core addendum

Reserve system_reconciler internally. Require both tessora.incident_command and tessora.recovery_adopt for human adoption, current ownership and independent identity as specified in recovery.md. Never accept those capabilities as authority to write to a provider.
