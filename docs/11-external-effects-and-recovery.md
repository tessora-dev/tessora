# External effects and recovery
## The payment boundary
Allocate a stable operation key from tenant, case, installment and approved payment revision. Persist intent, transaction digest and provider reference before transmission. Every retry of that operation reuses the key. Block a replacement revision while an older outcome is unknown.

![effect diagram](../design/effect.svg)

## Adapter contract
A write adapter implements prepare, submit and lookup. Verify the approval digest and cancellation status immediately before submit. Use a provider idempotency key when supported. Store the receipt before reporting success. A timeout after send freezes automatic resubmission. Search by provider operation key. If confirmed, bind the receipt to the original task and advance once. Reissue only on authoritative evidence of no execution and a fresh policy check. If evidence is inconclusive, require independent finance reconciliation.

## Compensation
Record reversible effects as they succeed. On withdrawal, cancel the PO before releasing the related budget hold. Undo independent branches only after their dependent effects are settled. Give each undo its own key, deadline, audit and incident route. A settled transfer needs a separately authorized correction process.

## What a retry means
Read jobs can retry automatically. Paid generation first checks recorded provider usage. A job with an external write cannot use automatic retries until its effect policy and recovery path pass review. Killing a pod cannot guarantee reversal. For an expired running lease with an external intent, inspect the intent ledger before assigning another attempt.
