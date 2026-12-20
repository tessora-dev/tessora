# Tessora Studio design handoff

**[v0.9 · Human interaction across roles and channels](v0.9.md)** places the business Inbox in Workspace. Use Studio for authoring, Operations for delivery health and Admin for channel policy. [Explore the role directory](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=57-916).

**[v0.8 · Accessibility and responsive design](v0.8.md)** covers keyboard editing, the step list, responsive layouts and Inbox density. Browse the [scenario index](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=51-2176).

**[v0.7 · Governance and registry](v0.7.md)** covers signed release review, restore to draft, package lifecycle, credential references and agent budgets. Start with the [scenario index](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=45-4248).

**[v0.6 · Runs and operations](v0.6.md)** covers C1 and C3. Use its [Stagecraft-aligned visual standards](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=35-5594) for new desktop Studio surfaces.

**[v0.5 · Inbox and human decisions](v0.5.md)** defines C2 review flows. See the original Inbox [visual standards](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=28-1985) for layout, typography and action hierarchy.

**[v0.4 · AI changes and simulation](v0.4.md)** covers proposal review, mock traces, limits and permission review. Use the v0.3 frames below for core authoring.

## v0.3 · Studio and authoring

Use the [original Tessora Studio file](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=14-2) on the **v0.3 · Studio & Authoring** page. The earlier standalone research draft is superseded. Studio version numbers track design milestones independently of engine versions.

Start with [Studio home](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=14-3), [Canvas](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-216) and [Interaction notes](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1446). Reuse the [v0.2 design system](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=8-2), [workspace navigation](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=8-3) and [access contract](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=11-819). See the [delivery map](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=11-869) for later milestones.

## Using this in Codex

1. Pick the frame for the requested behavior. With Figma access, inspect the linked node and its screenshot. The file key is `VZhO1qFNq5LqEsISMkXwdo`. Frame 05 uses node `15:216`. The links below target live nodes and may evolve.
2. Match the 1440 × 960 desktop reference. Preserve the 320 px workspace rail, 84 px header, active Studio item, scope badge and shared colors. Keep the inspector separate from the graph. With no Figma access, use the behavior notes below and flag visual fidelity as unverified.
3. Check [R01](../r01-studio.md), [OpenAPI](../../contracts/openapi.json) and actual server support before wiring controls. The prototype illustrates scenarios. Its sample revisions, users, prices and click destinations are examples. Save and Validate should reflect actual responses. A visible control grants no authority.
4. Start in [Studio assets](../../internal/transport/studio/) and [transport](../../internal/transport/studio.go). Check [patch semantics](../../internal/studio/patch.go) before editing graph behavior. Keep unsupported kinds explicit. Do not reinterpret native `wf/v1` as a business workflow dialect.

## Frame index

| Frame | Design behavior |
| --- | --- |
| [01 / Studio home](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=14-3) | Keep the Procurement scope, signed-in identity and authorized navigation. |
| [02 / Filtered results](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=14-155) | Filter within the active workspace. Clear filters without changing scope. |
| [03 / Create workflow](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=14-223) | Offer a blank workflow, template or import. |
| [04 / Import](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=14-298) | Inspect the format before enabling edits. |
| [05 / Canvas](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-216) | Select a step to inspect ports and settings. Procurement agents are inspection-only. |
| [06 / Blank](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-423) | Show the node library and a start hint. |
| [07 / Settings](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-537) | Configure trigger and schedule outside the node palette. |
| [08 / Mapping](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-693) | Distinguish context values, artifact references and typed ports. |
| [09 / Branch insertion](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-849) | Preview insertion on Valid only. Keep Has issues unchanged. |
| [10 / 422 diagnosis](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=15-1021) | Focus the missing outcome. Keep edits and reconnect before retrying. |
| [11 / 409 · Compare revisions](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-516) | Keep the local candidate and compare it with the current revision. |
| [12 / W14 · Source and layout](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-647) | Separate canonical source from canvas positions. |
| [13 / Layout-only import](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-720) | Allow layout edits only for recognized n8n and BPMN imports. |
| [14 / Unsupported language](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1131) | Show an unsupported dialect without offering a lossy save. |
| [15 / Published workflow](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-851) | Inspect the immutable version without editing it in place. |
| [16 / Installed capabilities](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1195) | Distinguish an empty registry from a failed request. |
| [17 / Loading capabilities](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1257) | Wait for scoped access before displaying capabilities. |
| [18 / Layout limit reached](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1322) | Keep the prior layout on overflow. The W14 example allows 64 positions. |
| [19 / Node actions](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-980) | Offer only actions that apply to the selected node. |
| [20 / Interaction and acceptance notes](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1446) | Review the interaction notes and acceptance expectations. |
| [21 / Latest revision loaded](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1384) | Keep local work available while reviewing the newer revision. |
| [22 / Inserted task](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1591) | Check that the inserted task leads to Manager approval. |
| [23 / W14 · Layout saved](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1772) | Confirm layout persistence separately from source changes. |
| [24 / Budget input mapping](https://www.figma.com/design/VZhO1qFNq5LqEsISMkXwdo/Tessora-Studio?node-id=16-1836) | Map request context, document reference and amount to compatible inputs. |

## Review paths and checks

- **Branch editing (05 → 09 → 22 → 24).** Use the selected source and outcome as the incoming edge for `insertBefore`. Preview the same ordered operations and base revision before applying with a fresh idempotency key. Check the sibling branch and destination bindings after reload.
- **Recovery (10, 11 → 21).** A 422 points to the invalid wire. On 409, reread the scoped draft, compare and explicitly re-preview before applying. Never silently overwrite a newer revision.
- **W14 (12 → 18, 13 → 23, 14).** C430 checks two canonical exports after moving a node. Compare bytes, digest, order, pins and approvals. Keep layout detached. C431 preserves unknown input without lossy writes. Recognized imports stay disabled with layout-only patches (`operations: []`). The W14 limit applies to its layout profile. Verify the actual transport contract before enforcing it elsewhere.
- **Access (15–17).** Respect designer and admin scope. Preserve inspection-only procurement agents and immutable releases. Clear stale data on scope loss. Avoid exposing prior workspace contents during loading.

For implementation work, start with `go test ./internal/studio ./internal/transport` and follow the root engineering checks. Inspect [patch tests](../../internal/studio/patch_test.go), [API tests](../../internal/transport/studio_test.go) and [browser tests](../../internal/transport/studio_browser_test.go). Record skipped dependencies and compare the rendered UI with the linked frames. These design checks are pending implementation evidence.

When superseding this milestone, update the entry links and frame index together. Keep earlier design references available for maintenance.
