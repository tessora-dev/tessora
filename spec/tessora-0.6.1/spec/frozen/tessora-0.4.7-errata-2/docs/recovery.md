# Recovery of confirmed external operations

This chapter governs D47-01 through D47-07. It amends the incident and projection rules for the frozen 0.4.7 catalog. The reference publication uses a generic protected operation. No feature depends on a business application.

## Authority boundaries

| Decision | Writer | Required input | Consequence |
|---|---|---|---|
| Confirm an effect | Effect service through the authorized reconciliation path | Original key, exact intent and verified provider receipt | Terminal ledger version |
| Resolve ambiguity | Kernel incident projection | Consecutive import, evidence and current policy or an eligible human command | Remove one blocker |
| Accept an ordinary result | Kernel inbox | Authenticated result, current lease, session and epoch | Persist proposal |
| Adopt an output | Kernel on independent human authority | Fenced attempt, recovered bytes and scoped adoption evidence | Persist recovery decision |
| Advance a task | Kernel reducer | Accepted proposal or adoption, verified output, all guards clear | One success and outgoing tokens |

The reconciler cannot issue grants, submit worker results, approve its own work or modify graph rows. The kernel cannot write provider state. No recovery authority travels on a worker subject. The only public change is an additional action on the existing human incident command route.

## Policy and lookup budget

At admission read an authenticated namespace policy under the scope authority lock. Persist its canonical digest and all three fields in recovery_profiles with the run. Map confirmed_lookup to auto_confirm=true. Use human, 3 calls and 30 seconds when no policy is configured. Malformed or unverifiable configured policy blocks admission. Require both the snapshot and current authority to permit automation. A later restriction takes immediate effect. A later relaxation cannot expand the pinned decision. Keep the original policy bytes under the business evidence horizon.

On the first UNKNOWN for an operation, record its immutable ledger timestamp U and open one ambiguous_effect incident. Explicit connection loss may precede execute_by. Silence alone requires the normal timeout. For keyed_lookup use reservation i starting at 1, due at U + (2^i − 1) seconds. End the window at U + windowSeconds. Use database UTC after locks. Start only at or after due and strictly before the end. Cap each request at the lesser of five seconds and remaining time. Never overlap live lookups. Slot i+1 requires disposition or expiry of slot i. Never perform catch-up calls concurrently.

The effect service (tessora_effect) reserves on behalf of the read-only reconciler. Under the locked effect row, verify scope, run via task, version, policy, original U, current authority, next ordinal and elapsed time. Persist lookup_slots before network I/O. Commit RECONCILING with the first reservation. A committed slot consumes budget even after a crash before send. Derive expiry from reserved_at. Recheck remaining time before sending. Keep inconclusive later attempts in the same RECONCILING version with separate audit observations. Use the original adapter, key and immutable intent. A lookup cannot issue a write. No slot exists for single_attempt. Preserve all late evidence for review.

| Observation | Required action |
|---|---|
| Verified match within budget | Persist one confirmation and import all missing versions in order |
| Missing record, timeout or unavailable service | Wait for the next eligible slot |
| Conflict, mismatched binding or unverifiable receipt | Stop automation immediately, quarantine input, block on invalid_evidence |
| Last inconclusive response, expired final reservation or window end | Enter MANUAL_REVIEW once if still unresolved, enqueue escalation in the ledger outbox, retain the blocker |
| Late answer after escalation | Require the existing independent manual resolution procedure. Never reset the budget |

A late conflict with a terminal confirmation raises a separate incident. Never rewrite the terminal ledger. Escalation deduplicates on scope, effect ID and initial UNKNOWN version. Emit no new work message. The ledger remains authoritative across process replacement.

## Automatic incident transaction

The reserved actor system_reconciler is a kernel audit identity. Reject any external identity mapping to it. Never mint an HTTP token or broker grant for it. Only the kernel's confirmation importer may invoke this transition after validating trusted ledger origin and the scoped automatic policy. Human endpoints continue to reject nonhuman callers.

