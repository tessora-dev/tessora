# Tessora Engineering Specification 0.4.7 Errata 2

19 December 2026 · Controlled Bridge extension · Design candidate

Read [Bridge admission](bridge/specification.md) and [its six gates](bridge/acceptance.json) first. The body below is the preserved Errata 1 baseline. The separate Bridge listener is the sole authorization exception. The original paths retain all permissions. For release-level pins use bridge/release.json.

## Inherited baseline

# Tessora Engineering Specification 0.4.7 Errata 1

**Frozen M0/M1 core · recovery, simulation and retention**  
Design freeze · runtime evidence pending • 19 December 2026 • English specification package

Tessora coordinates durable, typed work across independent workers. The kernel owns decisions, history and fencing. An authorized service mediates external writes. Application packages supply business vocabulary, data and policy. A core installation must compile, dispatch, recover, reconcile and pass conformance with the entire applications directory absent.

Start with [Errata 1](planning/errata-1.md) and [contract integrity](docs/contract-integrity.md). Read [the freeze and 12 corrections](planning/release-047.md), [recovery authority](docs/recovery.md), [simulation inputs](docs/simulation.md), [the protected write chain](docs/conformance.md), [maintenance and outages](docs/maintenance.md) and [fixture regeneration](docs/fixture-generation.md). Then consult [authority](docs/authority.md), [architecture](docs/architecture.md), [generic effects](docs/effects.md), [execution](docs/execution.md), [operations](docs/operations.md) and [the delivery plan](planning/decisions.md). Execute the [verification plan](acceptance/verifier.md) before claiming compatibility. The ZIP is the machine contract source. The combined Markdown is the review edition.

| Surface | Version or scope |
|---|---|
| Workflow source / interpreter | tessora.io/v1alpha3 / 0.4.1 for unchanged graph semantics |
| Native worker | Runtime 1.3, mandatory NATS Core and JetStream, local HTTP or gRPC |
| New run history | Revision 3 with read-only 1 and 2 profiles |
| Extension manifest | extension.tessora.io/v1alpha1 |
| Database | Core 001–007 in one empty-store transaction, seven separate role groups |
| Application packages | Optional Payment, Procurement, Publishing and Infrastructure examples |

This edition adds output adoption, lookup reservations and scoped hold anchors. Reject old live envelopes. Preserve old runs on pinned readers and isolated listeners. No in-place migration, service, SDK, executable verifier, deployment, private key or live transaction is included. Preserve the existing 0.1 repository through the planned 0.6 specification baseline.

## Engineering handoff

Use planning/readiness.json to locate the inputs for each of the 32 tickets. Readiness describes material availability. It cannot certify a running implementation. The v0.4.7 corrections leave the workflow DSL, interpreter and native protocol unchanged. Revision 3 adds RecoveryAccepted under the edition-pinned catalog. The original signed publication chain is retained. Rebuild a fresh test store. No changes to existing installations are implied.

The 19 schedules cover 372 events. C219–C227 extend the existing suite. The machine-readable freeze record in planning/core-freeze.json binds the catalog, history schema and golden matrix by H (SHA-256 over RFC 8785 canonical JSON). Verify archive files against SHA256SUMS first. Record the edition and catalog digest with the run admission evidence.
