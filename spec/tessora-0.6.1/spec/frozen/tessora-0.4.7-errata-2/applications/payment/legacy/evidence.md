# Historical fixture interpretation only

Use only to decode the 0.4.4 vector corpus. These descriptions do not govern new submissions.

## Canonical binding

For the payment fixture, authorize pay@1.0.0 only through steps.finance.grant. The target of finance and the intent input of pay must refer to steps.match.intent. Bind to the same immutable value at execution. The primary example is the final three stages of the case. It requires trusted upstream evidence. It is not an independent route to payment.

Define H as SHA-256 over RFC 8785 canonical bytes with lowercase sha256: prefix. Field order in the following arrays is normative.

* Operation key = H([tenant, providerAuthority, document, action, installment]). Resolve document and installment from the authoritative business record. For the fixture use company, erp, po-2026-001, payment.execute and part-01.
* Effect intent argumentsDigest = H(the resolved input object containing intent). The effect-intent schema describes the service-derived index. Do not trust a caller-supplied provider authority or operation key.
* Approval target = H([tenant, namespace, caseId, run, action, capabilityDigest, argumentsDigest, orderedArtifactDigests, policyDigest, expiry]). Sort unique artifact digests lexically and bind revisions in the intent or arguments. The server fixes the expiry when rendering the challenge. Show payee, amount, currency, account reference, installment, revisions, deadline and meaningful terms before accepting a decision.
* Grant issuance binds the approved target to actor and authority. Recompute on begin from authoritative values. An altered recipient, amount, account, terms, invoice, artifact revision or expired grant cannot authorize execution. A protected task must have exactly one applicable grant chain.

## Effect transaction

```mermaid
stateDiagram-v2
 [*] --> PENDING
 PENDING --> EXECUTING: consume approval
 EXECUTING --> CONFIRMED: valid receipt
 EXECUTING --> FAILED: certified refusal
 EXECUTING --> UNKNOWN: ambiguous response
 UNKNOWN --> RECONCILING
 RECONCILING --> CONFIRMED: existing transfer
 RECONCILING --> FAILED: authoritative absence
 RECONCILING --> MANUAL_REVIEW: inconclusive
 MANUAL_REVIEW --> CONFIRMED: independent evidence
 MANUAL_REVIEW --> FAILED: authoritative absence
 FAILED --> PENDING: fresh approval
```

Only the effect service holds external payment credentials. Begin verifies current worker grant, task epoch, authorized document namespace, match proof, approval, policy, deadlines and operation version. Lock the run and task first. Read immutable ownership and serialize operation creation using the unique business key as defined in contract-corrections.md. Commit PENDING → EXECUTING, approval consumption, immutable attempt evidence and dispatch ownership atomically before provider I/O. Only the winning dispatch may submit the stable provider key. A repeated begin never reopens dispatch. A fenced call returns 409 without changing the row. Across namespaces use one tenant-wide key and deny unrelated access before disclosing a conflict.

A crash between commit and submission is ambiguous. Query the provider first. An ordinary negative lookup, timeout or dead worker does not prove non-execution. Accept late trusted provider evidence without accepting a stale worker completion. A controlled retry after proven absence needs a fresh approval, the same operation key and the same authorized intent. Changed content requires an independently reviewed amendment after resolving the earlier operation. Never create a second key to evade a conflict. A confirmed transfer can only be compensated by a separately authorized linked operation. No live provider without certified idempotency and lookup.

## 0.3.3 payment profile · V3-B1 to B3

### One intent and one consumer

A write manifest must contain action and authority. Both participate in the capability digest. A permission such as pay.execute authorizes the caller. The manifest action payment.execute and authority erp identify the operation. Neither may be inferred from the permission or supplied by the caller.

Resolve the full graph before checking protected edges. Each financial, irreversible or otherwise approval-required invocation needs one direct grant reference. The approval must dominate its consumer and cover identical resolved arguments. Exactly one protected consumer may reference a grant output in its scope. Count consumers before branch pruning, including mutually exclusive choices. Reject missing grants with GRANT_MISSING, repeated consumers with GRANT_MULTIPLE_CONSUMERS and unconsumed protected approvals with GRANT_UNUSED. Apply these semantic checks after resolving the manifest. The grammar has no hardcoded tool IDs. Reject export, copies, aggregation or scalar grant fan-out into a map. Each item and generation requires a distinct approval instance. A transport redelivery of the same logical consumer cannot consume the grant again.

