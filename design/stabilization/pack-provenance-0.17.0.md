# Register developers and approve build evidence · 0.17.0

## ADR-007 · Separate developer, builder and operator duties

Accepted for local integration. A pure task runs under an approved identity.
The developer signs the exact release. An independent builder signs a
statement binding the exact source archive to that signed release, including
the complete mapping of task names to local Linux image IDs. An operator
checks both identities, verifies the source and approves the statement in
one tenant and namespace. No publisher, worker or builder gets a database
login through this protocol.

The [0.16.0 release and isolation contract](pack-execution-0.16.0.md)
still defines the bundle, Docker restrictions and gateway. Its new
approval and watcher instructions are superseded below. A registration
reference is a pointer to operator evidence. It cannot authenticate a
person. Independent control of the two keys and approval account is an
operational requirement. An attestation records a builder's assertion.
Reproducibility, dependency integrity and builder security require
separate review.

### Upgrade and compatibility

1. Stop all old hosts and writers. Do not mix binaries. Back up the
   database, apply migrations through [022](../../migrations/022_pack_publisher.sql)
   under the 021 table owner and rerun [login isolation](../../deploy/tenant-isolation.sql)
   with the deployment owner. Preserve existing login bindings. Existing
   Compose volumes need this explicit migration.
2. Approval rows carried over from 021 keep their original digest and
   remain readable until expiry or revocation. New approval inserts
   require build evidence. Plan to drain existing work before expiry.
   Keep readers and evidence for earlier runs. The 021 approval script
   remains usable for individual revocation only.
3. Use a fresh workflow namespace per registration. Prior permits, pack
   events, releases or external operations prevent enrollment. An enrolled
   namespace blocks unsigned readers before its first approval and after
   retirement. Production roles need exact mappings and scoped grants.
   The bundled lab scheduler uses acme/lab. For a fresh scope with this
   fixed lab binary, use a new cell. The integration fixture exercises
   different namespaces using separate scoped sessions in sequence.

### Developer and builder

Use the existing v1 release signer. Give the independent builder the signed
release, the exact source archive and reviewed build instructions. The
builder verifies the release, builds every listed image, compares the
complete set of IDs and signs only after matching them. Use raw bytes for
all hashes. Supply the exact same source archive to the operator.

```go
b := pack.Build{
    API: pack.BuildVersion, Developer: "inspection",
    Builder: pack.Pin(builderPublicKey),
    SourceSHA256: pack.Pin(sourceArchive),
    ReleaseSHA256: pack.Pin(signedRelease),
}
message, err := b.Message()
if err != nil { return err }
signature, err := signWithBuilder(message)
if err != nil { return err }
proof, err := (pack.Attestation{
    Build: b, Signature: hex.EncodeToString(signature),
}).Encode()
if err != nil { return err }
```

The signature covers `tessora.pack.build/v1`, LF and the Go JSON encoding
of Build. The encoded proof ends with LF. The admission digest is the
SHA-256 of those exact proof bytes. The developer ID starts with a lowercase
letter and has at most 31 lowercase letters, digits or underscores.
The builder key must differ from the release key. A single archive covers
all editions. A changed release window also needs a fresh build statement.
The pool binds scope, task, developer, publisher, builder and image. An
unchanged executable can retain its pool across approval renewal.

### Operator

Obtain both public keys independently and compare their SHA-256 fingerprints
with the authenticated registration record. Use lowercase hex of the raw
32-byte public keys in the environment. Restrict the session file to the
trusted gateway. Keep the source archive at the review station.

