# B02 case evidence

## Setup and checks

Apply `migrations/005_evidence.sql` as the migration owner after 004. Fresh Compose deployments initialize the schema and a private SeaweedFS S3 service automatically. Existing volumes need the migration applied separately. The development provisioner writes the S3 credential to the server and storage volumes. Workers have neither volume. The lab endpoint is `objects:8333`. Other configured `TESSORA_S3_ENDPOINT` addresses use TLS and require the provisioned broker credential and permission to access the `tessora-evidence` bucket.

Enable the [B01 login surface](b01-access.md) to use the case API. Its scheduler sweeps the configured tenant and namespace on startup and hourly. No ambient scan of other tenants is performed. The integration tests use temporary PostgreSQL and SeaweedFS containers with generated secrets, synthetic users and an injected UTC clock.

```sh
tests/integration.sh -v -run '^TestT1[78]$'
tests/integration.sh -v
```

## Requester submission

Use the namespace prefix and authentication rules from B01. POST operations require an idempotency key. Cookie clients send the CSRF header for PUT as well. The initial content policy permits one nonempty UTF-8 plain text object up to 1 MiB per grant. The requester and fixture manager roles may submit their own cases. The storage broker selects a random immutable key for each attempt. The object version in the API identifies that key.

1. POST `/upload-grants` with an empty object for a grant lasting at most ten minutes.
2. POST `/artifacts/staging` with grantId, media, size in bytes and lowercase sha256. Retain artifactId, handle and objectVersion.
3. PUT the bytes to `/uploads/{handle}` with Content-Type `text/plain`. The service checks the size, media policy and digest before writing. A retry can only repeat the original content.
4. POST `/artifacts/{artifactId}/commit` with grantId, objectVersion, digest and revision 1. Verification reads the bytes back. The resulting VERIFIED receipt grants no download permission.
5. POST `/cases` with businessKey and initialDocumentId set to the verified artifact ID. To correct it, repeat the upload steps and POST `/cases/{id}/documents` with kind `request`, artifactId and current case revision. Acceptance publishes the object, appends an immutable document and changes the head in one SQL transaction. A correction records lineage and invalidates decisions based on the superseded document. Stale submissions return 409.

GET `/cases/{id}` resolves the owner's original input and current request. For a case-linked human task, pass CaseID through the trusted OpenHuman interface. The store binds the current requester, document, object version and digest under lock. The reviewer sees only that task's source. Replacing the head invalidates earlier cards and reviewer handles. Authorized clients can GET `/artifacts/{id}` then GET `/downloads/{handle}` within one minute in the same session. Missing or changed bytes block the operation and produce a MISSING_EVIDENCE incident. The B01 vendor projection API retains its own invitation checks.

## Retention

Unpublished objects are eligible 24 hours after staging. Active cases, case and artifact holds, active read grants and explicit artifact_root rows retain bytes and their ancestors. Use scoped roots for active runs, investigations, release fixtures and legal holds. Closed cases stay protected until an explicit retain_until deadline. Set this according to deployed policy. The synthetic closed-case test uses 90 days. No default finance purge is enabled.

The sweep checks ownership twice, locks each candidate, marks it DELETING, and removes its exact S3 key before writing the tombstone. A later pass retries interrupted deletion. Historical metadata remains queryable. The B02 profile covers requester submissions and single-head request corrections. The two pure M1 workers have no artifact-write privileges. Workflow-driven human visits and additional document producers require their own profile integration.
