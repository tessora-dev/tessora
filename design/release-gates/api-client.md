# Supported legacy client contract

Use [legacy-supported-v2.openapi.json](../../profiles/legacy-supported-v2.openapi.json)
as the client generator input under [ADR 002](ADR-002-legacy-api.md).
The contract version is 2.0.0, the OpenAPI format is 3.1.0 and URLs remain under
`/v1`. The full fixture registers **43/43** operations, including optional
example adapters. Execution-only staging exposes seven routes and requires
workload certificates.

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
python3 -B tests/parity.py --profile legacy-supported-v2
sh tests/integration.sh -v -run '^TestRouteParity$'
```

The profile check compares the shipped bytes with the deterministic export
after verifying the historical snapshot, pins, route triples and groups.
A missing file or any difference blocks generation. To obtain a verified copy,
append `--export-openapi NEW_FILE` to the profile command with an unused path.
If another operation changes or the incident route appears, review both profiles.

The [historical contract](../../contracts/openapi.json) remains **43/44**.
`python3 -B tests/parity.py` reports FAIL and exits 1. Adding `--known` reports
the same FAIL and exits 0 for the exact exception only. Neither that exit code
nor the supported profile clears the historical release gate.

## Migrate and roll back

Regenerate clients with the supported document and supply the required
`namespace` path parameter. Keep existing bearer credentials, headers and
request and response shapes. Remove calls to `resolveIncident`. The server
never mounted `POST /v1/namespaces/{namespace}/incidents/{id}/resolve`.
Preserve unresolved evidence for operator review. Do not retry, redirect or
substitute a purchase command.

To roll back, regenerate from 1.0.0 while keeping that operation disabled and
the operator warning visible. No stored workflow, database or server change
is required.
