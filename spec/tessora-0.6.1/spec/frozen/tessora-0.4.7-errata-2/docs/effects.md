# Generic effects and domain extensions

## Ownership and dependency direction

The Go kernel schedules a capability by digest. It never imports an extension or deserializes its application-specific arguments. The effect service owns the ledger and checks canonical commitments. A scoped resolver attests the resource binding. A separately deployed adapter validates application schemas and invokes the provider using credentials available only to that adapter. Application adapters cannot write the ledger, issue their own approvals or grant claims. Treat remote evidence as untrusted until verified against the registered adapter and provider identity.

| Surface | Core responsibility | Extension responsibility |
|---|---|---|
| Registry | Verify immutable signed manifest, provenance, permissions and dependency closure | Publish closed input and output schemas, action, authority, adapter and resolver digests |
| Resource | Scope, version, opaque binding digest and enabled flag | Derive the binding from authoritative application state and publish a higher revision on change |
| Authorization | Verify issuer, actor separation, expiry, target and one-use reservation | Supply approved policy, required roles and domain-specific eligibility |
| Persistence | Stable operation key, state, evidence digest and recovery | Private schema, payload, provider references and optional API |
| Editor and agents | Show permitted typed ports and validate the same DSL | Supply names, descriptions and immutable metadata. Never inject executable code into a workflow |

Publish under an independent registry role. Verify signed-extension with protected typ extension. Resolve extension-manifest by H(payload). H is SHA-256 over RFC 8785 JSON, lowercase hex prefixed by sha256:. Pin the manifest digest in the signed release policies map under the invocation node ID for each protected invocation. Pin the signed policy digest inside the manifest and match the resolved capability policy. Reject missing schemas, mutable tags, unknown fields, permission escalation, cyclic dependency, incompatible type or revoked signer. Validate the exact input and output documents against the pinned schemas before dispatch and promotion. Install private tables separately with dedicated credentials. No extension DDL may alter a core table. Disable new starts and drain outstanding work before uninstall. Preserve all pinned versions and verifiers for unresolved operations. A new revision requires an explicit new release.

## Identity and evidence

Use protected for a policy-gated write in the capability effect enum. Resolve the application category through its pinned extension. The existing task node references a capability with a declared write effect. There is no additional workflow node type. The operational entry point is the generic begin command. The Runtime carries the signed task grant on NATS. An authenticated service resolves the committed authorization and assertion by reference. Caller-provided permissions, provider results or resource state never confer authority.

| Commitment | Canonical preimage |
|---|---|
| argumentsDigest | Exact validated arguments object |
| operationKey | [tenant, authority, subject, action, unit] |
| intentDigest | Complete effect-intent object, including extension digest and resource precondition |
| assertion binding | [tenant, namespace, run, caseId, waitId, node, generation, name, payloadDigest, schemaDigest, intentDigest] |
| approval target | [tenant, namespace, caseId, run, operationKey, intentDigest, H(signed assertion envelope), policy digest, expires] |

Identifiers are opaque tokens except the dotted action. Upstream issuance maps one tenant, authority and subject to exactly one owning namespace in subject_authority. The ledger stores subject in subject_id, intentDigest in intent and the precondition in resource, resource_revision and binding. Never include session, task epoch, dispatcher or retry in operationKey. Changed content under an existing key yields 409 target_changed. The approval target binds one immutable intent and one verified assertion. The assertion payload is stored by digest outside history. Resolve and validate it before consuming the exact named wait. Signals cannot satisfy trusted waits. The issuer and event ID identify a single assertion. Current policy, independent actor, valid decision, MFA age, scope, expiry and target are checked again under lock. Preserve signed evidence in authorization_evidence. Authorization to invoke a handler never authorizes an unrelated external write.

## Ordering and external uncertainty

1. Verify caller and current grant, capability, digest closure and permission. Reject unapproved assertion sources or mismatched waits. Recompute all commitments. Take the locks in operations.md. Check the active task, run, holder and live epoch. In one transaction create or read PENDING, reserve one authorization and acquire EXECUTING by version comparison. The database consumes the grant on acquisition. Only the transaction winner may dispatch after commit. A receipt replay never grants a second dispatch.
2. Require one versioned aggregate resource for this profile. A resolver combining multiple inputs must publish one authoritative revision over the complete dependency set. For local publication, update resource_heads under the same transaction as the domain change. A trigger reads the matching enabled revision and exact binding FOR SHARE at both PENDING and EXECUTING. A newer publication conflicts with this lock. Missing, stale or disabled returns 409 precondition_failed and no dispatch. Never silently refresh an approved revision.
3. The commit authorizes a dispatch at that serialization point. It cannot make a later remote write atomic with a local revocation. If the application requires validity at the actual remote write, require an adapter enforcing a conditional write or atomic reservation against the provider's authoritative revision. Reject that profile if unavailable. Never hold a SQL lock during network I/O.
4. Store definitive success as CONFIRMED with verifiable evidence. On timeout or lost reply mark UNKNOWN and move to RECONCILING. For keyed_lookup, look up the original key and check intent and receipt. For single_attempt, prohibit automatic resubmission and request authoritative evidence or manual review. Absence alone is inconclusive. MANUAL_REVIEW requires independent resolution evidence. Only definitive failure allows FAILED. Only authorized retry permits FAILED to PENDING with a fresh grant for the same immutable intent. A confirmed operation is terminal.
5. Import consecutive effect events before promoting a result. Preserve the original attempt association on late recovery. A stale result remains fenced. Compensation is a distinct authorized effect with its own stable key and evidence referencing the confirmed original. Never erase or reverse a ledger entry in place. An irreversible action may require human disposition instead.

Follow conformance.md for the complete compilation and execution trace. For a self-contained test use examples/extension-manifest.json, input-schema.json, output-schema.json, effect-begin.json, operation.json, assertion.json and signed-approval.json. The test resolver binds H(["article1",3,"ready"]). Use a fake adapter with a persistent operation counter, suppress the first success reply and recover by lookup. Require one invocation, one confirmed receipt and one graph advancement. The signed test credentials do not activate a live profile.


## Frozen core addendum

Follow recovery.md for the policy snapshot, bounded lookup and independent adoption transaction. A confirmed key can never return to dispatch. Evidence recovery remains possible after authority to submit results expires.
