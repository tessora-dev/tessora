# Supported legacy client contract

Use [legacy-supported-v4.openapi.json](../../profiles/legacy-supported-v4.openapi.json)
as the client generator input under [ADR 002](ADR-002-legacy-api.md) and
[ADR 007](ADR-007-worker-http-retired.md).
The contract version is 4.0.0, the OpenAPI format is 3.1.0 and URLs remain under
`/v1`. The full fixture registers **39/39** operations, including optional
example adapters. Execution-only staging exposes five routes and requires
the canary's workload certificate.

Version 2.0.0, with 43 operations, is history. It had the four operations of the
worker HTTP binding, which ADR 007 retired. A worker does not call this API. It
reaches the Controller through a Runtime: see the
[runtime contract](../runtime-contract.md).

## Verify before generation

Run from the repository root with full Git history including d06cdbb and
LF line endings for all pinned inputs. The repository attributes pin LF for
the checked routes, source files and client document. Extend the attributes
when adding a new byte-level pin. Use a clean checkout after changing Git
line-ending settings. Use a disposable local service setup
for the final probe. Require an explicit PASS for TestRouteParity, with
no skip, for the staging, minimal and full fixture configurations.

```sh
python3 -B -m unittest discover -s tests -p test_parity.py
python3 -B tests/parity.py --profile legacy-supported-v4
sh tests/integration.sh -v -run '^TestRouteParity$'
```

The profile check compares the shipped bytes with the deterministic export
after verifying the historical snapshot, pins, route triples and groups.
A missing file or any difference blocks generation. To obtain a verified copy,
append `--export-openapi NEW_FILE` to the profile command with an unused path.
If another operation changes, or the incident route or a retired route appears,
review the profiles.

`python3 -B tests/parity.py --profile legacy-supported-v2` still reproduces the
version 2 document. It proves it from the historical route snapshot and not from the
current tree, which no longer mounts four of its operations.

The [historical contract](../../contracts/openapi.json) declares 44 operations, and
the tree now mounts **39** of them.
`python3 -B tests/parity.py` reports FAIL and exits 1. Adding `--known` reports
the same FAIL and exits 0 for the exact exception only. Neither that exit code
nor the supported profile clears the historical release gate.

## Migrate and roll back

Regenerate clients with the supported document and supply the required
`namespace` path parameter. Keep existing bearer credentials, headers and
request and response shapes. Remove calls to `resolveIncident`. The server
never mounted `POST /v1/namespaces/{namespace}/incidents/{id}/resolve`.
Remove calls to `claimWorkerTask`, `renewWorkerTask`, `claimAgent` and
`completeAgent`, which answer 404 since ADR 007. That ADR has the steps for a
worker.
Preserve unresolved evidence for operator review. Do not retry, redirect or
substitute a purchase command.

To roll back, regenerate from 1.0.0 while keeping that operation disabled and
the operator warning visible. No stored workflow, database or server change
is required.
