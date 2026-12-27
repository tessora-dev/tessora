# Domain Pack development · 0.15.0

For 0.16.0 hosts, unsigned file-based development requires
`TESSORA_PACK_LEGACY_DEV=1` in a legacy namespace. See
[signed execution](pack-execution-0.16.0.md) for the new installation path.

## ADR-005 · Public pure tasks and optional applications

Accepted for local integration. The workflow host owns identity, permissions,
release locks, events, durable waits, leases, result validation, compensation
and reconciliation. The author supplies a declarative catalog and runs their
handler in a separate worker. Only the host operator can install the bundle.
Workflow input cannot select an executable, role, connection or tenant.

[Equipment inspection](../../examples/inspection/main.go) is the reference.
Its only Tessora imports are the public SDK and pack packages. It needs no
Studio planner, model, money fields, procurement database or ERP connection.
[Maintenance](../../examples/maintenance/extension/inspect.go) and
[purchasing](../../examples/procurement/extension/award.go) also expose
pure decisions through this interface. The latter returns a role name.
It cannot assign the role, approve an order or submit a payment.

## Build and validate locally

Run from the repository root with cached Go dependencies and shasum.

```sh
set -eu
out=$(mktemp -d)/inspection
sh tests/independent-pack.sh "$out"
export TESSORA_PACK_FILE="$out/pack.json"
export TESSORA_PACK_SHA256=$(shasum -a 256 "$TESSORA_PACK_FILE" | cut -d' ' -f1)
export TESSORA_DOMAIN_PACK=inspection@1.0.0
"$out/tessora" validate examples/inspection/check.yaml
"$out/inspection" pool
```

The script creates module `developer.invalid/inspection` using a local Go
module replacement. It builds a separate worker and runs a negative pin check.
Computing a pin from local output here tests reproducibility. Deployment
requires an independently approved digest and reviewed worker binary.

## Author contract

Use [pack.Bundle.Encode](../../sdk/go/pack/pack.go) to generate
`tessora.pack/v1`. Parse requires the exact bytes including final LF.
A bundle has one ID, 1–16 editions, up to 32 tasks per edition, up to
64 distinct tasks and a 256 KiB limit. The first edition is the default
for a bare ID. Each task is named `owner.operation@major.minor.patch`.
Use lowercase names beginning with a letter, up to 31 characters,
with digits and underscores allowed after the first letter. A task must
declare `pure` and 1–32 required fields on each side. Types are boolean
or nonempty string. Unlisted fields are rejected. See the
[workflow](../../examples/inspection/check.yaml) for input and output paths.

Bind a context-aware handler with `sdk.Worker.WithTask`. Return only the
declared output object or an error. Honor cancellation and never perform
external writes. The scheduler routes by the SHA-256 of the task declaration.
Change the task version whenever semantics change. The digest covers the
contract, so independently pin the executable too. An undeclared task has
no default worker. A failed handler reports failure with an empty object.
A lost lease cannot authorize a result.

## Operate the development host

1. For a fresh empty database, run `psql -X -v ON_ERROR_STOP=1 -f deploy/core/install.psql`
   as the migration owner. This selects core versions of 003, 004 and 007.
   Apply [login isolation](../../deploy/tenant-isolation.sql) after the schema,
   bind the runtime login to its tenant and namespace and verify readiness.
   Keep existing databases on their original migration line. Never replay the
   fresh installer against an existing volume.
2. Use the three variables above, scoped OIDC, `TESSORA_PACK_MANAGEMENT=1`
   and the matching tenant and namespace. The development server uses
   `acme/lab`. Use the same selection in provisioning. Pre-create one
   separate session volume per pool at `/<pool>` for the provisioner.
   Only expose the corresponding session to each worker. Keep API, broker and
   session delivery inside an isolated deployment. The example worker reads
   TENANT, NAMESPACE, SESSION, API and BROKER. Allow only the pool's consumer
   info, next, ACK, result subject and scoped inbox. Deny database access.
3. Have an administrator stage the edition with its manifest digest and
   current revision through [managed activation](packs-0.8.0.md).
   Start the matching host. Keep the previous task in the next edition and
   its worker available until all outstanding runs finish. The file pin,
   edition digest and task digest are distinct. The 1.1.0 edition retains
   1.0.0 and adds a second worker using the example's `worker-v11` command.
4. Retire incompatible releases and drain their runs before staging a
   rollback. To disable this example, stage 2.0.0 with an empty task list.
   Activate it, then remove obsolete worker access. Keep the historical
   package and evidence. Disabled editions cannot compile those tasks.
5. For a fresh core site adding the trusted procurement example, stop hosts,
   back up, apply [install.sql](../../examples/procurement/install.sql) once,
   reinstall login isolation and verify bindings before reopening. This adds
   authority, delegation, invitation, bid_access, purchase and purchase_event,
   and the original case/kind uniqueness rule. Resolve any conflicts before
   installation. The standard Compose lab retains the complete historical
   schema. Changing pack IDs in an existing managed namespace requires a
   migration plan. Removing data or bypassing outstanding effects is unsafe.

## Client migration and limits

New clients can generate from [core v3](../../profiles/core-v3.openapi.json)
and add [procurement](../../profiles/procurement-v3.openapi.json) or
[NewChat](../../profiles/newchat-v3.openapi.json) as needed. These profiles
partition the 43 supported legacy operations. Use the separate channel
actions for NewChat. The core client omits the optional channel header.
The profiles describe the client surface. Each deployment mounts routes
according to its configuration. The existing 1.0.0 and supported-v2 documents, wire paths
and `wf/v1` remain available. Strict legacy parity still reports the
deprecated unmounted resolveIncident operation.

The public extension runs pure tasks only. Native callbacks, SQL, application
routes, invitation checks, human policies, models and effect providers remain
operator-trusted compatibility code. Legacy financial and channel adapters
remain compiled into the lab host. A worker process alone cannot enforce
purity. Before accepting untrusted code, enforce process and filesystem
isolation, egress restrictions, resource limits, provenance and revocation.
This local SDK has no marketplace or automatic sandbox deployment.
Recovery of generic provider inventory remains fenced.

## Reproduce acceptance

Use a clean shell without the example selection exported, local Docker,
nats-server and the dependencies of the integration suite.

```sh
python3 -B tests/core_profile.py
go test -race ./sdk/go/... ./internal/domainpack ./examples/packs
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

The targeted run uses a login-bound clone of the core database and installs
the optional overlay on the original core database for five regression tests.
The independent test drives real PostgreSQL, JetStream and HTTP worker claims.
The test harness orchestrates the store directly for publication and staging.
It does not certify a production OIDC deployment or an independent publisher.