```sh
go build -o ./pack-worker ./cmd/pack-worker
export TESSORA_TENANT=acme TESSORA_NAMESPACE=lab
export TESSORA_PACK_MANAGEMENT=1 TESSORA_DOMAIN_PACK=inspection@1.0.0
export TESSORA_PACK_FILE="$BUNDLE_PATH" TESSORA_PACK_RELEASE="$ENVELOPE_PATH"
export TESSORA_PACK_SHA256="$BUNDLE_SHA256" TESSORA_PACK_PUBLISHER="$PUBLIC_KEY_HEX"
export TESSORA_PACK_PROOF="$PROOF_PATH" TESSORA_PACK_BUILDER="$BUILDER_PUBLIC_KEY_HEX"
TESSORA_PACK_SOURCE="$SOURCE_ARCHIVE" ./pack-worker inspect inspection.check@1.0.0
```

Check the two output lines against the handoff. Require the developer,
builder fingerprint, source hash and release hash on the first line.
Legacy single-line output cannot authorize a new registration. Compare
the second line's permit, publisher fingerprint, pool and local image ID.
Repeat for each task. Preload the exact reviewed images on the dedicated
daemon. Archive the signed records and the source together.

Use the [operator script](../../deploy/pack-publisher.sql) from the
mapped approval account. Values below are reviewed identifiers or
digests. The operator needs SELECT and INSERT on the registration and
permit tables, scoped revocation UPDATE privileges and access to the
trigger checks. Keep these privileges away from the runtime.

```sh
pack_operator() {
  psql -X -v action="$1" -v tenant="$TESSORA_TENANT" -v ns="$TESSORA_NAMESPACE" \
    -v developer=inspection -v publisher="$PUBLISHER_SHA256" -v builder="$BUILDER_SHA256" \
    -v reference="$REGISTRATION_TICKET" -v digest="$PERMIT_SHA256" \
    -v source="$SOURCE_SHA256" -v release="$RELEASE_SHA256" -f deploy/pack-publisher.sql
}
pack_operator enroll
pack_operator approve
```

A reference contains 1–96 ASCII letters, digits, hyphens or underscores.
Check each command's exit status. Enrollment alone does not permit work.
A different developer or builder, missing registration or conflicting
approval fails. The host checks the exact active registration, proof and
source pins, the database clock and the permit row under lock. The SQL
operator is trusted to inspect the proof before approving. Database
triggers enforce lifecycle rules and cannot verify Ed25519 signatures.

### Deployment and removal

Start the managed host and provision pool credentials following ADR-006.
Both the gateway and host must receive the proof path and builder key.
Use the stock local endpoints only inside an isolated trusted environment.

```sh
# Separate long-running service under an OS process manager
./pack-worker supervise-watch
```

```sh
export TESSORA_PACK_API=http://127.0.0.1:8080 TESSORA_PACK_BROKER=nats://127.0.0.1:4222
export TESSORA_PACK_SESSION_FILE="$POOL_SESSION_PATH"
./pack-worker run inspection.check@1.0.0
```

The supervisor starts a separate cleanup child with only PATH. After
the first successful sweep the child prints its PID. An unexpected exit
causes a restart after one second. Monitor failed sweeps, daemon health
and parent liveness. The OS service manager must restart the supervisor
itself. A full container ID argument limits maintenance to that one
container for drills. Omit the ID for regular operation.

For renewal, revoke only the permit with the 021 script and approve a
fresh proof under the same registration. To permanently retire the
developer, call `pack_operator retire`. The registration and current permit
are revoked in one transaction. A concurrent approval either commits
before retirement and is revoked, or is refused. Work accepted before
revocation retains its history. Later queued results are refused. Revoke
old pool sessions and broker credentials separately. New keys require
new enrollment in another namespace. This creates a new identity with
independent approval. Prior proofs cannot transfer to that namespace. No run is silently moved.

### Reproduce

```sh
go test -race -count=1 ./sdk/go/pack
sh tests/upgrade_015.sh
sh tests/signed-pack.sh
```

Use disposable local services with preloaded images. The inspection fixture
uses its Go source file as the source artifact and ephemeral keys for both
roles. It exercises the gateway executable, test HTTP host, PostgreSQL,
JetStream, Docker, two scoped identities and targeted cleanup supervision.
See [backlog evidence](../backlog.md) for measured checks and exclusions.
