# Signed Domain Pack execution · 0.16.0

After migration 022 use [ADR-007](pack-provenance-0.17.0.md) for new
registrations, approvals and supervised cleanup. The approval command
below applies only to 021 databases. Retain the revocation command.

## ADR-006 · Authorize one publisher in a dedicated workflow namespace

Accepted for local integration. Developers own a pure task and its image.
The platform owns scheduling, identity, scope, leases, result acceptance
and cancellation. An independent operator authenticates the publisher,
reviews the code and image, and authorizes an exact signed release.
Business operations, external writes, native adapters and agent execution
stay outside this path. The [v1 bundle](domain-packs-0.15.0.md) remains
unchanged. The new envelope has its own version and worker identity.

### Developer handoff

1. Implement `/task` in a native-architecture Linux image. See the
   [inspection example](../../examples/inspection/isolated/main.go).
   Read one UTF-8 JSON object from stdin and write one object to stdout.
   Supply every declared port exactly once. Values are nonempty strings
   without NUL or booleans. Extra fields, nesting, duplicate names and
   trailing data fail. Exit zero. Keep input, stdout and stderr each
   within 64 KiB. Do not emit diagnostics containing task data.
2. Supply the canonical bundle bytes from `Bundle.Encode`. For each
   distinct `uses` across all editions, bind the exact local Linux
   image ID from `docker image inspect --format '{{.Id}}' IMAGE`.
   This is a Docker configuration digest of the form `sha256:<64 hex>`.
   A tag or remote registry manifest digest cannot substitute for it.
3. Construct [pack.Release](../../sdk/go/pack/release.go) as below.
   The approved signer signs the exact bytes from `Message()` with
   Ed25519. Check every error. Keep the private key off the host.

```go
r := pack.Release{
    API: pack.ReleaseVersion, Publisher: pack.Pin(publicKey),
    Tenant: tenant, Namespace: namespace, BundleSHA256: pack.Pin(bundle),
    Images: map[string]string{"inspection.check@1.0.0": imageID},
    NotBefore: start.Unix(), Expires: end.Unix(),
}
message, err := r.Message()
if err != nil { return err }
signature, err := sign(message)
if err != nil { return err }
raw, err := (pack.Envelope{Release: r, Signature: hex.EncodeToString(signature)}).Encode()
if err != nil { return err }
```

The message is `tessora.pack.release/v1`, LF and Go JSON encoding of
the release. The encoded envelope ends with one LF. Preserve these bytes.
Time is UTC Unix seconds, inclusive start and exclusive end. Operators
obtain the **raw 32-byte public key in lowercase hex** independently.
The publisher ID is SHA-256 of those 32 bytes. The permit digest is
SHA-256 of the complete encoded envelope. The bundle pin is separate.

### Operator runbook

Stop older binaries before migration. Apply through
[021](../../migrations/021_pack_permit.sql) after 020, rerun
[tenant isolation](../../deploy/tenant-isolation.sql) and verify login
bindings before starting hosts. Existing volumes require explicit migration.
Use [core install](../../deploy/core/install.psql) for fresh installations.
First admission requires a fresh workflow namespace without releases,
pack events, effects or effect series. Drain existing workflows on their
original readers and retain their evidence. The development server can
still run unsigned files in legacy namespaces with the explicit
`TESSORA_PACK_LEGACY_DEV=1` opt-in. Keep that option unset here.

For the lab server, provision scoped OIDC and a clean `acme/lab` database.
Use operator-controlled regular files. Set the following on host and
gateway, substituting the independently checked values.

```sh
export TESSORA_TENANT=acme TESSORA_NAMESPACE=lab
export TESSORA_PACK_MANAGEMENT=1 TESSORA_DOMAIN_PACK=inspection@1.0.0
export TESSORA_PACK_FILE="$BUNDLE_PATH" TESSORA_PACK_RELEASE="$ENVELOPE_PATH"
export TESSORA_PACK_SHA256="$BUNDLE_SHA256" TESSORA_PACK_PUBLISHER="$PUBLIC_KEY_HEX"
go build -o ./pack-worker ./cmd/pack-worker
./pack-worker inspect inspection.check@1.0.0
```

