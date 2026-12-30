# B01 and B05 · Identity, publication and HTTP

## Authentication and permissions

Inherit the frozen provider-independent identity contract. Support a configured OIDC browser flow with PKCE and authenticated service credentials. Verify issuer, audience, time, signature, binding and current membership before policy evaluation. Service callers require both a verified certificate and an access token. For mixed OpenAPI operations, enforce the additional certificate requirement after principal classification. Never derive principal kind from a client header or permit a certificate-only identity. Browser sessions must enforce origin and CSRF checks. No default external identity product is assumed.

Treat the authenticated issuer and stable subject pair as an input to verified mapping. Linking by display name or email is forbidden. Resolve tenant, namespace, effective permissions, delegated and acting identities and current directory revision for every protected action. Missing or contradictory membership denies access. A required directory outage yields 503 without mutation. A client can never set its own actor, manager, privileges, budget or approval evidence. Revocations take effect at the next authorization barrier even when a previous decision was cached.

contracts/authority.json lists exact paths, methods, names and permissions. Require the named permission plus the following object predicates. Default deny. Scope visibility precedes conflict disclosure.

| Operation | Additional predicate |
|---|---|
| compile | Authorized dependency metadata only. No publication or charge |
| publish | Verified independent publisher, trusted author provenance and namespace approval |
| deploy | Approved environment operator, distinct from author and publisher |
| start | Active deployment and release, permitted input, service or human starter with case creation rights |
| browse, case_get | Requester, assigned participant or authorized case reader. Filter fields per purpose |
| case_command | Owner or operator for permitted action. Correction belongs to the authorized originator |
| signal | Named source and declared ordinary wait |
| assert_fact | Pinned service identity, assertion issuer and purpose |
| inbox, task_get | Eligible principal, active delegate or explicitly scoped oversight |
| task_command | Current seat predicate. Reassignment additionally requires m2.reassign |
| evaluate | Readable table and permitted input, no durable graph change |
| session_get | Scoped owner or authorized observer with redaction |
| session_command | Authorized operator. Review requires independent m2.review and exact pending proposal |
| budget_get, fund | Portfolio owner or delegated finance administrator within a preapproved ceiling |
| govern | Independent policy operator with a recorded reason. Enabling after quarantine requires second-person evidence |

## HTTP contract

Use UTF-8 JSON, strict duplicate rejection, explicit UTC Z timestamps, safe integers and closed request objects. Enforce 256 KiB per command before parsing and at most 64 levels of nesting. Use digests for larger objects. Unpack artifacts through authorized scoped read tickets. All routes are rooted at /m2/v1/tenants/{tenant}/namespaces/{namespace}. The OpenAPI operationId is the receipt operation. Self-contained request and response examples in the document illustrate shape. Resolve all route identities against contracts/authority.json.

For mutation require Idempotency-Key with 1–128 ASCII letters, digits, underscore or hyphen. Serialize by scope, effective actor, operation, canonical path and key. Use H(body) as command digest. Bind the expanded target independently in the receipt key as defined in privacy.md. Reauthorize before receipt replay. An identical replay returns the recorded 200 response without a second version change, even when the original expectedVersion is now stale. A changed digest returns 409 key_reuse. For a fresh key compare expectedVersion under lock. For deployment compare expectedGeneration, initially zero. Publish, fund and start use immutable unique identities. One successful creation returns resource version 1. A duplicate business key under a different key does not start a second case.

Commit the receipt with its mutation. Never cache transient authority failures. Store irreversible command identities beyond ordinary response retention, retaining minimal protected tombstones under the applicable hold policy. A pending receipt means the durable intent exists, while the external outcome remains unknown. Read operations and compile/evaluate have no idempotency key and emit no graph event. Each durable input delivery gets its own nonce in addition to the transport receipt.

Use opaque signed cursors bound to scope, caller, filters, ordering and a five-minute expiry. Fetch at most 100 visible objects, default 25. Sort inbox by due then task ID, case lists by ID. Continue strictly after the last position. Recheck visibility on every page. Return null at exhaustion. No count or cursor discloses hidden records.

Validate malformed envelope, authentication, visibility, permission, replay, version, state, semantic data and quota in that order after size checks. Return the exact problem reason and pointer, using the empty string for document-wide errors. Return 404 for invisible IDs and 403 for visible unauthorized actions. Return 409 for conflicts, 410 for expired invitations or cursors, 422 for invalid bindings, 429 for temporary admission limits and 503 for unavailable required authority. Retry only a retryable response with the original key and exponential backoff. A permanent budget exhaustion requires a new authorized disposition.

## Release lifecycle

The author submits a draft. Compile against exact catalogs. Reproduce source and IR hashes before independent review. The publisher signs and submits the immutable release after verification and approval. An independent deployer activates an environment generation. A publisher cannot deploy its own release. Maintain draft and review evidence outside the immutable release table. Store only a fully verified published artifact in releases. Reject an incompatible change under the same name and version. Model, prompt, tokenizer, tool, price, input/output schemas, case and child dependency digests are transitively pinned. A missing pin, untrusted image or failed policy check blocks deployment.

Deprecated releases decline new pins. Retire after active pins drain. Revocation denies new starts, claims, paid calls and protected sends. Quarantine invalid images and alert. Recheck authority when resuming. Preserve outstanding obligations and old readers. Deployment rollback selects a previously verified release in a higher generation for new cases. No live case migration is specified.

## Offline signature profile

H(x) is sha256: followed by lowercase hex SHA-256 of RFC 8785 canonical UTF-8 JSON. Test examples use detached EdDSA JWS with Ed25519 and base64url without padding. Check the protected header alg, kid and typ against a separately trusted purpose binding. Verify the original header segment, dot and encoded canonical payload. Never trust a key supplied by the request. The isolated public-keys fixture is usable only for package checks. release, release-purchase and release-bid-review are distinct scoped test purposes. assertion and matcher attest different fact sources. vote-receipt is issued by the authorized task service after commit eligibility checks. No private key ships. Live issuers require their own keys, revocation, rotation and historical verification records.

For each operation and HTTP status accept only the reason enum in contracts/errors.json and the matching OpenAPI response. An unlisted pair fails conformance.

## 0.5.2 integration

The additional twelve operation predicates, resource mapping, filters and pagination are mandatory in queries.md. Explicitly check each route permission in contracts/authority.json.
