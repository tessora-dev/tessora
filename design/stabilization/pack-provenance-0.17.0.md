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

1. Stop all old hosts and writers before enrollment. An older unsigned
   writer cannot see a registration until its first permit exists and
   could populate that scope, blocking approval. Do not mix binaries. Back up the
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
Legacy single-line output cannot authorize a new registration.
Supplying TESSORA_PACK_SOURCE without a verified proof fails inspection.
Leave it unset for historical release-only inspection. Compare
the second line's permit, publisher fingerprint, pool and local image ID.
Repeat for each task. Preload the exact reviewed images on the dedicated
daemon. Archive the signed records and the source together.

As deployment owner, provision a fresh, dedicated, unprivileged login
after applying tenant isolation. Replace the sample login with the name
of the new role. Never reuse a scheduler or application account.

```sh
psql -X -v registrar=pack_admin -v tenant="$TESSORA_TENANT" -v ns="$TESSORA_NAMESPACE" \
  -f deploy/pack-registrar.sql
```

[The grant script](../../deploy/pack-registrar.sql) maps the login to
one scope, grants USAGE on wf and wf_security and SELECT on its binding.
The trigger checks need SELECT on tenant and ns in releases, pack_event,
effects and effect_series. The operator has SELECT, column-specific INSERT
and UPDATE(revoked_at) on pack_publisher and pack_permit. This covers the
row lock required during approval. Do not give these grants to the runtime.
Reconnect as the mapped role for the [operator script](../../deploy/pack-publisher.sql).
Values below are reviewed identifiers or digests.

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

Start cmd/server and provision pool credentials following ADR-006.
The migration command in cmd/control installs the schema. Its plain
scheduler does not host attested packs.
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
itself and clear the entire service process group on forced termination.
A normal shutdown sends SIGTERM to the watcher and allows eight seconds
before a forced stop. Only use a dedicated daemon at /var/run/docker.sock.
Remote Docker contexts and ambient client settings are ignored.
A full container ID argument limits maintenance to that one
container for drills. Omit the ID for regular operation.

For renewal, revoke only the permit with the 021 script and approve a
fresh proof under the same registration. To permanently retire the
developer, call `pack_operator retire`. The registration and current permit
are revoked in one transaction. The retirement script queues for the
pack reader lock before locking the registration. On timeout, verify
the state and retry. A timeout provides no evidence of retirement.
A concurrent approval either commits
before retirement and is revoked, or is refused. Work accepted before
revocation retains its history. Later queued results are refused. Revoke
old pool sessions and broker credentials separately. New keys require
new enrollment in another namespace. This creates a new identity with
independent approval. Prior proofs cannot transfer to that namespace.
Retirement applies only to the mapped scope. For a compromised key,
retire each affected scope and block reuse during independent enrollment.
There is no platform-wide key denylist. No run is silently moved.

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
