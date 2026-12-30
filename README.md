# Tessora

**Orchestrate People, AI and Software.**

Tessora is a native distributed workflow platform built on Go, PostgreSQL and NATS. The CLI is `tessora`, the visual editor is Tessora Studio, and the workflow language is Tessora Flow.

## Where the project stands

- The **target design** is the [v0.6.1 specification](spec/README.md), vendored read-only under `spec/`.
- **`main` is at release 0.48.0** of the `wf/v1` line. It is a working lab system that grew from the 0.1 baseline. It does not yet implement the specification's kernel or Bridge, and it has no Runtime sidecar. In the intended design the worker SDK reaches NATS directly or through REST to a sidecar in its own pod, and nothing in the pod calls the Controller over HTTP. Today the SDK calls the control plane directly over HTTP to claim and renew.
- [Implementation status](docs/implementation-status.md) lists every known difference.

No production deployment or public release is claimed.

## Find your way

| You need | Read |
|---|---|
| Which document wins when two disagree | [Documentation map](docs/README.md) |
| The target design | [spec/README.md](spec/README.md) |
| The gap between target and `main` | [Implementation status](docs/implementation-status.md) |
| Rules for coding agents | [AGENTS.md](AGENTS.md) |
| What each release added | [CHANGELOG.md](CHANGELOG.md) |
| Evidence, release gates and Studio design | [design/README.md](design/README.md) |
| The 0.1 baseline chapters for `wf/v1` | [docs/README.md](docs/README.md#01-baseline-chapters) |

## Try it

```sh
go run ./cmd/tessora validate examples/fork.yaml
python3 tests/check_docs.py
```

## Applications and Domain Packs

The [Wave B reader and recovery harness](design/phase2/W09.md) exercise the domain-neutral kernel foundation. [Example applications](examples/README.md) supply the ERP simulator, procurement policies, shipment integration and NewChat cards. Their actors, routes and business thresholds belong to the examples. The server starts without a domain pack. Choose `TESSORA_DOMAIN_PACK=procurement` or `TESSORA_DOMAIN_PACK=maintenance` to load an application and its Studio suggestions. See [Domain packs](design/domain-packs.md) for setup, compatibility, optional NewChat and rollback.

M2 has a separate [PostgreSQL 16 migration and rollback guide](tests/f7/README.md).
Revision 001 is mandatory for the isolated M2 store. The [local CLI](cmd/m2-migrate/README.md)
is for disposable fixtures. The server does not install M2 in the workflow database.

## Release verification

For the [0.6.3 reissued candidate](design/release-gates/ADR-004-fixture-reissue.md),
use the [policy-aware seven-suite procedure](design/release-gates/Verification.md#063-internal-candidate).
This checks the internal candidate only. Publication requires separate authorization.

For the [0.6.2 candidate specification](design/release-gates/ADR-003-candidate-edition.md),
run the [candidate procedure](design/release-gates/Verification.md#062-candidate).
The original edition remains separately reproducible.

Use the [supported OpenAPI client contract](design/release-gates/api-client.md)
for the full development application. The [release verification guide](design/release-gates/Verification.md)
separates that client profile from the original edition checks, schedule
comparison and independent issuer inputs.

## Verify this kit

Use Python 3.11 or newer with PyYAML 6 and jsonschema 4. From the extracted root run:

```sh
python -m pip install -r tests/requirements.txt
python tests/verify.py
```

The root SHA256SUMS lists the original 0.1 distribution and no longer matches the edited tree. See tests/acceptance.tsv for the implementation gates. The offline verifier checks fixtures and selected OpenAPI shapes. It does not start an engine, run SQL or certify standards compliance.

For the v0.6.1 event 11 discrepancy, see [the history-v1 replay and issuer patch](design/release-gates/history-v1/README.md). The separate `tessora check-history-profile` command verifies the approved schedule change. Only the original [release checks](design/release-gates/Verification.md) determine the edition verdict.
