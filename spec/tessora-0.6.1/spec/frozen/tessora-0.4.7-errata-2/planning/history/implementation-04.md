# Historical record only

# M1 engineering handoff

Use the tickets in roadmap.tsv in dependency order. No coding or repository reconciliation is requested in this edition. Future implementation agents must keep the source fixtures fixed and report a contract defect if a test cannot be satisfied. No runtime gate is closed by a document or synthetic trace.

| Ticket | Build boundary and dependency | Required proof before advancing |
|---|---|---|
| K01 | Strict loader, typed compiler, canonical hash and release verifier after F03, F05, F10 | Regenerate both IRs, verify signatures, reject forged locks, T01–T02 and C58–C60 |
| K02 | Pure transition function, SQL coordinator, token and timer storage after K01 and F11 | T03–T04, C48–C49 and C61–C63 with independent connections and conflicting lock winners |
| K03 | Sessions, deployment resolver, JetStream, attempts, staging and gateway after K02 and F12 | T05–T07, C56 and C64–C71 with broker restart, worker kill, stale grants and database outage |
| K04 | Resource accounting, scheduler and map expansion after K03 | T08–T10 and C72–C75 plus fairness report and two-scope leakage tests |
| K05 | Isolated effect service, fake adapters and incident importer after K03 and F08 | T11–T12, C50–C55, C57 and C76–C77 with independently recorded external call counts |

K04 and K05 may progress independently after K03. A K04 budget test uses a synthetic metered call, never a live agent. K05 tests nonfinancial profiles in a fake certification harness only. Full human issuance, delegation, agent execution and production adapters remain disabled pending B01–B05. T18 and T19 still depend on B03.

For each ticket submit the exact fixture digest, interpreter, database and broker versions, configured identity scope, time source, initial state, injected failure, ordered observations and cleanup result. Keep synthetic identities separate from service credentials. Require repeatability across clean starts. Record every failed assertion and the first differing field. Do not edit expected output merely to silence a discrepancy.

## Design coverage of the previous review

| V32 references | 0.4 disposition | Remaining evidence |
|---|---|---|
| A18, A26, A27, A01, A16, A19 | Typed literals, deterministic diagnostics, execution map, signed limits and placement in distributed.md | Compiler parity and policy rejection |
| A05, A07, B01, B06, B09 | Revisioned catalog, token semantics and 002 | Replay, crash recovery and upgrade refusal |
| A02, A03, A07, B04, B11, B14 | Authenticated sessions, immutable access, broker ACLs and recovery in transport.md | Session loss, forged scope and gateway denial |
| A04, A09, B08, B12 | Scoped capacity slices, fairness and child output rules | Load, empty map and corruption tests |
| A10, A20, B03 | Common descriptor and three adapter profiles | Subtype storage and live adapter approval remain deferred |
| A25, A-E1, A-E4 | Required JetStream, renewal cost, telemetry and capacity response | Measured cluster report |

The full historical disposition register is preserved. Its Open status means engineering proof remains due. Future 0.5 and 0.6 entries remain planned.

## Additional 0.4.1 dependencies

Follow the review crosswalk for ticket-specific oracles. Resolve F06 and F12 coverage first. K01 binds controller documents and resolves typed policy. K02 requires the six-role installation and corrected histories. K03 validates session binding, gateway errors and measured renewal costs. K04 requires scoped discovery, typed holds and provenance. K05 requires isolated trust and both payment race outcomes.

## 0.4.2 extension

Apply Runtime conformance and C109–C132 in addition to the inherited corpus. Historical 0.4.1 counts remain scoped to that snapshot.
