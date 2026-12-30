# Engineering decisions and traceability

[Errata 1](errata-1.md) records E47-01 through E47-09. The frozen decision register is [ADR 047](release-047.md). Earlier decisions below retain their original IDs.

## Historical C44 decisions

The review identifies one P1, three P2 and five P3 findings. C44-01 through C44-09 are review identifiers. D01–D20 are design decisions. A recorded disposition changes the contract only. All dynamic gates remain open. The account-specific finding is covered twice, first by a generic core invariant and then by the optional P01–P03 checks. The reported C163 truncation was not present in the supplied JSON. Retain its exact four-slot bound as a regression test.

| ID | Decision | Review C44 | Owner ticket | Contract | Test |
|---|---|---|---|---|---|
| D01 | Data lifecycle and retention | 01 | F11 | 006, replay-matrix | C173 |
| D02 | Heartbeat sequencing and replay watermark | 01 | K03 | pulse-head, renew-request | C174 |
| D03 | Admission generation | 02 | X02 | runtime-desired | C175 |
| D04 | Session credential lifecycle | 03 | X01 | broker-session | C176 |
| D05 | Consumer garbage collection | 03 | X02 | nats-topology | C177 |
| D06 | Resource guard at external dispatch | 04 | K05 | resource-precondition, 006 | C178 |
| D07 | Hierarchical locking | 05 | K02 | operations.md | C179 |
| D08 | WorkerSet counters | 06 | X01 | fleet_heads | C180 |
| D09 | Legal and audit hold | 07 | F11 | retention-hold | C181 |
| D10 | Execution loss evidence | 08 | K02 | history-event | C182 |
| D11 | Execution terminology | 09 | F12 | runtime-wire | C183 |
| D12 | Storage planning | 01 | X04 | operations.md | C184 |
| D13 | Controller reconciliation | 03 | X04 | broker-session | C185 |
| D14 | SLO and soak gates | 01,05 | X04 | operations.md | C186 |
| D15 | Domain-neutral kernel | 04 | F12 | authority.md | C187 |
| D16 | Generic effect recovery | 04 | K05 | operation, effect-begin | C188 |
| D17 | Versioned resource preconditions | 04 | K05 | resource_heads | C189 |
| D18 | Extension lifecycle | 04 | F05 | signed-extension | C190 |
| D19 | Storage isolation | 04 | F11 | 001, 006 | C191 |
| D20 | Conformance separation | 09 | F12 | profiles.json | C192 |

## Ticket order for an engineering agent

Read README, docs/authority.md, the owning chapter, the named schemas, the permission matrix, and each case mapped to the ticket. Keep earlier source IDs for traceability. Where historical examples differ, use active contracts and the assigned profile. Stop on a contract conflict, report both paths and fail closed. Never regenerate an expected policy from a candidate implementation.

1. F01–F05 compile the typed fork and verify immutable extension manifests separately. F11 provisions the isolated six-script schema. F12 defines independent offline checks. K01 and K02 can proceed with generic graph primitives while the operational gates remain pending.
2. Before K03 require D01, D02, D07 and D09 transaction tests. Prove replay after cleanup and under two live connections. K04 retains weighted and bounded admission. K05 requires D06, D16 and D17 with a fake provider only. A real integration cannot be enabled by a test key.
3. X01–X02 require enrollment, lifecycle, counters and admission floors. X03 proves local transport parity. X04 requires soak evidence and a reconciliation trace. X05 and X06 remain optional and require real client certification. Preserve NATS as the native transport.
4. Gate B02/B03 on human authority and application-specific evidence. B04/B05 cover future bounded agents. Freeze other 0.4.x features. Leave deployed software and migration decisions for the 0.6 baseline.

Each ticket must emit a scoped change list, input digests, exact case IDs, observed and forbidden outcomes, failure-injection trace, build identifiers and unresolved risks. A skipped integration is unverified. An application failure blocks that package and any composition selecting it. A violation of a shared invariant blocks core.