1. Follow operations.md lock order. Serialize by scoped incident, expected version and confirmation digest. Lock the run, task, original attempt, effect and incident in the canonical order. Recheck eligibility and DB time. Require an OPEN v1 ambiguous_effect, matching original key, intent, task, epoch and scope, complete imports through the unique confirmation, no conflicting evidence and an accessible verified output. Verify the adapter receipt binds the output bytes under the pinned output schema. A digest supplied by a caller is insufficient.
2. Require an ACTIVE run, live RUNNING attempt with valid session and grant, or an already verified RESULT_PENDING proposal accepted before fencing. Require the original result deadline for a new submission. Exclude other blockers, suspension, cancellation, revoked authority and elapsed overall deadline. If a guard fails retain human control. A stale confirmation can still settle the ledger.
3. Commit IncidentClaimed v2 and IncidentResolved v3 together with decision resume, the same system owner and H(recovery-evidence). Write recovery_decisions referencing the resolution sequence. Do not expose a partially claimed incident. Uniqueness and a version compare-and-set exclude a concurrent claim. A crash rolls back the entire transition or leaves a durable outcome. Reprocessing a committed identity returns its decision without new rows. If a human wins, leave CLAIMED untouched. A losing fresh human command gets 409 stale_version.
4. A normal result must still be accepted independently. A pending result must pass all promotion guards again. If authority expires between resolution and result acceptance, open a fresh execution_lost incident for adoption. Never reopen a resolved ID. A suspended pending result waits for authorized resume. Cancellation prohibits advancement while ledger reconciliation continues.

## Fenced recovery

On pre-proposal loss, fence the attempt, close its dispatch, release execution capacity once and keep the original epoch as provenance. With an outstanding ambiguity use TaskBlocked with reason ambiguous_effect and the actual loss, retaining the existing incident and owner. This specific case takes precedence over retry exhaustion. With ambiguity already cleared use execution_lost and a new incident. Emit RunWaiting only when no other branch is runnable. Reuse a durable verified pending proposal through ordinary promotion if one exists. Adoption requires absence of such a proposal.

POST /v1/tenants/{tenant}/namespaces/{namespace}/incidents/{incident}/commands accepts the adoption-command schema. Authenticate before replay. Require a current human owner, case visibility, tessora.incident_command and tessora.recovery_adopt. The actor must be independent of the original requester, effect approver and executing identity. Enforce local separation rules as well. The caller cannot select the actor. Persist the route's normal business receipt. No system actor can adopt.

Resolve the immutable evidence by digest. Its exact preimage is recovery-evidence.schema.json, including mode, verified actor, incident ID, claimed version, policy digest, operation key, intent digest, H(confirmation without recordedAt) and H(verified output). The incident and version bind the decision to one run. The evidence store must prove issuer provenance, immutable bytes and authorized access. The kernel validates the confirmation against the ledger, not just the imported hash. Reject missing output, mismatched receipt or any untrusted binding. Do not reuse an expired worker URL. Materialize verified evidence under the authorized evidence origin.

| Condition | Response |
|---|---|
| Same key and body after authorization | Original 200 Incident response |
| Changed body under same key | 409 key_reuse |
| Invisible incident or missing privilege on visible incident | 404 resource_invisible or 403 permission_denied |
| Stale claimed version | 409 stale_version |
| Active attempt, pending proposal, unrelated incident, other blocker, cancelled, suspended, terminal or past overall cutoff | 409 invalid_transition |
| Invalid or mismatched evidence | 422 invalid_evidence |

In one transaction verify the closed epoch, original task, CLAIMED owner, version, policy, scoped confirmation and imports. Resolve with decision resume, wake a waiting run if eligible, append RecoveryAccepted from INCIDENT to RESULT_PENDING and store the adoption row referencing that sequence. Promote through TaskSucceeded only after full output checks. Commit the output, tokens, run state, outbox and receipt atomically. The adoption row substitutes solely for the inbox proposal in this path. It consumes no execution or retry budget and creates no attempt, grant, worker signature or provider request. Its unique decision and the existing task output key prevent duplicate exits. A failed guard rolls back the transition. Ordinary resolve/resume cannot perform adoption.

## Storage and tracking

007 adds append-only scoped rows. Store H(policy) in policy_hash, the original epoch in epoch, the confirmed ledger version in confirmed_version and H(recovery-evidence) in evidence. SQL enforces referenced keys and uniqueness. The owning transaction must also compare all linked scopes, run, effect, task, grant, current state, actor, hashes and times. SQL alone cannot validate a provider answer. Include the decision, policy bytes, receipt, audit and evidence in targeted retention and restore checks.

Track lookup age, consumed slots, exhausted budgets, confirmation-to-resolution delay, resolution-to-exit delay, stale proposals and adoptions. Bound metric dimensions to mode, outcome and component. Put scope, trace, incident, policy digest, effect version, epoch and decision sequence in restricted audit records. Alert on duplicate provider sends, a second output or any adoption without a confirmation. Escalate overdue human work using the existing incident SLA.

## Errata 1 enforcement

The slot transaction and time source in [contract integrity](contract-integrity.md) are mandatory. The effect role inserts the first slot after the RECONCILING transition inside the same transaction. It waits for commit before sending. For post-resolution loss bind the new decision to inc2 and the original automatic policy snapshot. Persist the system outcome for inc1 and the adoption for inc2 independently. Never reuse a digest across incidents.
