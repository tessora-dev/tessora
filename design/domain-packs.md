# Domain packs in the development host

## Decision

One trusted application can be selected per server process. A server without a selection starts with the base profile. The CLI and the server use the same factory list. A client, workflow file or stored draft cannot install code or pick the active application. Studio has one generic suggestions region and gets its contents from the authenticated capabilities response.

| TESSORA_DOMAIN_PACK | Workflow example | Additional behavior |
|---|---|---|
| unset or empty | examples/fork.yaml | Base text capabilities, no pack suggestions or application grants |
| procurement | examples/shipment.yaml | Purchase and bid routes, purchase roles, decision locks, human assignments, optional signed shipment input and lab agent data |
| maintenance | examples/maintenance/pack/inspection.yaml | A Boolean defect decision with locked pass and hold outcomes, a scoped inspection read grant and a checklist suggestion |

Unknown names fail startup or CLI validation. The maintenance example demonstrates an independent decision and Studio extension. It does not implement a work-order service or a human technician queue.

## Operator setup and rollback

Build from a reviewed checkout. Set the environment on the CLI and every server replica before starting them. Use matching builds and pack versions across a deployment. The registered routes and callbacks are fixed at startup. Changing a process variable on a running system does not reload them. Drain work with the previous configuration first. Keep the matching previous binary, pack, locks and storage available to recover existing runs. Never retry an ambiguous effect under another pack.

For the legacy lab, explicitly select procurement before following [B03](b03-workflow.md), [B04](b04-effects.md) or [B05](b05-agents.md). Identity endpoints require OIDC. ERP needs the fixture directory, scoped scheduler, shared storage and development credentials. Shipment needs its own public key and ingress credential. The server rejects incompatible adapter settings. NewChat is separately enabled with `TESSORA_CHAT_ADAPTER=newchat` alongside identity access. Leaving it empty omits card routes. Explicit adapter configuration confers no membership or task authority.

Workflow publication, reload and Studio candidate evaluation use the selected compiler. Stored graphs must recompile to the recorded digest in the same namespace. Studio mutation, publish and start retries retain their inbox keys and include pack identity and version in their request digests. For a valid command, reusing a completed key with a different digest is a conflict. Publication validates the graph and lock before inbox access, so an unsupported graph can fail earlier. The new digest format can also invalidate pre-change keys. Reconcile existing receipts before migrating or retrying. This pre-ship lab has no automatic conversion for old inbox rows.

## Adding an application

1. Implement a trusted native Go factory using [domainpack.New](../internal/domainpack/pack.go). Supply a stable ID, version, title, text suggestions, scoped grants and a proposal function. Bump the version when semantics change. Keep factories pure because the catalog validates every declaration, including inactive ones.
2. Supply a compiler profile with typed ports, deterministic evaluators and locks over every decision input and table. Follow [the inspection example](../examples/maintenance/pack/inspection.go). Use the [runtime bindings](../internal/domainpack/runtime.go) for human policy, signals or simulations. Keep business data, effects and credentials out of the Studio declaration.
3. Register the factory at [the host composition root](../examples/packs/packs.go), rebuild, then explicitly select the new ID. Duplicate, empty and malformed registrations fail validation. Grant access using the directory membership locked for the request. The server must enforce every decision independently of what is displayed.
4. Exercise both outcomes, invalid input, absent and foreign pack rejection, reload, namespace boundaries and idempotency. Exercise the UI against genuine capabilities. Verify that no new route is mounted by the base host.

## Studio contract

An authorized capabilities response may include a `domainPack` object with `id`, `version`, `title` and `suggestions`. Each suggestion contains a `label` and `instruction`. The UI renders text, never executable markup. Clicking only fills and focuses the editor. Submitting a proposal is a separate user action and the server rechecks access. Late palette responses cannot replace a more recent selection. Invalid or absent suggestions leave the region hidden.

## Scope and evidence

The bundled registry still embeds the fixed development manifests from the examples package. The base package list loads the pure text providers. The selected procurement lab also verifies the signed agent bundle and uses synthetic case bids, a simulated warranty projection and TWD mock values. These inputs are never evidence of real bids or payment. Legacy purchase storage, the ERP and shipment adapters, and historical replay still have application-specific code. New kinds of effects and new executable UI components require a host extension and a separate review. There is no arbitrary code download, browser script plug-in API, per-tenant live switch or independent publisher attestation.

Run from the repository root with the local dependencies described in the [example guide](../examples/README.md). Set TESSORA_TEST_CHROME to a local Chrome executable for browser coverage.

```sh
go run ./cmd/tessora validate examples/fork.yaml
TESSORA_DOMAIN_PACK=maintenance go run ./cmd/tessora validate examples/maintenance/pack/inspection.yaml
TESSORA_DOMAIN_PACK=procurement go run ./cmd/tessora validate examples/shipment.yaml
go test -race -count=1 ./internal/domainpack ./internal/policy ./examples/... ./internal/store
sh tests/integration.sh -v -run '^Test(DomainPack.*|StudioDomainPack|StudioBrowser|RouteParity|DesignPreview|T32)$'
```

Negative controls must reject the shipment graph without procurement and the inspection graph under procurement. Check the individual test names for skips. The database release test rebuilds the pack and reloads a persisted graph on the same test database. It does not certify rolling upgrades between server versions.
