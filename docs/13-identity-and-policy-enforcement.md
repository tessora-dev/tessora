# Identity and policy enforcement

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [identity-contract](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/identity-contract.md), [authorization](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authorization.md), [security](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/security.md), [identity API](../spec/tessora-0.6.1/spec/docs/identity-api.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

Authenticate people by OIDC authorization code with PKCE. Verify issuer, audience, signature, expiry, state and nonce. Map issuer plus subject to an internal principal. Bind a secure HTTP-only session with CSRF protection. Never accept a caller-supplied actor, role or tenant as proof. Use an invitation bound to the intended external principal, resource and expiry for guest onboarding.

## Enforcement points
|Boundary|Required decision|
|---|---|
|API and channel adapters|Read, claim, decide and download separately. Resolve actor from a verified session or scoped exchange.|
|Publish|Actor can bind each credential and run-as account. Independent production publisher signs the release digest.|
|Scheduler|Intersect approved workflow grant, current policy, delegated scope, tool restrictions and resource attributes. Caller-mode also intersects caller rights.|
|Worker|Exchange projected Kubernetes identity and public NKey for short-lived scoped NATS access. Bind pool, deployment and allowed subject set.|
|Broker and objects|Allow only needed fetch, ACK, reply and result subjects. Check artifact or credential use at the broker service per task.|
|Telemetry|Project log, payload, trace, audit and cost fields independently. Restrict direct backend access.|

## Revocation and cross-namespace use
Default deny. Load current relationships, monetary delegation, actor status and policy revision before sensitive commits. Reject stale policy versions. Fail closed when required evidence is unavailable. Bound grants by attempt, audience, expiry and resource handles. Cross-namespace capabilities require an export from the owner, matching import and approved data classification. Record execution, provider and billing namespaces separately.

## Channel adapters

Reuse the Principal and scoped signing pattern through a versioned adapter. The card carries a task reference and display summary. Open a short-lived action session and re-read the task. The server verifies the exact version and actor. Expose no internal dispatch subjects to chat clients.
