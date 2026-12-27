# Domain packs in the development host

## Public extension path

Start with [developer enrollment 0.17.0](stabilization/pack-provenance-0.17.0.md)
for source verification, approval, retirement and key changes.
Follow [signed execution 0.16.0](stabilization/pack-execution-0.16.0.md)
for publisher verification, per-namespace approval, revocation and the
isolated gateway. Dedicated signed namespaces exclude native adapters.

Use the [0.15.0 SDK and core profile](stabilization/domain-packs-0.15.0.md)
for independent workers. The host reads an approved file and never imports
the external implementation. The native factories below remain available
for operator-maintained applications with privileged bindings.

## Native factory decision

For 0.8.0, see [managed editions](stabilization/packs-0.8.0.md).
Migration 014 precedes all new binaries. The manual configuration below
applies to unmanaged namespaces. Managed namespaces also require a recorded
change before starting a different edition.

One trusted application can be selected per server process. A server without a selection starts with the base profile. The CLI and the server use the same factory list. A client, workflow file or stored draft cannot install code or pick the active application. Studio has one generic suggestions region and gets its contents from the authenticated capabilities response.

| TESSORA_DOMAIN_PACK | Workflow example | Additional behavior |
|---|---|---|
| unset or empty | examples/fork.yaml | Base text capabilities, no pack suggestions or application grants |
| procurement | examples/shipment.yaml | Purchase and bid routes, purchase roles, decision locks, human assignments, optional signed shipment input and lab agent data |
| maintenance | examples/maintenance/pack/inspection.yaml | A Boolean defect decision with locked pass and hold outcomes, a scoped inspection read grant and a checklist suggestion |

The selector `maintenance@1.1.0` adds an overdue check using
[inspection-v11.yaml](../examples/maintenance/pack/inspection-v11.yaml).
The bare selector still resolves to 1.0.0.

Unknown names fail startup or CLI validation. The maintenance example demonstrates an independent decision and Studio extension. It does not implement a work-order service or a human technician queue.

## Operator setup and rollback

Build from a reviewed checkout. Set the environment on the CLI and every server replica before starting them. Use matching builds and pack versions across a deployment. The registered routes and callbacks are fixed at startup. Changing a process variable on a running system does not reload them. Drain work with the previous configuration first. Keep the matching previous binary, pack, locks and storage available to recover existing runs. Never retry an ambiguous effect under another pack.

For the legacy lab, explicitly select procurement before following [B03](b03-workflow.md), [B04](b04-effects.md) or [B05](b05-agents.md). Identity endpoints require OIDC. ERP needs the fixture directory, scoped scheduler, shared storage and development credentials. Shipment needs its own public key and ingress credential. The server rejects incompatible adapter settings. NewChat is separately enabled with `TESSORA_CHAT_ADAPTER=newchat` alongside identity access. Leaving it empty omits card routes. Explicit adapter configuration confers no membership or task authority.

Workflow publication, reload and Studio candidate evaluation use the selected compiler. Stored graphs must recompile to the recorded digest in the same namespace. Studio mutation, publish and start retries retain their inbox keys and include pack identity and version in their request digests. For a valid command, reusing a completed key with a different digest is a conflict. Publication validates the graph and lock before inbox access, so an unsupported graph can fail earlier. The new digest format can also invalidate pre-change keys. Reconcile existing receipts before migrating or retrying. This pre-ship lab has no automatic conversion for old inbox rows.

## Adding a trusted native application

1. Implement a trusted native Go factory using [domainpack.New](../internal/domainpack/pack.go). Supply a stable ID, version, title, text suggestions, scoped grants and a proposal function. Bump the version when semantics change. Keep factories pure because the catalog validates every declaration, including inactive ones.
2. Supply a compiler profile with typed ports, deterministic evaluators and locks over every decision input and table. Follow [the inspection example](../examples/maintenance/pack/inspection.go). Use the [runtime bindings](../internal/domainpack/runtime.go) for human policy, signals or simulations. Keep business data, effects and credentials out of the Studio declaration.
3. Register the factory at [the host composition root](../examples/packs/packs.go), rebuild, then explicitly select the new ID. Duplicate, empty and malformed registrations fail validation. Grant access using the directory membership locked for the request. The server must enforce every decision independently of what is displayed.
4. Exercise both outcomes, invalid input, absent and foreign pack rejection, reload, namespace boundaries and idempotency. Exercise the UI against genuine capabilities. Verify that no new route is mounted by the base host.

## Studio contract

An authorized capabilities response may include a `domainPack` object with `id`, `version`, `title` and `suggestions`. Each suggestion contains a `label` and `instruction`. The UI renders text, never executable markup. Clicking only fills and focuses the editor. Submitting a proposal is a separate user action and the server rechecks access. Late palette responses cannot replace a more recent selection. Invalid or absent suggestions leave the region hidden.

## Scope and evidence

The platform registry embeds the two M1 text manifests. The dependency test walks the Go imports of every non-test package under internal and rejects direct or transitive example dependencies. The procurement factory supplies the catalog bytes, expected digest, public key, signature, turn callbacks, synthetic case bids, warranty projection and TWD mock values. These inputs cannot prove issuer identity, real bids or payment. Changing a catalog requires a reviewed pack build. Discovery, claim, completion and recovery use the selected catalog digest. Replayed worker claims also require a current lease.

The host injects shipment ingress and the [purchase application](../examples/procurement/storage/adapter.go). Enabling ERP without OIDC, a compatible procurement version or a verified catalog fails startup. The store supplies scoped transactions and keeps shared evidence fences. Existing purchase HTTP shapes, bid grants, the two-stage simulated agent protocol and workflow tables remain legacy compatibility surfaces. Removing a pack cannot clear an outstanding effect. The [fixture recovery guide](b04-effects.md) describes the inventory limits. The isolated [M2 migration](../tests/f7/README.md) is separate from these workflow tables.

The map child receives text only. Object projection and invitation routing come from native application bindings. Invitation routing still requires the locked membership, scoped permission, live invitation revision and session. Never use a UI suggestion as authority. New kinds of effects and new executable UI components require a host extension and a separate review. There is no arbitrary code download, browser script plug-in API, per-tenant live switch or independent publisher attestation.

Run from the repository root with the local dependencies described in the [example guide](../examples/README.md). Set TESSORA_TEST_CHROME to a local Chrome executable for browser coverage.

```sh
go run ./cmd/tessora validate examples/fork.yaml
TESSORA_DOMAIN_PACK=maintenance go run ./cmd/tessora validate examples/maintenance/pack/inspection.yaml
TESSORA_DOMAIN_PACK=procurement go run ./cmd/tessora validate examples/shipment.yaml
go test -race -count=1 ./internal/domainpack ./internal/policy ./examples/... ./internal/store
sh tests/integration.sh -v -run '^Test(DomainPack.*|StudioDomainPack|StudioBrowser|RouteParity|DesignPreview|T32)$'
```

Negative controls must reject the shipment graph without procurement and the inspection graph under procurement. Check the individual test names for skips. The database release test rebuilds the pack and reloads a persisted graph on the same test database. It does not certify rolling upgrades between server versions.
