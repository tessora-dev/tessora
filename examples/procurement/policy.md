# Procurement policy example

Supplier invitations bind the vendor, RFQ and expiry. The example uses whole TWD. These values remain binding for the fixture tests.

|Principal|Allowed actions on this case|
|---|---|
|Alice|Edit a draft. A distinct publisher binds production identity.|
|Bob|Submit, correct, withdraw under policy and participate in acceptance. No self-approval.|
|John or valid delegate|Review Bob's current requisition only. Record actual actor and represented principal.|
|Procurement candidates|See projected task and claim by version. Only current owner May can finish that review.|
|Vendors|Read the common invitation and their own bid until closing. No budget or competitor data.|
|Alex|Approve an exact award within mandate. Recommender and approver must differ.|
|Carol / payment identity|Carol approves the matched invoice. Only the payment adapter executes the authorized intent.|

## Reference authority table
The following are fixture policies for TWD, not statutory requirements. Baseline review by the requester's manager and procurement is always required.

|Final amount in TWD|Additional award approval|
|---|---|
|0 through 49,999|None if the assigned buyer holds that mandate|
|50,000 through 999,999|Department head independent of requester and recommender|
|1,000,000 or more|General manager with sufficient authority|

At intake, use estimated amount for budget availability. At award, recompute using the selected final quote. Evaluate budget overrun, restricted data and software licensing separately using COLLECT. Required finance, privacy and legal reviews must all finish before release. Unknown currency or missing evidence blocks routing.

## Approval snapshot

Canonicalize case ID, document version IDs, vendor, line items, totals, currency, payable reference, decision version and policy inputs. Hash with SHA-256. Bind the exact digest to the task and show significant values to the signer. Store the actor, represented principal, authentication evidence, decision ID, timestamp and comment.

Changing an affected field invalidates downstream approvals by lineage. Require a fresh review before creating the PO or paying. A digest identifies content. A regulated signature scheme needs its own identity, evidence and retention requirements. A rule change has an explicit migration path. Revoked signing authority takes effect immediately.
