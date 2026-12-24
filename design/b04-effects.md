# Fixture procurement and ERP recovery

This example requires the procurement domain pack. Set `TESSORA_DOMAIN_PACK=procurement` on the lab server and CLI. See [Domain packs](domain-packs.md) for compatibility and setup.

Apply `migrations/007_effects.sql` after migration 006. The default server has no ERP. For the loopback lab, configure B01 OIDC, B02 storage, B03 signed shipments and `TESSORA_FIXTURE_ERP_DIR` on each scheduler. Use the same private, durable POSIX directory supporting atomic hard links and directory sync for every replica. Mount it separately from PostgreSQL and keep it inaccessible to workers. The server limits this fixture to its scheduler scope. There are no real bank credentials, external ERP endpoints or worker database connections.

## Storage and restore boundaries

The host binds the fixture provider to the selected procurement application.
The SQL effect table starts in [kernel.sql](kernel.sql) and migration 007 adds
the application columns. The shared store checks pending work even with no
pack installed. Authenticated purchase access holds the shared restore lock.
Quarantine holds it exclusively, locks the case and rechecks the effect.
Resolution can look up an unknown outcome while fenced. It cannot resubmit
an ambiguous write. A new submission requires admission.

Verification requires exact inventory in a dedicated offline fixture directory.
Any non-confirmed fixture effect, including a cancelled queued order, keeps
automatic verification closed. Retain the evidence for manual reconciliation.
A missing provider record alone cannot establish non-execution. The provider
owns receipt validation. The local fixture cannot attest an external ERP issuer.

## Case API

Use `GET` and `POST` on `/v1/namespaces/{namespace}/cases/{id}/procurement` through the authenticated human API. Read the latest revision and digest first. Each mutation carries an Idempotency-Key and a body like the following.

```json
{"revision":1,"action":"recommend","vendor":"A","reason":"Compliant offer within the reviewed estimate"}
```

Only recommend takes a vendor. After the first recommendation include the exact digest with each request. Display the significant evidence to the signer. A retry with the original key returns its original command receipt. Read current status separately. A new key cannot replace an uncertain write.

|Action|Required actor and evidence|
|---|---|
|recommend|Current buyer with a claimed, approved review and the requester's direct manager approval covering the current document and value. The sealed fixture is examples/case.json. A and C are eligible. B is noncompliant. A change supersedes the previous award and retains its history.|
|award|Independent executive with a current award mandate in the requester's unit and sufficient TWD limit. The amount table selects executive for both eligible offers.|
|order|The buyer requests the approved purchase. The adapter rechecks the document, reviews and authority immediately before submission.|
|receive|The owner consumes one signed shipment matching the case revision and confirmed PO.|
|accept|The owner and a separate IT member sign in separate authenticated commands. Check the order, shipment and fixture invoice before finance review.|
|approve, pay|Finance signs the matched payable with a current pay mandate. The signer requests payment against that approval. Revalidation includes the amount, account reference, currency, vendor, invoice, item and quantity.|
|withdraw|The requester can fence a prepared write. With an outstanding PO, compensation cancels it before releasing the local hold. Unknown writes must first be reconciled. A paid case cannot be withdrawn.|
|resolve|An independent reconciler handles payment and an operator handles orders and compensation. Supply the current revision, digest and reason. The service looks up the original key. It accepts no caller-provided success flag or receipt.|

## Recovery

The case row serializes mutations. Each native effect has a service execution, visit, task and scoped operation key. There is no worker dispatch or ordinary lease retry. The intent, transaction digest, provider, deadline and key are durable before submission. A separate commit fences the operation as UNKNOWN_OUTCOME. The fixture writes one immutable provider record per key independently of SQL. A matching authoritative receipt, task completion, history and case transition commit together.

A missing or conflicting record leaves the operation unresolved. A scheduler sweep reports an abandoned reservation after one minute. Only explicit non-execution or a local pre-send block permits an authorized reissue under the same key after revalidation. A refused cancellation retains the budget. Confirmed cancellation records a distinct local release operation. Inspect wf.incident, wf.purchase_event, wf.effects and wf.history under the authorized scope. Alerts reference the incident through the notification outbox.

## Scope and reproduction

Run `tests/integration.sh -v -run '^Test(T2[345]|ProviderCommitCrash|ConcurrentAdapters|RevokeBeforeSubmit|WithdrawalBeforeSubmit)$'` from the repository root. The script uses disposable PostgreSQL, S3-compatible storage, synthetic sessions and temporary provider directories. The subprocess tests use the same durable provider directory across adapter restarts.

This native domain service covers one complete three-server shipment, one provider-generated invoice and installment 1. The fixture has no supplementary review triggers. The hold is case-local. Partial performance, budget sharing, dynamic sourcing, delegated baseline reviews, independent invoice ingestion and the complete procurement graph are outside this slice. Native releases are created internally. The generic compiler does not grant authors direct ERP access.
