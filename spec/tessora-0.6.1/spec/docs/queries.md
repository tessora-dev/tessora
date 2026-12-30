# Query and identity contracts · D52-11–16

**Decision 052-03.** The canonical route list is contracts/authority.json. Use /m2/v1/tenants/{tenant}/namespaces/{namespace} before all paths. Workloads require verified peer binding and bearer even on mixed routes. Commands in this chapter require a human, fresh MFA, current permission and Idempotency-Key. Service credentials are resolved internally. No direct SQL access is exposed to callers.

| Operation | SQL group | Visible information and policy |
|---|---|---|
| scope_get, scope_change | registry | Scoped administrator only. First enrollment also needs the independent provisioning grant |
| policy_get | registry | Authorized policy reader. Highest version for the exact digest, including disabled heads |
| release_get | registry | Authorized release reader. Digest, name and state only |
| deployment_get | registry | Deployment reader. Highest generation, active or otherwise |
| journal_read | audit | Authorized case investigator. Ordered headers and commitments only |
| timeline_read | case | Visible case participant with timeline permission. Category and time only |
| turns_read | agent | Session investigator. Ordinal, epoch and state, never prompts or tool arguments |
| postings_read | metering | Portfolio investigator on the requested budget. Exclude sibling allocations |
| liability_get | metering | Authorized investigator, masked evidence reference and current state |
| liability_resolve | metering | Action duties in settlement.md |
| audit_read | audit | Scoped compliance reader with purpose grant. No raw claims, identity graph or prompt bytes |

Require the exact m2 operation permission as well as these resource checks. Resolve a case-access proof before the audit reader opens its scoped connection. Return 404 for absent or invisible resources, 403 for insufficient action permission within a visible scope. On mixed routes the two advertised security alternatives describe human bearer and service bearer plus peer. Enforce that distinction after authenticating the principal. A database role alone never grants request authority.

Policy writers obtain expectedVersion from policy_get. The registry provisions each new signed policy digest as disabled version 1 in the publication transaction, once per scope. Require authenticated publisher, immutable review evidence and the exclusive barrier. Reuse the existing head on later publications. The govern command only updates an existing head and requires expectedVersion ≥ 1. An invisible response cannot initialize a policy. Stale policy writes return 409 stale_version. A deployment command uses expectedGeneration. Every new read uses a consistent statement snapshot with live authorization and Cache-Control no-store. No cache may supply an execution grant. Redact evidence by omission of inaccessible rows before pagination. Preserve original sequence numbers for visible journal records. Compute hash over the canonical original record excluding SQL writer metadata and bodyDigest over its body. Timeline maps Task and Vote events to task, Session and Turn events to agent, Decision and Route events to decision, external effect and Bridge events to integration, and other visible events to case.

## Collections

All collection reads accept limit 1–100, default 25, and an opaque cursor. Sort ascending. Cases by ID, tasks by due then ID, journal and timeline by seq, turns by ordinal, postings by version and audit by at_time then id. Apply explicit bytewise ordering to identifiers. Use strict keyset continuation. Bind a signed cursor to issuer and effective subject, tenant, namespace, collection, path, canonical filters, ordering, last tuple, authorization revision and expiry at five minutes. Reject malformed, repeated, unknown or mismatched parameters with 400 malformed. Return 410 expired for an expired valid cursor. Check access anew, including on expiry and replay. A revoked viewer gets no further rows. Never reveal a hidden row count. Each page sees current data. Inserts behind a cursor require restarting the scan. This is not an audit snapshot export.

Browse filters are exact state, businessKey and release. Inbox filters are exact state and exclusive UTC dueBefore. Combine supplied predicates using AND. Apply authenticated seat visibility before the limit. Never support caller-controlled SQL sort, wildcard or arbitrary assignee impersonation. For the pilot, assignee scope derives from the actor. Cap each scan at 1,000 examined candidates and two seconds. Return 429 quota on exhaustion when page completeness cannot be determined. Do not return a misleading empty result. Use scoped indexes and monitor buffers per visible item.

## Enterprise identifiers

case-start.id is a compact internal token. businessKey is immutable, case-sensitive ASCII of 1–128 characters. externalReference is optional, opaque and limited to 256 characters. Both begin with a letter or digit and permit letters, digits, dot, slash, colon, underscore and hyphen thereafter. Do not normalize, trim or case-fold. In a query decode once and reject invalid encoding. Never interpret these strings as paths. Enforce exact business-key uniqueness within (tenant, namespace). After authorized receipt replay, a new command colliding on that key returns 409 generation_conflict. A duplicate command key with changed content returns 409 key_reuse. The procurement case ID remains pr1. Its businessKey is PR-2026-001. The display string and the lookup value now agree.

Reject inputs with expires ≤ received at insertion. Consumption requires received ≤ now < expires. Every delegated seat needs an immutable delegation-proof row in the same transaction as the task update, referencing the resulting version. Under the task lock require the original current principal, an unvoted seat, one independent eligible recipient and a live interval. Validate exclusion rules across all active seats, principals, delegates and recorded votes. Reject self-delegation, overlapping authority, re-delegation and cycles. Release the original claim. Require the delegate to claim afresh. Revocation, supersession, expiry or reassignment invalidates the acting right without deleting audit history. Re-evaluate before voting. SQL enforces interval, principal inequality and version. Directory independence and cross-seat rules belong to the reducer.
