# AI engineering handoff

## Work order

Read README.md, the frozen authority and freeze records, then planning/tickets.json. Select the first ticket with independently satisfied prerequisites. Treat this as an implementation plan for a future engineering phase. The specification package itself contains no generated server, worker, simulator or migration program.

| Ticket | Deliverable | Required local cases | Completion evidence |
|---|---|---|---|
| B01 | Trusted identity mapping, admission, waits and receipts | C228–C237 | Two issuer profiles, peer certificate rejection, early signal and replay logs |
| B02 | Persistent human inbox and seat reducer | C238–C249 | Contending writers, revocation, delegated authority and target evidence |
| B03 | Versioned case compiler, interval evaluator, children, rework and assertions | C250–C263 | IR reproducibility, boundary vectors and signed match rejection report |
| B04 | Session controller, policy gate, tool adapter and metering | C264–C281 | Restart before 41, provider counters, concurrent hierarchical budget ledger |
| B05 | Publication, independent deployment and pilot proof | C282–C289 | Signed dependency closure, incident drills and full optional reference case |

B01 inherits K04 and K05. B02 requires B01. B03 and B04 follow B02 and can progress separately. B05 requires both, plus the evidence for every dependency. The frozen coverage IDs in planning/coverage.json are additional regression gates. A future or blocked label in an old document remains its historical state. T18 and T19 now have design inputs. Live execution remains NOT_RUN. No acceptance claim follows from finding a fixture file.

## Implementation discipline

1. Resolve and check all ticket paths, profiles, scope, checksums and control digests first. Resolve the complete dependency closure. Run frozen checks inside the frozen root, with no imports from the extension.
2. Write tests from the negative controls, rejection order, golden schedules and forbidden outcomes before implementing the ticket. Keep driver and comparator independent. Never grant an implementation permission to rewrite its oracle.
3. Generate request types from the canonical schemas, validate OpenAPI parity and transport class, then implement state transitions and persistence under the stated lock order. Keep workflow evaluation pure. Put wall time, directory snapshots, network failures and model outputs behind injectable interfaces.
4. Exercise positive, denied, replay, concurrent, revoked and crash paths under distinct identities. Record actual external observations. A generated mock alone cannot certify an external provider or worker adapter.
5. Attach reproducible evidence, build identity, environment, clock, fixture digests, expected and actual dispositions, database snapshots and reviewer. Preserve original failures. Mark unresolved authority or semantics as BLOCKED. No silent fallback to an older interpreter, a permissive role or an unlimited budget.
6. Complete the optional case only after isolated platform gates pass. Do not import procurement or payment code into the generic evaluator. Maintain a vendor-independent identity contract and mandatory native NATS dispatch.

## Approval and change control

Require an architecture owner and independent reviewer for a changed profile language, permission, database writer, spend limit, model/tool authority or replay rule. Assign a new profile revision for changed semantics and retain old readers. Re-sign changed locks and regenerate their transitive fixtures. Reopening the frozen core requires its own documented exception. No extension change alone qualifies.

The next design stage, 0.6, covers repository reconciliation planning, migration rehearsal, editor round trips, SDK certification, compatibility loss reporting, benchmarking and operational recovery. Preserve the existing implementation until that baseline is accepted. This package makes no claim that the repository implements M2.

## Maintenance acceptance

Join planning/changes.json to the ticket by ID. C290–C307 are additional mandatory cases for the assigned tickets. Run Bridge acceptance independently before enabling any kernel dependency. Record the exact archive and profile pins, then prove create and start reply recovery with renewed proofs. For disconnected deployments demonstrate rejection without calling a human route. Block real data until the retention and restore gate passes.

## 0.5.2 ticket order

Before B01, verify the frozen byte inventory, establish separate service logins and reproduce effective grants. B01 adds directory, barriers, enterprise identifiers and control reads. B02 owns delegation, expiry-sensitive inbox visibility and T16. B03 owns lag-aware case reduction. B04 owns session transfer and liabilities. B05 runs audit visibility, starvation and load gates. Join D52-01 through D52-18 to planning/tickets.json and coverage.json. C308–C325 are mandatory additions. The B05 reference to T16 consumes B02 evidence without a second ownership claim.

Do not issue implementation work against frozen source files. Escalate any incompatible core assumption for independent review. The three investigations in road-to-0.6.md have no implementation authority.

## 0.5.5 integration order

Treat the root, registry and dynamic tickets as functional scope. Before implementing affected behavior replace earlier interfaces with the integrity contracts. The earlier implementation sequence is superseded where it would put integration fixes after dependent work. Execute 55B3 (audit and roles), 55B4 (installation, clocks and store constraints), 55B1 (host and signed delegation), 55B2 (accounting), 55B5 (scheduling and queries) and 55B6 (end-to-end proof). B01–B05 and 53B1–53B5 provide the corresponding dependencies. Develop storage and policy prerequisites alongside their owning tickets. The amended dynamic tickets must not pass without C370–C393. An isolated authoring prototype does not authorize live execution.

For each ticket read the linked schema, chapter, matching DDL, golden matrix and all negative controls. First produce failing contract tests. Use real service login roles, an isolated provider and an independently observable egress counter. Preserve redacted failure history. A static success cannot waive a runtime check. Never change frozen bytes or loosen existing gates merely to make a test pass. Require a migration and client-compatibility review before connecting old deployments.