For this profile the required evidence roles are the three top-level assertion digest fields po, receipt and invoice. Take their values, remove duplicates, then sort ascending by ASCII digest string for the approval target. All three roles must first be present and verified. The match proof instead preserves role order and duplicates. Award and terms already appear in the intent. Do not add them again. The locked approval policy identifies the required evidence roles. Unknown policy or absent revision denies execution. The example uses the original canonical expires string including Z, without adding fractional zeros.

### Operation and evidence contract

The ledger key stays tenant-wide. Authoritative issuance binds provider document to one owning namespace before payment starts. Resolve this binding using the authenticated tenant. Reject foreign and missing documents identically with 404 resource_invisible before attempting any insert. No API may reveal another namespace's receipt, provider reference or underlying uniqueness error. Concurrent authorized creates serialize against the business record and read the winning ledger row. Only the first authorized transition can dispatch.

The record operation requires expectedVersion of the **effect**, a stable providerRef, evidence artifact, evidenceKind and disposition. Use a provider-recognized request correlation when no transfer ID exists. Verify the provider binding, operation, amount, beneficiary, evidence issuer, digest and adapter certification. An asserted label never suffices. Evidence cannot be a worker's self-report. The following transitions are exhaustive for record.

| Current state | disposition / evidenceKind | Next state | Consequence |
|---|---|---|---|
| EXECUTING | rejected / final_refusal | FAILED | Certified definitive refusal. Record the reason, no ambiguity page |
| EXECUTING | unknown / inconclusive | UNKNOWN | Freeze and alert finance |
| EXECUTING, RECONCILING or MANUAL_REVIEW | confirmed / transfer_receipt | CONFIRMED | Create the immutable platform receipt in the same commit |
| RECONCILING or MANUAL_REVIEW | proven_absent / certified_absence | FAILED | Require provider-certified non-execution evidence |
| RECONCILING | unknown / inconclusive | MANUAL_REVIEW | Require independent resolution |

UNKNOWN → RECONCILING is a separate authorized service transition. A late receipt during UNKNOWN triggers that transition before record. Manual resolution needs independent authorization plus the same evidence checks. Store evidence, effect history, disposition and version increment in one transaction. Check the prior authorized idempotency receipt first. A different command compares expectedVersion with the locked effect version. A mismatch returns 409 stale_effect_version without mutation. Invalid state returns 409 invalid_transition. Insufficient proof returns 422 invalid_evidence. Retain conflicting late evidence separately, freeze any further dispatch and open an incident. Never overwrite a CONFIRMED row.

Both failure paths require a new grant and the original stable key for a controlled retry. The intent remains immutable. A changed recipient or account suspends this workflow for separate amendment review. The pilot has no automatic amendment or replacement transfer path. Neither an ordinary HTTP error nor a missing provider response establishes rejection.

### Receipt handoff

begin, record and effect_status return the effect view. Only CONFIRMED requires and permits receipt. Its Token identifies immutable platform evidence, not the provider's confidential reference. The authorized worker stages the exact canonical JSON object in examples/payment-output.json using that returned token. The signed result references the staged object and its digest. The applier independently checks both the confirmed operation and token. Mismatch quarantines the output and opens an incident without another provider submission. If the original worker is fenced, a newly authorized observer can recover the receipt without repeating payment.

### Fixture timeline

At the fixed example clock in vectors.json, the synthetic author is alice and the independent publisher is pat. The pre-existing assertion is valid. Carol approves the target stored in approval.json. A newly inserted PENDING effect has version 1, the winning EXECUTING transition version 2. The four automated record examples are alternatives. The manual branch is specified in authorization.md. A direct refusal or confirmation produces version 3. An unknown result produces version 3 and reconciliation starts at version 4. A certified absence then yields version 5. Each sample evidence digest covers canonical JSON with keys provider, request and type and respective values erp, req1 and the example evidenceKind. These placeholders prove serialization only. They cannot prove a real transfer.
