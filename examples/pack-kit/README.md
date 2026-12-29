# Tessora Domain Pack developer kit · 0.36.0

Build a pure workflow task in an independent Go module. Start with the
two supplied modules. You need Python 3.11+ with zlib and Go 1.24+ on
Linux or macOS with the same CPU architecture as the target Linux daemon.
Verify the archive digest against a separately trusted distribution record.
Review the code first. The checker executes native Go programs locally.
Use a disposable builder without credentials or outbound access.

## First build

Extract the kit to a new directory. Run these commands there.

```sh
python3 -B check.py inspection ./equipment
python3 -B check.py classification ./documents
(cd equipment && shasum -a 256 -c SHA256SUMS)
(cd documents && shasum -a 256 -c SHA256SUMS)
```

On Linux you can use `sha256sum -c SHA256SUMS`. Choose fresh output
directories for each build. The checker creates empty Go caches and uses
only the included file proxy. Go may print a download message while copying
the pinned dependency from disk. No platform checkout, Docker daemon,
database, live session or parent Go workspace is needed for these steps.

| Input | 1.0.0 | 1.1.0 |
| --- | --- | --- |
| inspection · overdue Pump-7 without a defect | hold is false | hold is true |
| classification · Memo: safety | general | memo |

Each build runs the SDK tests, checks canonical manifest bytes independently,
exercises both local binaries against vectors and invalid inputs, and
cross-compiles two Linux executables. The host validates the workflow YAML
during integration. Checksum files detect accidental drift. Authenticate
their source separately.

## Make your own task

1. Copy `inspection` to a sibling directory, for example `meter`. Change
   the module path in its go.mod to your own. Keep the relative SDK
   replacement, dependency pins and SDK unchanged. Use a lowercase letter
   followed by up to 30 lowercase letters, digits or underscores. Avoid
   reserved IDs text, lab, agent, effect and the directory sdk.
2. In main.go change both the ID in `author.Pair` and the operation in
   `author.Serve`. Keep a single source file and the build-time version
   variable. Declare the inputs and outputs and implement the pure function.
   No network, mutable state, time, secrets, domain registration in the host
   or external writes. The handler sees only the declared input object.
3. Update vectors.json with input and expected outputs for both versions.
   In workflow.yaml change the name, uses and all affected bindings. Give
   the operator both the exact 1.0.0 graph and the 1.1.0 task selector to
   use when publishing a new graph. Existing releases keep their original lock.
4. Run `python3 -B check.py meter ./meter-build`. Keep deliverables outside
   the SDK and task source directories. Only main.go, go.mod, go.sum,
   vectors.json and workflow.yaml are copied from the example. Extra local
   files are excluded. Dependencies are fixed for this profile.

## Compatibility matrix

| Boundary | Accepted in this profile |
| --- | --- |
| Reader 1.0.0 | One pure task at 1.0.0 |
| Reader 1.1.0 | The exact old task plus its 1.1.0 version, same operation and ports |
| Task process | One UTF-8 JSON object on stdin and stdout, each at most 64 KiB including delimiters. Supply every port once. Only booleans and nonempty strings without NUL. No payload diagnostics |
| Declaration · 0.15 | Canonical tessora.pack/v1 bytes, including the final LF. Validation alone grants no execution |
| Execution · 0.16 | tessora.pack.release/v1 covers the bundle, tenant, namespace, time window and both local image IDs. A legacy 021 approval cannot enroll a new developer |
| Provenance · 0.17 onward | tessora.pack.build/v1 and scoped operator approval after migration 022. Use a current, fully migrated host and a fresh namespace |
| Downgrade | Drain all uses of 1.1.0 and retire incompatible releases first. Keep the old images and evidence |

## Handoff

Deliver the exact source.zip, pack.json, workflow.yaml, vectors.json,
Dockerfile, Linux binaries, image context tar files and SHA256SUMS.
Keep any signatures separate. Use the same Go, Python, zlib, Docker builder
and target architecture when comparing bytes. A builder should compare
the SDK, proxy, checker, recipe and module pins with a trusted kit before
running any code, then review the task itself. To reproduce the first
sample from its source archive alone, run from the extracted kit directory.

```sh
python3 -m zipfile -e equipment/source.zip rebuilt
(cd rebuilt && python3 -B check.py inspection ./out)
cmp equipment/SHA256SUMS rebuilt/out/SHA256SUMS
```

On a disposable, dedicated native Linux Docker daemon, use each minimal
context with no additional files. Capture each local image ID.

```sh
docker build --no-cache --network=none --pull=false --build-arg SOURCE_DATE_EPOCH=0 -q - < equipment/image-1.0.0.tar
docker build --no-cache --network=none --pull=false --build-arg SOURCE_DATE_EPOCH=0 -q - < equipment/image-1.1.0.tar
```

1. The publisher maps each full task selector to its local Docker image
   configuration ID. Set pack.Release fields as defined in
   [release.go](sdk/sdk/go/pack/release.go), including the SHA-256 of
   raw pack.json, publisher public key fingerprint and UTC Unix seconds
   (inclusive start, exclusive expiry). Sign the exact Message() bytes
   with the approved Ed25519 signer. Encode pack.Envelope with the lowercase
   hex signature. Never put private keys into the kit or image.
2. The builder calls pack.VerifyRelease with independently obtained pins
   and scope, compares both rebuilt IDs, then signs pack.Build.Message()
   using a distinct key. Bind the registered developer ID, builder key
   fingerprint, exact source.zip digest and signed envelope digest.
   Use pack.Attestation.Encode as defined in [build.go](sdk/sdk/go/pack/build.go).
3. Operations independently authenticates both raw public keys, checks the
   exact source and every binding with pack-worker inspect, enrolls the
   publisher and approves the proof digest under separate logins.
   An operator supplies the private gateway and deploys the selected reader.
   A developer does not need a database or broker login. For emergencies
   revoke the permit, stop the affected gateways and retain the evidence.
   Retirement is permanent in that namespace.

See [TestBuildEvidence](sdk/sdk/go/pack/build_test.go) for a runnable,
synthetic signing and verification example. The checker runs it in the
SDK test suite. Use your own approved signer for a real handoff. No keys,
host services or production signing tool are distributed with this kit.

The samples and lab are for local evaluation. Separate signing custody,
identity checks and production promotion remain with the deploying team.
