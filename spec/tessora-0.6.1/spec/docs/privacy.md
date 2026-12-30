# D51-12 and D51-14 · Classification and retention

## Classification boundary

The common ordered vocabulary is public, internal, confidential, restricted. Both governance and context use exactly this enumeration. A label describes sensitivity. An authorization decision also requires the deployment allowlist. The pilot admits public and internal only. Use the maximum classification over all selected sources, summaries, derived content and policy constraints. Reject unknown labels as malformed. Deny well-formed higher labels before reading or transmitting protected data. Lowering a label requires an independent signed reclassification. Never use a worker assertion to downgrade evidence.

## Receipt target

Use the exact canonical expanded HTTP path for target, even for collection routes. For example the start target in the fixture is /m2/v1/tenants/company/namespaces/demo/cases. The publish and funding targets end in /releases and /budgets. Reject encoded separators, trailing slashes, empty targets and alternative spellings. Exclude host and query. Never use null. The effective subject, operation and scoped path remain part of the primary key. Request hash is H(body). Use the same authenticated identity on replay. Deny a mismatched digest. Retain a non-reusable identity tombstone beyond response redaction.

## Lifecycle and holds

Minimize on entry. Store person references as scoped opaque aliases. Keep names, readable forms, prompt content, provider statements and alias mappings encrypted in the owning evidence store. Store only the authorized minimal response, signed commitments and alias references in receipts. A digest is still sensitive when it can be linked to a person. Restrict audit and backups accordingly.

| Class | Pilot target | Protection |
|---|---|---|
| Prompt, context and model response bytes | Earliest of consent expiry, profile retainDays and 30 days from capture | Artifact and active dispute holds |
| Identity links, form bytes and seat references | 30 days after case closure unless a shorter policy applies | Identity hold or unresolved signatory obligation |
| Usage and approval evidence | Approved accounting or audit schedule set before admission | Usage or audit holds and unresolved settlement |
| Command response | Until replay and dispute horizons close | Keep scoped idempotency tombstone. Never permit a second paid action |

An independently authorized privacy officer uses the registry service to create and release privacy_holds. Bind evidence to scope, case, classes and legal purpose. Serialize placement and release exclusively on H(["privacy",tenant,namespace,caseId]). A disposal task acquires shared mode before a fresh READ COMMITTED snapshot. Respect overlapping and inherited holds. Rollback grants no coverage. Never imply retroactive preservation. Missing authority, unknown policy, unresolved obligation or uncertain hold status blocks destructive activity.

A future isolated custodian must inventory object versions, replicas, queues, search indexes, caches and restores, quarantine expired bytes, recheck under lock, remove or crypto-erase only authorized material, then commit an immutable disposal proof with item digests, counts, hold decision, actor and time. Reapply tombstones before restored data becomes readable. On partial failure keep the item restricted and resume the same disposal key. Detect policy conflicts before admission and alert on missed retention deadlines. A required legal hold overrides ordinary disposal only under recorded authority.

The reference DDL protects hold existence and release, and grants no service DELETE. It does not ship a purge executor, external key vault or anonymization migration. A real-person pilot is blocked until the custodian, database pseudonymization, restore and disposal timing controls are independently proven. Use synthetic data only.

## 0.5.2 integration

Liability and delegation evidence inherit restricted audit retention. An unresolved charge or active investigation blocks erasure. Public timeline access never discloses the evidence bytes.
