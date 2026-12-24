# B01 identity and task access

## Local verification

Run these from the repository root with Docker, OpenSSL, Go and a local `nats-server` executable. Each invocation uses fresh test data. No external identity provider or live account is needed.

```sh
tests/integration.sh -v -run '^TestT1[3-6]$'
tests/integration.sh -v
tests/m1.sh
```

The integration script runs the race detector. Its administrative database connection provisions synthetic directory records and checks durable results. Application queries use the restricted scheduler role. The OIDC test uses a TLS loopback issuer and an ephemeral signing key. The Compose scenario separately exercises the M1 worker grants.

## Deployment boundary

On a new database, apply `design/kernel.sql` and all numbered migrations in order as the migration owner. Compose does this only on first initialization. On an existing M1 installation, drain live attempts before upgrading. Apply `003_identity.sql` and `004_access.sql` once after `002_runtime.sql`. Pre-upgrade attempts lack the new grant rows, so the upgraded scheduler rejects their results and renewals. The original pure-task expiry path remains in effect.

The supplied server listens on loopback. Human endpoints are disabled until the server receives these settings. The M1 development identities stay separate. Keep the M1 control plane on loopback and expose only the human routes through a trusted HTTPS frontend.

|Setting|Meaning|
|---|---|
|`TESSORA_TENANT`, `TESSORA_NAMESPACE`|One trusted scope for this login surface. The URL namespace must match.|
|`TESSORA_OIDC_ISSUER`|Exact HTTPS issuer used for discovery and verification.|
|`TESSORA_OIDC_CLIENT_ID`|Registered authorization code client and required audience.|
|`TESSORA_OIDC_REDIRECT_URL`|Registered HTTPS callback URL ending in `/auth/callback`.|
|`TESSORA_OIDC_SECRET_FILE`|Optional mounted client secret file for a confidential client.|

Use the same settings on both schedulers. The default Compose file supplies no OIDC settings. Provision `wf.member` outside the runtime role with exact issuer and subject, actor, role, unit and manager. Directory changes increment the member revision and invalidate previous sessions. Provision mandates in `wf.authority`, direct delegations in `wf.delegation`, vendor bindings in `wf.invitation` and only authorized bid projections in `wf.bid_access`. Increment authority, delegation and invitation revisions on changes. Use one current qualifying mandate and at most one qualifying delegation per review. The fixture uses whole TWD. Missing or overlapping authority denies access.

## Login and API

1. Navigate to `GET /auth/login`. The server creates a five-minute, single-use login record and redirects to the issuer with state, nonce and a PKCE S256 challenge.
2. The callback exchanges the code and verifies the ID token. The secure HttpOnly session cookie expires at the earlier of ID token expiry and one hour. Send the callback JSON field `csrfToken` in `X-CSRF-Token` on cookie-authenticated POST requests. Never send a user-selected actor, role or tenant. A trusted adapter may instead present a previously issued opaque Tessora session as a bearer.
3. Use the paths below under `/v1/namespaces/{namespace}`. All POST requests need an `Idempotency-Key`. The JSON shapes are in `contracts/openapi.json`.

|Operation|Behavior|
|---|---|
|`GET /human-tasks`, `GET /human-tasks/{id}`|Read eligible tasks, allowed actions, revision, evidence digest and the projected request.|
|`POST /human-tasks/{id}/claim`|Submit the current revision to claim pending buyer work. Direct manager assignments start claimed.|
|`POST /human-tasks/{id}/action-sessions`|Submit revision, action and evidence digest. With `TESSORA_CHAT_ADAPTER=newchat`, NewChat passes the resulting session ID in `NewChat-Session` on the matching claim or decision with the same signed-in identity. It expires within two minutes.|
|`POST /human-tasks/{id}/decisions`|Submit revision, evidenceDigest, action, comment and fields. The B01 reviews support `approve` with empty fields. Re-read after claiming. A stale revision or changed digest returns 409.|
|`GET /rfqs/{rfq}/bids/{id}`|Return the invited vendor's own projection before closing.|
|`GET /artifacts/{id}`, `GET /read-handles/{id}`|Issue and resolve a session-bound proxy handle valid for at most one minute. Resolution rechecks membership, invitation and expiry. No object storage URL is issued.|

`Store.OpenHuman` accepts a trusted visit assignment and resolves the requester relationship. There is no client-facing task creation or identity provisioning endpoint. The B01 tests supply visit references directly. Case documents and object bytes belong to B02. Human graph execution, reminders and escalations belong to B03. A recorded decision preserves authenticated application evidence. Regulated digital signatures require separate provisioning.
