# PR-2026-001 · Request through settlement

This optional application demonstrates a complete business path. Its workflow, signed review releases and evidence belong to company/demo. It uses synthetic adapters. It does not invoke a bank, establish tax handling or certify interoperability with any real procurement system. Documents here have their own IDs and digests. Do not combine this scope with the independent frozen Payment package's object IDs or keys.

## Actors and decisions

| Principal | Permitted responsibility | Exclusion |
|---|---|---|
| Alice | Author the process | Cannot publish or approve her own release |
| Pat and Dev | Independently publish and deploy, respectively | Cannot impersonate a requester or signer |
| Bob | Submit the request and corrections | Cannot act as manager or finance approver |
| Inspector | Advisory completeness and bid checks | No vote, assertion or financial authority |
| John | Current manager approval | Recheck reporting line and independence |
| May | Accept sourcing, review every bid and recommend | Cannot approve the final award |
| Alex or Sam | Executive or supervisor selected by the decision | Must be independent of May and Bob |
| Lee | Record delivery through the authorized receiving service | Cannot issue a trusted invoice match |
| Matcher | Verify order, delivery, invoice and current account | Cannot approve payment |
| Carol | Finance approval of the exact matched installment | No implicit approval from matching |

## Reference path

```mermaid
flowchart TD
    A["Bob submits"] --> B["AI assessment"]
    B --> C["John reviews"]
    C -->|Return| A
    C -->|Approve| D["May accepts"]
    D --> E["Open RFQ and freeze bids"]
    E --> F["AI review per bid"]
    E --> G["May review per bid"]
    F --> H["Compare three bids"]
    G --> H
    H --> I["May recommends A"]
    I --> J{"Selected amount"}
    J -->|Below threshold| K["Sam"]
    J -->|At or above| L["Alex"]
    K --> M["Issue purchase order"]
    L --> M
    M --> N["Lee confirms delivery"]
    N --> O{"Verified match?"}
    O -->|Disputed| P["Correct invoice"]
    P --> O
    O -->|Matched| Q["Carol approves"]
    Q --> R["Settle and reconcile"]
```

1. Verify the independent purchase and bid-review locks. Each lock pins its own graph, IR and actor identities. Resolve bidreview to the child release payload hash. Check source bindings against the corresponding named test service. Persist businessKey PR-2026-001 verbatim and use pr1 as the scoped internal case ID. Check exact lookup and reject cross-scope enumeration. The input is H(request.json).
2. Bob requests 12 units with a 3000000 whole-TWD ceiling. The AI returns a completeness assessment. John can request correction using returnTo entry. May checks sourcing eligibility. Require fresh approvals for each changed revision. The separate correction trace deliberately triggers the fourth-return incident.
3. The sourcing adapter opens one RFQ from May's source approval. Authorize only the three invited vendors through the upstream application. Bind each invitation to vendor identity, RFQ, revision and close time. Deny late or foreign quotes. Freeze the latest eligible revision per vendor in vendor ID order under a signed close assertion. No bids requires an authorized reissue or cancellation.
4. bids.json contains A at 2850000, B at 2900000 and C at 2990000. Each immutable bid generates one child with an agent and a buyer branch. Verify exactly one AI assessment and one independent May review per bid digest. Sort by frozen index and reviewer order ai then may. A missing, conflicting or superseded review blocks comparison. Eligibility requires both reviews eligible. A disqualification requires human rationale. The AI result alone cannot exclude a vendor.
5. The pure comparison adapter validates quantities, currency, terms and eligibility, ranks by amount then vendor ID and proposes the lowest qualifying bid within the ceiling. No qualifying bid blocks the case. comparison.json pins both arrays, A's terms, amount and revision. May confirms that target. Any change requires re-evaluation and new signatures.
6. award-routing.json uses UNIQUE. The selected price 2850000 maps to executive. Alex signs H(comparison). The supervisor branch is skipped. The selected merge propagates exactly one eligible endorsement. Create one PO through the approved adapter. Bind the resource guard and terms at the point of dispatch.
7. Lee confirms twelve units. The first invoice claims thirteen. The matcher rejects it, records a dispute and opens generation 2 with the same immutable order. An ordinary vendor signal at second 17 cannot satisfy this wait. Require the corrected revision 2 and a trusted assertion. The matcher checks quantity, currency, price, beneficiary, account revision, installment and cumulative amount. Reject duplicate installments or totals exceeding the PO.
8. Compute match.match = H([H(po),H(delivery),H(invoice)]) in that order. The signed-match payload names case pr1, node match, generation 2, correlation po1 and fact H(match). Approve exactly that fact as Carol after checking current authority. A new invoice, price, recipient or account revision invalidates the decision. The bridge obtains separate frozen authorization before any send.
9. The settlement fixture simulates commit with lost reply. The adapter queries the original key once, validates confirmation and reports one final disposition. Keep the case open until all obligations settle. The reference expects one order, one settlement write and one lookup. A missing installed settlement adapter produces a blocked handoff. A static history cannot prove write cardinality.

## Application tests

Use thresholds.json for exact price boundaries and unsupported units. The five assertion-rejections are independent trials at second 18 on the second wait. Seed the nonce used with a conflicting payload under the same source. Verify the detached signature before evaluating expiry, fact, generation or nonce. Each trial leaves the wait open with zero grants. The positive control is signed-match.json. The test matcher key is scoped to this application only.

The application binds the four fake capability descriptors to test doubles. A live deployment must replace each with a reviewed, published dependency, bind schemas, attest images and policy, and re-sign the release. A reviewer may reproduce the control path without provider credentials. Full pilot acceptance separately requires real authenticated transport evidence and the frozen protected-write gates.

## Release bindings for 0.5.1

Use the reissued 1.0.1 parent and bid-review child. Each signed child budget pin identifies the profile. Resolve the actual case allocation at activation. The optional purchase schedule uses simulated adapters. Only the assigned service can relay a protected invocation with a signed origin and independent kernel authorization. Human votes, model opinions and supplier submissions confer no service credentials. Payment remains an application example.
