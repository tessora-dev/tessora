# Independent Domain Pack kit · 0.36.0

Use the [developer guide and compatibility matrix](../../examples/pack-kit/README.md)
inside the exported ZIP. It contains two small Go modules and a shared
source subset of the [public SDK](../../sdk/go/pack). The host retains
scope, releases, workflow state and task dispatch. The two example domains
live outside the host and kernel. No database migration or wire change.

## Export and acceptance

Use a reviewed checkout, Go 1.24+ with the go.sum-pinned
filippo.io/edwards25519 v1.2.0 distribution already cached, Python 3.11+
and zlib. The dependency ZIP includes its upstream license. A missing
dependency stops export. For the full lab use the local Docker socket at
/var/run/docker.sock and its matching CLI context, native Linux images,
preloaded integration fixtures, openssl and nats-server on PATH.
Use only a disposable local environment with no live credentials.

```sh
out=$(mktemp -d)
python3 -B tests/export_pack_kit.py "$out/kit.zip"
python3 -m zipfile -e "$out/kit.zip" "$out/author"
(cd "$out/author" && python3 -B check.py inspection ./equipment)
(cd "$out/author" && python3 -B check.py classification ./documents)
python3 -B tests/pack_kit.py --kit "$out/kit.zip"
```

The lab compares the submitted ZIP with a fresh export, byte for byte,
before using the trusted local copy. It never executes a foreign archive.
Omitting --kit creates a fresh reference sample. Toolchain or compression
differences can produce distinct archives. Retain the exact accepted bytes.

The lab removes a dependency and requires a clean rejection. It builds
each module with fresh caches, checks its submitted files against the
trusted sample, and rebuilds from source.zip alone. Both binary pairs,
two minimal contexts per module and all output checksums must match.
It builds images twice with Docker layer caching disabled. The gateway
uses the local image IDs. The examples share one machine and toolchain.
Real developer identity and independent key custody need separate evidence.

## Operator checklist

1. Apply the current migrations and tenant isolation, then follow
   [the provenance guide](pack-provenance-0.17.0.md) to verify the
   publisher, builder, source and both task selectors with pack-worker
   inspect. Compare independently obtained fingerprints and image IDs.
   Use a fresh namespace per developer. Stop older writers before setup.
2. As deployment owner, bind two fresh unprivileged logins to that
   namespace. Use a different pair for a second namespace.

```sh
psql -X -v registrar=pack_enroller -v duty=enrollment -v tenant="$TESSORA_TENANT" -v ns="$TESSORA_NAMESPACE" -f deploy/pack-registrar.sql
psql -X -v registrar=pack_approver -v duty=approval -v tenant="$TESSORA_TENANT" -v ns="$TESSORA_NAMESPACE" -f deploy/pack-registrar.sql
```

3. Use the [operator commands](pack-provenance-0.17.0.md#operator) in
   separate sessions. Set the correct developer ID for each sample.
   Enroll as pack_enroller, then approve as pack_approver. The enroller
   can retire the publisher and revoke permits. The approver can approve
   and revoke permits. Its UPDATE(reference) grant permits the row lock
   in require_build. The publisher trigger prohibits editing that field.
   Omitting duty retains the historical combined profile. Enforce the
   split in provisioning and keep runtime logins separate.
4. Start the scoped gateway for each verified binding. Adopt 1.0.0,
   publish the validated workflow and start it with the sample input.
   Stage and adopt 1.1.0 as administrator before completing the first
   run. Keep the old gateway available. Expect the original output.
   Publish a new graph with the updated version and uses, then start it.
   Retire that release to stop fresh starts. Downgrade must conflict
   while it is still active. Complete it using the new image. Retry
   staging with the same catalog revision and adopt 1.0.0.
5. For planned retirement, drain all work first. Revoke the permit with
   deploy/pack-permit.sql as pack_approver, retire the publisher with
   deploy/pack-publisher.sql as pack_enroller, then stop the gateways.
   Retain history, images and all signed records. Revocation is permanent.
   Follow the [gateway supervision procedure](pack-provenance-0.17.0.md).

The disposable negative test deliberately revokes an active permit with
one claimed task and another queued. The store must refuse renewal, result
submission, claim and new starts. It also rejects reactivation. Completed
runs remain readable. The fixture is then discarded. This test does not
claim recovery of interrupted work, production isolation of operators,
or independent sign-off by a human developer. There is no public registry,
paid transaction adapter or hosted signing service in this profile.