Inspect verifies the signature, clock, scope and image map offline.
Compare its permit, publisher, pool and image to the reviewed artifacts.
Preload and independently inspect each image in the local daemon. Only
a separate authorized database operator can grant approval. Set
`PUBLISHER_SHA256` and `PERMIT_SHA256` from the verified handoff.

```sh
psql -X -v action=approve -v tenant=acme -v ns=lab \
  -v publisher="$PUBLISHER_SHA256" -v digest="$PERMIT_SHA256" \
  -f deploy/pack-permit.sql
```

Provision a distinct token per printed `dp_<binding>` pool on the
host and gateway. Restrict NATS permissions to that pool's WORK consumer
info, next and ACK subjects, result publication and private inbox as in
[the lab provisioner](../../cmd/server/provision.go). Keep the exact token
bytes in a protected file with no trailing newline. Start the managed
host with the reviewed catalog. Provide local loopback HTTP and NATS
endpoints in the gateway's trusted namespace. Start a separate supervised
`./pack-worker watch` service on each execution daemon before accepting
tasks. Run one gateway per task.

```sh
export TESSORA_PACK_SESSION_FILE="$POOL_SESSION_PATH"
export TESSORA_PACK_API=http://127.0.0.1:8080 TESSORA_PACK_BROKER=nats://127.0.0.1:4222
./pack-worker run inspection.check@1.0.0
```

Only the trusted gateway and cleanup service may access the dedicated
local Docker socket. Docker access is privileged. Protect the binary,
PATH, host clock and daemon. Never give publishers shell or daemon access.
The gateway uses an empty Docker configuration, disables pulls, networking
and health checks, and requires a read-only root, no volumes, dropped
capabilities, no new privileges, UID/GID 65534, 0.5 CPU, 64 MiB memory
and 32 PIDs. It uses a deadline of at most 20 seconds bounded by expiry.
The gateway polls readiness during execution and removes the container
on return. A deadline label set at creation lets the watcher remove
expired containers after a crash. Monitor cleanup failures, restart the
watcher on failure and use `./pack-worker reap` for a manual sweep.
Loss of the daemon or watcher can delay cleanup.

### Revocation and renewal

```sh
psql -X -v action=revoke -v tenant=acme -v ns=lab \
  -v publisher="$PUBLISHER_SHA256" -v digest="$PERMIT_SHA256" \
  -f deploy/pack-permit.sql
```

Verify commit. A missing target or lock timeout fails the command.
First enrollment serializes with the pack reader lock. Scoped operations
lock the permit before checking database time and before reading cached
receipts. An earlier admitted transaction may finish before revocation.
After commit the old permit cannot authorize new work or queued results.
The loaded matching host retains operator run reads and cancellation.
A retained permit row also blocks unsigned fallback after revocation.

One permit may be active. Revoke before approving a new signed window
and restart with the matching envelope. Plan a pause during the change.
Renewing identical code preserves its binding. Changing a task or image
changes the worker pool and workflow lock. Retain pinned readers for old
work. A publisher key change requires a fresh namespace. There is no
automatic transfer of old runs or trust.

### Reproduce locally

With the Go modules, Docker images, OpenSSL and nats-server available locally,
run from the repository root on a disposable daemon.

```sh
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
TESSORA_TEST_CORE=1 TESSORA_LOAD=target TESSORA_TEST_TMPFS=1 sh tests/integration.sh -race -v -run '^TestIndependentPack$'
TESSORA_TEST_TMPFS=1 sh tests/integration.sh -timeout 7m -v
```

The [signed test](../../internal/transport/signed_pack_test.go) uses an
ephemeral signer, PostgreSQL, JetStream, a test HTTP host and the gateway
binary. The orphan test kills a launcher and exercises targeted cleanup.
These checks cover a controlled local deployment. Production OIDC,
watcher supervision, publisher vetting, supply-chain provenance and
hostile multi-tenant containment require separate operational evidence.
See [the evidence record](../backlog.md) for measured results.
