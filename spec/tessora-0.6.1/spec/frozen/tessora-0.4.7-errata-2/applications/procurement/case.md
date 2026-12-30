# PR-2026-001 reference application


| Stage | Required evidence | Negative outcome |
|---|---|---|
| Alice drafts, a different publisher releases | Signed graph and pinned dependency set | Deny self-publication |
| Bob submits TWD 3,000,000 | Immutable document revision and AI completeness report | Return to Bob for up to three corrections, then incident |
| John approves, May accepts sourcing | Current manager relation, buyer authority and separate receipts | Reject proposal or reopen affected revision |
| Invited suppliers submit | Bound invitation, vendor identity, quote revision and close time | Reject late or foreign bids |
| Freeze RFQ | Authorized RFQ source, latest valid bid per vendor with frozen key and digest | No bids requires reissue or cancellation |
| AI and May review each bid concurrently | Both assessments per frozen item, explicit eligibility decision | Exclude rejected bid with typed reason, incidents block comparison |
| May recommends A for TWD 2,850,000 | Quote revision, comparative evidence, terms and rationale | Changed recommendation invalidates downstream approvals |
| Alex authorizes award | Independent executive seat and exact award digest | Buyer cannot authorize own award |
| Purchase order, delivery and invoice | Idempotent PO creation, independent receiving record and verified match | Mismatch blocks payment |
| Carol approves one installment | Exact intent, eligible finance seat and valid evidence | Reassignment or content change requires a new decision |
| Effect service pays | Provider key, proof and reconciled disposition | Hold case open until every installment is resolved |

One case spans related runs and sibling installments. OPEN → SOURCING → AWARDED → RECEIVED → PAYMENT_PENDING → CLOSED. A blocking incident overlays the stage. Cancellation never marks an unresolved payment settled. Use UNIQUE rule selection for positive TWD amounts. Below 1,000,000 require a purchasing supervisor independent of May. At or above that threshold require Alex's executive role. Zero, unsupported currency, overlap or missing rule fails closed. The example uses whole TWD accounting units with scale zero for this adapter. The provider mapping must explicitly convert and reconcile native units.

## Trusted delivery and human rules

A Signal is an authenticated notification. A Command requests a validated mutation. An Assertion is a signed business fact. An Approval is a decision on immutable content. An Event records a committed occurrence. No ordinary signal can create an approval or satisfy invoice.matched.

A wait records tenant, namespace, run, node, generation, declared name, allowed sources, correlation, deadline and schema. For ordinary signals only, match the oldest unconsumed eligible event and consume once in the activation transaction. Store authorized early signals until their declared expiry. Do not consume evidence across generations. For matching, verify issuer matcher, service identity, audience tessora, run, case, current generation, correlation, expiration, approved PO and actual receipt/invoice revisions. Recompute intent.match as the canonical digest of the ordered list of PO, receipt and invoice digests. Require the authoritative subsystem to validate quantities, amount, beneficiary, cumulative installment total and currency. A signed assertion alone cannot change an approved award.

Resolve seats at assignment and verify them again at decision time. Directory outage defers decisions. Transfer increments human task version. Delegation names original and acting principal, scope, expiry and allowed action, with no chains. Neither principal may violate independence. Freeze seats, quorum and veto rules per revision. Count each distinct person once. An added signer creates a new revision. Veto or impossible quorum rejects the proposal. A concurrent stale decision receives 409. Business rejection ends the proposal with COMPLETED and outcome REJECTED. Return requires an explicit target in a business extension, increments revision and invalidates affected evidence. Approval alone activates protected successors.


## Optional package boundary

This reference application owns request.schema.json, award.schema.json and its independent openapi.json. Resolve scope through the authenticated principal. Require procurement.submit and a durable application idempotency key. Match requester to actor, validate the immutable attachment and reject reused keys with changed content. Resubmission creates a new business revision. Keep draft and bid storage outside the kernel. The application identity adapter resolves reporting lines and decision privileges independently of the workflow author.

For R01 submit request.json as Bob. Reject a forged manager identity and an AI decision submitted as human approval. For R02 compare the shortlisted bids, bind the comparison digest and require May and Alex to be different actors. Reject changed terms under the old approval. For R03 update the upstream system, wait for verified delivery, then send a scoped authorization request to an explicitly installed settlement adapter. Without that adapter stop at an audited handoff. The procurement application can complete its own handoff without loading the Payment package. The combined scenario requires P01–P03 as additional gates. Human workflow execution is conditional on B02 and B03.
