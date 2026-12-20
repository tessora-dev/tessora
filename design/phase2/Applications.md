# Application boundary audit · 2026-12-20

Owner decision for Wave B, consistent with frozen ADR 045. ERP is an example application. The same rule applies to domain-specific actors, policy data, capability names and integrations. Existing authorization, fencing, evidence, retention and payment requirements remain in force for every enabled profile.

|Former location|Current owner|Retained compatibility|
|---|---|---|
|internal/erp|[ERP fixture](../../examples/erp/fixture.go)|The legacy lab server injects the simulator. Only the application provider interface crosses into the legacy store.|
|internal/decision, purchase and agent records|[Procurement](../../examples/procurement/)|Award and supplementary tables, threshold policy, application roles, offer eligibility, evidence types, invoice comparison, intent capabilities, intake graph and result validation moved. Transactional operations still use the original store, locks and migrations.|
|Internal task card and signal handlers|[NewChat](../../examples/newchat/) and [shipment](../../examples/shipment/)|The old mounts, authenticated task methods, signal validation, rejection envelope and scoped correlation remain.|
|Python simulation policy|[Procurement agent](../../examples/procurement/agent.py)|The original isolated SDK script and simulate entry point still work. The example owns warranty logic and adversarial proposals.|
|Product chapters 20–21, role and award tables, fixture service list and case diagram|[Application guide](../../examples/README.md)|Former chapter paths redirect to the example. Historical reports, original handbook, signed sample data, OpenAPI, migrations and original checksum list are unchanged.|

The legacy reducer takes a plan interface. The legacy compiler selects the existing catalog and validates the decision lock. The graph data and canonical encoding have no application dependencies. The Wave B reader uses only the edition verifier. The dependency guard in tests/shadow.sh rejects any direct or transitive Go package under examples in either reducer. The broader legacy server remains a composition of platform and example services. This is not a live migration. The next separation step for legacy installations would require a versioned migration for their existing wf tables and authorization bindings. Keep the original readers and all audit evidence until that work is separately approved.

## Verification

Run the [Wave B commands](W09.md) and `go test -race ./examples/...`. The isolated PostgreSQL 16 shadow suite and existing PostgreSQL, JetStream, SeaweedFS and Chrome integration suite passed. The latter covered T13 through T29, T36–T37, provider crash after commit, refusal after revocation, concurrent adapters, route parity, staging identity and Studio. The provider test used only the local example ledger. No live ERP or model calls were made. Go vet, race, both CLIs, Python verifier and SDK tests passed. T35 load was excluded. Child helpers run through their parent. The shadow DB cases run in tests/shadow.sh only.

Local run log SHA-256 values identify these observations. Timings and Docker pull messages can vary on rerun.

- Shadow ee423547b7a5bf0ac67c418680d1009d44e792910b44358a34b5c4d3dbf7b88c
- Legacy integration aca9fc00f897987e217db49dd044352afa079b3125fdfd6f7c5110386659edc4

The Phase 1 route snapshot remains byte-pinned. tests/parity.py checks its operations, shapes, prefixes and status against the live inventory, with updated source hashes in [reviewed.json](reviewed.json). Strict parity exits 1 for the same missing resolveIncident operation. The known-exception and negative drift checks passed. SHA256SUMS remains the historical 0.1 list. Its original three differences remain, plus 18 documentation and diagram edits and one relocated diagram. Check the current changed files with `shasum -a 256 -c design/phase2/changed.sha256`. That list covers added and modified files relative to 417f67d, excluding itself and deleted paths. The original case diagram bytes are preserved at examples/procurement/case.svg.

Revert the example separation commit first, then the W09 foundation commit if required. No schema migration, external deployment or branch merge is involved.
