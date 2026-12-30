# 0.47.0 · Domain Pack developer preview

A developer can create a pure task without a Tessora checkout. The operator
can review its exact source, rebuild it twice, sign it in a disposable lab,
install it and rehearse both emergency withdrawal and planned retirement.
The engine, SDK wire formats, SQL schema and existing
[0.36 kit](developer-kit-0.36.0.md) stay unchanged.

## Author

Distribute the output of the following command with a SHA-256 obtained
through a trusted channel. Pin the platform revision, Python and zlib
versions, Go distribution and target architecture for byte comparisons.
The exporter needs a warm cache for the go.sum-pinned dependency.

```sh
python3 -B tests/developer047/preview.py export preview.zip
```

The author works in a new directory on a separate, disposable builder.
Verify the archive digest before extraction. Follow [START.md](../../tests/developer047/START.md)
inside the kit. This is the shortest successful path after extraction:

```sh
python3 -B new_pack.py observatory
python3 -B check.py observatory ./first
```

Change the handler, operation, ports, graph and both vectors together.
Keep the generated module files. The author hands over source.zip.
The separate [stargazing example](../../examples/developer047/stargazing/main.go)
uses clear sky, darkness, moon and target conditions. Its second task
version defers a faint target until moonset. This rule lives in the example.
The platform neither computes astronomy nor needs a domain registration
in the kernel. The author receives no broker or database credentials.

## Review before building

Use a trusted operator checkout. With the same pinned toolchain and a
stationary local copy of the submission, create a **new** review directory:

```sh
python3 -B tests/developer047/preview.py review observatory "$SOURCE_ZIP" ./review
```

Review reads the submission as data. It caps the ZIP at 1 MiB and each
entry at 256 KiB. It rejects unexpected paths, missing or duplicate files,
links, changed SDK files, dependency pins and build recipes. It writes the
validated file set under the new directory. Read main.go, workflow.yaml
and vectors.json. Check for undeclared side effects, unsafe resource use
and incorrect version semantics. Confirm the operation, namespace and
version substitutions. The vectors must be distinct, flat and complete.
The Go JSON loader requires UTF-8 without a BOM. The earlier SDK checker
accepts more JSON encodings. A successful author build alone is insufficient.

Record the reviewed SHA-256 **after** review. Do not take an approval pin
from the submitter or pass through the review output automatically. Reject
any change and repeat review. No approval is stored in the author archive.

## Operator exercise

Use a disposable, offline, credential-free machine with the native Linux
Docker daemon at /var/run/docker.sock, PostgreSQL 16 Alpine and
chrislusf/seaweedfs:3.96 images already loaded, nats-server and openssl on
PATH, Python 3.11+, Go 1.24+ and cached build dependencies. Run only code
approved for this lab. The checker runs native Go before containerization.
A hash is not a sandbox. Host network isolation is the operator's duty.
Keep unreviewed source away from the build machine and production services.

```sh
python3 -B tests/developer047/preview.py run observatory "$SOURCE_ZIP" --reviewed-sha256 "$APPROVED_SOURCE_SHA256"
```

Run compares the digest before processing archive entries. It reconstructs
the canonical archive before executing the submission. Two clean builds
must agree on every file and both local image IDs. The lab validates the graph,
uses fresh publisher and builder test keys, verifies the signed scope and
provenance, then installs through scoped enrollment and approval logins.
Only the local gateway handles a worker session. The task receives JSON.

| Boundary | Required observation |
| --- | --- |
| wf/v1 and tessora.pack/v1 | A single pure task. Reader 1.1 retains the old selector and introduces a distinct new one. |
| tessora.pack.release/v1 | Refuse the wrong tenant, namespace, publisher, manifest or expired release. |
| tessora.pack.build/v1 | Reject publisher self-attestation, mismatched builder and mismatched source. A correct gateway inspection must succeed before wrong-scope negative checks. |
| Upgrade and rollback | Finish an in-flight 1.0 task on the new reader. Block premature downgrade. Finish 1.1, return to 1.0, then execute and check a new 1.0 result. |
| Emergency | With one claimed and one queued task, revoke the permit. Refuse renewal, result, claim, new starts and reactivation. Read earlier completed runs. Preserve outstanding work for investigation in a real incident. |
| Planned withdrawal | In a second scope deny unauthorized retirement, close admission, finish the admitted task and check for open work. Revoke as approver and retire as enroller. Reject reuse of that namespace. |

Require exit zero, both lifecycle and drain subtests, and a final
`PASS developer047` for the approved ID and source digest. The lab drops
its disposable services. Preserve only sanitized evidence. For real
custody and operator policy follow [the provenance guide](pack-provenance-0.17.0.md).
This exercise does not authorize third-party distribution or live execution.

## Reproduce the repository example

```sh
python3 -B -m unittest discover -s tests/developer047 -v
python3 -B tests/developer047/preview.py sample
python3 -B tests/pack_kit.py
```

The sample command trusts only the example in the reviewed checkout.
It does not take an external path. The last command retains the prior
inspection and classification regression gate. Record results separately
from an independent human author's handoff. Neither local replay nor
agent cross-checking establishes publisher identity, separate human key
custody or certification of untrusted code.
