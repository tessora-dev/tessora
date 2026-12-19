# Decisions and transaction evidence
The v1 decision format supports unsigned integer intervals, exact string and boolean predicates, UNIQUE and COLLECT. Evaluate only declared inputs, with no clock or remote calls. UNIQUE requires exactly one match. Zero or overlapping matches open an incident. COLLECT deduplicates role IDs in declaration order. Do not evaluate arbitrary expressions copied from external decision files.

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
