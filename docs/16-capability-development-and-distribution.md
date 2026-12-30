# Capability development and distribution

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [registry protocol](../spec/tessora-0.6.1/spec/registry/docs/specification.md), [distributed](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/distributed.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

The [0.15.0 public Go SDK](../design/stabilization/domain-packs-0.15.0.md)
supports pure tasks in separate processes with operator-pinned declarations.
[Signed execution 0.16.0](../design/stabilization/pack-execution-0.16.0.md)
adds Ed25519 release verification, scoped approval and revocation, and
a local Docker gateway for pure tasks. Operators vet publishers and images
and supervise cleanup. [Developer registration 0.17.0](../design/stabilization/pack-provenance-0.17.0.md)
checks a builder-signed source digest against the exact publisher release.
The [0.36.0 kit](../design/stabilization/developer-kit-0.36.0.md)
rebuilds two sample modules on the same toolchain and exercises split
operational duties. Hosted distribution, cross-builder reproducibility
and independent identity proofing remain separate work.

One signed package may implement several capabilities. Each capability publishes an input and output contract, error taxonomy, effect class, resource request, timeout and permissions. A provider implements a contract. A worker is a running instance. A release pins all three kinds of dependencies that affect execution: definitions, schemas and provider images.

## Developer workflow
1. Define the manifest and fixtures. Generate Go request and response types and Python models from the same schemas. Run round trips and negative cases in both languages.
2. Implement a context-aware handler returning a typed result or a stable error code. The SDK owns leases, cancellation, telemetry, schema validation, artifact calls and result acknowledgement.
3. Build the OCI image, SBOM and signature. CI verifies declared ports, effects, permission changes and compatibility against the prior minor version. Publish immutable manifest and image digests.
4. Namespace administrators approve grants and bind a provider. The deployment controller creates a pool. Registration validates the workload, manifest digest and authorized capabilities, then issues a renewable session.
5. Route only after readiness checks. Drain by stopping pulls, renewing accepted tasks until the grace deadline and recording uncertain effects.

## Lifecycle
DRAFT → PUBLISHED → ACTIVE → DEPRECATED → RETIRED. Retired versions serve locked runs only. REVOKED immediately stops new claims and opens incidents for affected releases. Retain every locked image until all active references and replay holds expire.

## Marketplace and trust
List publisher, digest, data egress, resource class, estimated cost, example and review status. Treat manifest descriptions as untrusted. Code nodes and third-party packages need isolated processes or pods, read-only roots, restricted egress and scoped secrets. Refuse installation if declared isolation cannot be enforced.
