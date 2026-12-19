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
