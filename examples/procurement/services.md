# Procurement service boundaries
The example uses domain capabilities for several long-lived activities. Implement these as durable domain state machines or child runs. Return the declared outcome only after evidence is committed. No long-lived call holds a worker slot.

|Service|Completion and exception rules|
|---|---|
|Intake and correction|Authenticated Bob owns the case. Write a new document version with optimistic concurrency. Missing warranties loop to correction. Budget shortfalls create a finance task.|
|Sourcing|May issues one invitation per vendor. Accept versioned quotes until all respond or day seven. Freeze latest valid bid per vendor. At deadline two are sufficient. Otherwise May extends or reissues under a fresh round ID.|
|Independent review|May's original assessment and AI report use one sealed digest. A revised bid opens a new generation. Do not show competing bids to suppliers.|
|Award routing|Create supplementary all-of reviews from COLLECT rules. Apply the amount table. Missing eligible authority suspends. The PO adapter rechecks current approvals even if a graph omits a gate.|
|Acceptance|Correlate delivery with PO and shipment. Bob and IT sign separately. A defect opens a new delivery round. Hold invoicing until accepted.|
|Matching|Park early invoices in the inbox. Verify vendor, item, quantity, currency, totals, PO and receipt. Route mismatch to correction. Reject duplicate invoice IDs per vendor.|
|Settlement|Recheck approved payee, destination reference and amount. Suspend on ambiguous provider outcome. Confirmed receipt closes the payable once.|

## Partial performance
Use subcases per shipment and installment. Under a PO lock enforce cumulative accepted quantity no greater than ordered and cumulative authorized payment no greater than matched accepted value. Preserve disputed balances. Close only when all obligations are settled or formally cancelled.

## Fixture contracts

The example uses the following deterministic providers and tasks with the version suffix @1.0.0. Each release must resolve the full set of providers and policies it uses. An uncertain outcome leaves the action fenced pending reconciliation.

|Provider or task|Input|Output and effect|
|---|---|---|
|procurement.review|doc artifact|incomplete for missing warranty, otherwise ok. Persist review report and document hash.|
|correct|new file from requester|submit stores next case request under compare-and-swap before review.|
|buyer|current requisition and policy snapshot|approve stores buyer assignment. Retain a distinct audit record on return.|
|procurement.rfq|doc|ok returns bids as sealed list of vendor, whole-TWD amount string and compliant boolean. reissue opens fresh round.|
|procurement.compare|bids|ok emits report as artifact reference with comparison. No authority to award.|
|inspect|bids|submit emits notes string signed by actual buyer.|
|recommend|report and notes|submit emits vendor, amount, currency, evidenceDigest and rationale. Require offer membership and exact price.|
|procurement.award|amount and case currency|ok emits role by award.json. Validate unsigned whole TWD and convert exactly.|
|procurement.additional|award|ok only after independent required reviews. Reject terminates.|
|procurement.route|role|emit the exact value none, head or executive. No default.|
|erp.order|award and implicit kernel approval evidence|ok emits poId after one confirmed PO.|
|delivery|poId and shipment correlation|received emits receipt as immutable reference. On timeout a buyer may extend or withdraw.|
|procurement.compensate|case PO and ledger|ok only on confirmed undo. An incident freezes the case.|
|procurement.acceptance|receipt|ok after two distinct eligible signatures or defect to await a fresh shipment.|
|finance.match|poId and correlated invoice|ok emits payable with immutable vendor, destination reference, amount, invoice and hash. mismatch opens repair.|
|repair|corrected invoice reference|submit writes a new invoice version. Changes to award data require a new award cycle.|
|erp.pay|payable and implicit kernel payment decision|ok emits receipt after provider confirmation. No outcome edge on uncertainty.|

|Example resource|Request and result|
|---|---|
|POST /rfqs/{id}/bids|vendor from session, artifact ID, revision → bid ID, version and submission time|

## Authoring example

Ask the design agent “Add legal review for software licenses before executive approval.” The agent should inspect existing supplementary rules, report that software licensing is already covered, show the rule and avoid duplicate work. If the rule is absent, propose a reviewed decision revision. Never resolve a missing role by substituting the initiator.
