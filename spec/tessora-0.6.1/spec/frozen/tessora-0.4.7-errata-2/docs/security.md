# Identity, agents and supply chain

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


## Trust contract

Authenticate browser sessions with OIDC authorization code and PKCE. Validate issuer, key, signature, audience, expiry, subject and tenant membership. Apply the [identity integration contract](identity-contract.md) to derive a request-scoped principal under Tessora policy before use. The schema describes resolved internal identity. Raw token contents cannot select a namespace. For worker, service and external integrations require both the OpenAPI bearer identity and mutual TLS. Bind the certificate to the registered workload and verify membership in x-principal plus x-permission on every operation. External portals call the external route via their authenticated gateway. Actors are server-derived. Reject unexpected body identity fields and deny any authenticated mismatch.

Scope authorization is the intersection of tenant membership, namespace rights, live revocation and policy, release action, resource classification, role and task grant. An agent never inherits all user privileges. A registered image cannot self-declare greater permissions. Review current directory on approval, provider dispatch and privileged resume. No credentials in graph, logs, history payloads, NATS or LLM context.

| Principal | Permitted scope | Explicit exclusion |
|---|---|---|
| Human | Own drafts, assigned tasks, scoped oversight | No self-approval or grant editing |
| Service | Named assertion, ledger or directory operation | No arbitrary user impersonation |
| Worker | Compatible pool and granted task/epoch only | No provider credential, unrelated artifacts or arbitrary dispatch |
| Agent | Delegated tool intersection, session budget and policy | No direct tool credentials, approval, delegated elevation or publishing |
| External | Invited partner or approved integration and own objects | No trusted match or approval by ordinary notification |

## Envelope contract

Use detached compact JWS with protected alg EdDSA, Ed25519 key, registered kid, and typ fixed by the expected contract to result, release, assertion, approval, task-grant, runtime-rpc, runtime-reply, runtime-manifest, extension, worker-set or the isolated test-only fixture-bundle. The JSON wrapper has payload and jws. The middle compact segment is empty. Use RFC 8785 payload bytes with standard JWS base64url payload encoding. Reject duplicate header keys, unexpected algorithms, unknown signing roles, untrusted key locations, mismatched types, noncanonical bytes, expired or revoked authority. Resolve keys by issuer registration and key ID, with current revocation status. Preserve previous public keys for historical evidence only. Reject every test key and issuer in production. Verify the expected purpose independently of the protected header. Work messages rely on authenticated relay and broker ACLs. Only an authenticated claim conveys execution permission.

Subject and envelope tenant, namespace and worker must agree with the verified identity and task. Validate dispatch, epoch, capability digest, expiry, schema and referenced content digest before result acceptance. Enforce UTC RFC 3339 date validity and version 00 W3C trace parent with nonzero IDs. Treat trace metadata as untrusted and never use it for routing, membership or authority.

## Agent session

A session belongs to one release and run. READY → THINKING → WAITING_TOOL or WAITING_HUMAN → READY. Completion requires a typed final result. Policy, usage uncertainty and exhausted budgets produce BLOCKED. Cancellation prevents further delegation. Persist session ID, next ordinal, model actually served, prompt digest, tool catalog, allowed policy, evidence references and cost. Persist each tool invocation by session, turn and index. An observation must commit before the next turn. Keep observable actions and concise rationale only. Never store private model reasoning.

Before each model call reserve bounded prompt and output cost in integer micro-USD and tokens through tenant, namespace, run and session in stable lock order. One call ID reserves and settles once. Settle usage and release excess atomically. Unknown usage retains its hold pending reconciliation. A lower limit wins. An unbounded or substituted model, missing price revision or unauthorized provider retention policy blocks dispatch. Example limits are 64 turns, 32,000 tokens, 2,000,000 micro-USD and 15 minutes active compute. Human waits release compute. A budget increase is a separate audited command.

Persist structured proposed actions before delegation. Validate arguments, active allowlist, effective rights and trust before creating child work. Issue a single task per tool index. Agent-proposed writes pass the same effect gate. On resume read the latest durable observation, inspect pending tool and ledger status, then continue or block. No duplicate model charge or repeated tool action while disposition is unknown.

## Threat controls and required evidence

| Threat | Mandatory mitigation | Evidence |
|---|---|---|
| Cross-tenant data or subject leak | Scoped references, RLS, broker ACLs and opaque IDs | T04, C11 |
| Forged worker or replayed lease | Workload binding, expiry and fencing | T05, C02, C05 |
| Prompt injection or tool escalation | Immutable allowlist, input isolation and live policy | T21, C14 |
| Changed effect after approval | Recompute target and bind recipient revisions | T16, C03 |
| Duplicate transfer or forged delivery | Effect ledger, trusted assertions and provider lookup | T11, T12, C13 |
| Unauthorized image | Independent provenance checks, digest lock and revocation | T22, T23 |
| Artifact substitution or sensitive logging | Scoped staging, verified digest, redacted projections | C06, T32 |
| Restored stale grant | Freeze after restore and reconcile before resumption | T30, T31 |

An independent publisher must verify a signed OCI digest, signer trust, SBOM and scan evidence. Proposed pilot policy accepts SPDX JSON or CycloneDX JSON and rejects unwaived critical findings. Waivers name owner, scope, compensating controls and expiry. Emergency revocation immediately blocks new grants at the authority. Prove propagation to workers within the approved incident objective before production.

## Principal alternatives and release attribution

x-principal is an allowlist of server-resolved classes, never a user-selectable role. x-require-mtls-for is mandatory for all listed nonhuman classes. OpenAPI security alternatives describe bearer-only human and bearer-plus-mTLS service access. The server must evaluate class binding before choosing an alternative. A service token cannot enter through the human alternative. Require the operation permission and resource checks in addition to class eligibility. No other operation widens its original scope.

| Operation | Allowed classes | Required additional check |
|---|---|---|
| query | human, service | Scoped reader or approved projection service. Redact inaccessible artifacts |
| signal | external, service | Registered gateway or RFQ service named in the wait declaration, plus correlation and deadline |
| effect_status | worker, service, human | Bound task observer, audited reconciling service or scoped reviewer reader. No raw providerRef or bank data |
| decide | human only | Current seat, live mandate, matching target, independence and effective principal |

Every signed release binds issuer, publisher, author and issuedAt in its payload. Check the issuer against the configured registry trust root, resolve kid in that issuer's key history, verify signature and key validity at issue time, then check current trust and revocation. Reject future issue times. Compare author with authenticated draft history and publisher with the independent publication event. Distinct strings do not prove independence. Resolve both to effective account identities, including delegation. Reject identical actors, unknown issuers, tampering and missing provenance. Fixture identifiers are offline identities only. The signature attests the registry statement, not that real directory checks occurred.

## Credential separation

[Authorization and execution boundaries](authorization.md) defines task-grant transport, independent resolution authorization, operational callers and denial behavior. Keep identity resolution provider-neutral. In particular, an identity provider cannot issue a Tessora protected approval or turn a login role into a manual authorization. Only the scoped decision contract can do that.
