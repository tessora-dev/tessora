# ADR 002 · Supported legacy API profile

**Accepted by the repository owner on 20 December 2026.** [Issue 1](https://github.com/tessora-dev/tessora/issues/1) reserves the decision about the missing incident operation for the owner. The owner chose deprecation in a separately versioned supported profile, preserving the original 43/44 result.

## Decision and migration

Keep [OpenAPI 1.0.0](../../contracts/openapi.json), its embedded reader, the historical route snapshot and all deployed handlers unchanged. The new [legacy-supported-v2](../../profiles/legacy-supported-v2.json) profile uses document version 2.0.0. The major version identifies a different client contract. Existing URLs stay under `/v1`.

The supported document excludes only `POST /v1/namespaces/{namespace}/incidents/{id}/resolve`. The legacy operation `resolveIncident` has never been mounted. Its evidence ID, revision and four actions do not authorize a purchase transition. There is no alias, stub, redirect or automatic retry. Existing callers must surface unresolved incidents for operator review, preserve their evidence and stop sending this command. No stored workflow needs conversion.

To generate a supported client, export the document below, replace the input to the client generator and remove any call to the deprecated operation. The export adds the required namespace path parameter omitted by the legacy document. Remaining requests, responses, headers and bearer requirements are unchanged. The full fixture composition includes optional example adapters. Execution-only staging has seven routes and uses workload certificates. Never infer that a fixture operation is available in staging.

```sh
out=$(mktemp -d)
python3 tests/parity.py --profile legacy-supported-v2 --export-openapi "$out/openapi.json"
python3 -B -m unittest discover -s tests -p test_parity.py
tests/integration.sh -v -run '^TestRouteParity$'
python3 tests/parity.py --known
python3 tests/parity.py
```

The profile check requires a two-way match of all 43 route triples and their composition groups, the exact original exception, and the reviewed source and contract digests. It cannot be combined with `--known` or `--write`. The output must be a new file. TestRouteParity independently probes the staging, minimal and full muxes. The final historical command must still exit 1. If the route becomes available or another operation drifts, stop and review both profiles.

To revert client selection return to the original document and preserve the unresolved operation warning. Do not redirect incident requests to an application command. No database or server rollback is needed.
