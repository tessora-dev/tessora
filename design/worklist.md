# Work list

**Status: proposed, pending owner approval.** Inventory date 2026-12-30, against
main `a18c84d` (0.48.0). Once approved, this file replaces phase assignments,
issue handoffs and the "next" lines in [backlog.md](backlog.md) as the source
of what to do next. The backlog stays as the historical evidence record.

The AgentOps v0.2 dispatch ledger (#21) and its setup PR (#22) were closed at
the owner's request on 2026-12-30.

## Working rules

1. The owner sets the order. An agent does not choose the next item or start a
   new version from a "next" line in an evidence record.
2. One item is in progress at a time. Each pull request names its item.
3. An item is done when the behavior runs in the deployed composition
   (`cmd/control` and the worker), matches the frozen specification, and has a
   test that runs in hosted CI. An isolated harness alone is not done.
4. If an item stops at an isolated harness, the missing mainline step stays on
   this list.
5. Agents acting as an operator, author or signer do not count as human
   acceptance.

## Open work, in proposed order

| # | Item | Evidence of the gap | Done when |
|---|---|---|---|
| 1 | Put the frozen v0.6.1 specification in the repository and align the documents | `design/protocol.md` still says "Claim and renewal use HTTP". `AGENTS.md` does not mention the frozen specification | The specification is verifiable in the checkout and the documents agree with it |
| 2 | Move worker traffic to NATS on the mainline | `sdk/go/worker.go` claims and renews over HTTP. No cancel or progress message. Agent claim and complete also use HTTP. The native runtime exists only in `internal/shadow` with fixed test scopes | Claim, renew, cancel, progress, results, registration and drain use the specified signed, scoped NATS operations |
| 3 | Wait and retry after a retryable failure | `docs/08` specifies `RETRY_WAIT`. No Go code implements it, and a reported failure opens an incident | A retryable failure requeues with bounded backoff, and a permanent one does not |
| 4 | Resolve the parallel implementations | `cmd/server`, `cmd/control` and `cmd/worker` do not import `internal/shadow`, `internal/m2`, `internal/dataflow` or `internal/native` | Each is adopted on the mainline or retired, per owner decision D1 |
| 5 | Run the skipped suites in hosted CI | The workflow reports `m2.sh`, `shadow.sh`, `restore.sh` and the remaining integration tests as UNVERIFIED | They run on pull requests, or the owner records why one cannot |
| 6 | Bring the deployable control plane up to the lab server | `cmd/control` serves one tenant per deployment and only core run and task operations. Multi-tenant scheduling is only in `cmd/server` | Agreed features run on Kubernetes |
| 7 | Human operator and developer acceptance | Listed as the next gate in several records since 0.37.0, with no completion recorded | A person outside development completes the handbook, and a separate developer completes the kit |
| 8 | Multi-tenant high availability with Domain Packs | `cmd/server/tenants.go` refuses extra tenants with Packs or three stream replicas | Two Pack scopes survive a broker failover, and one tenant is withdrawn under load |
| 9 | Remaining disaster recovery | R03 passed on two physical hosts and stays open. The recovery witness shares a PostgreSQL cluster | Three independent failure domains and a separate witness pass |
| 10 | Upgrade runs with parallel branches | 0.41.0 does not transfer parallel forks | A running parallel workflow upgrades without repeating settled work |
| 11 | Remaining P3 findings from #18 | Hard-coded matrix seed and duplicate rate, floating CI action and Go versions, evidence without a source revision, untyped liability and missing-artifact failures | Fixed or dismissed with a reason |

Items 1 to 7 come before new features. Items 8 to 10 correspond to the
suggested 0.49 to 0.51 roadmap.

## Owner decisions

| ID | Decision |
|---|---|
| D1 | Adopt the frozen core, Bridge and M2 on the mainline, or retire them and amend the specification |
| D2 | Record whether Phases 2 to 6 of #1 were authorized |
| D3 | Confirm ADR-001 and ADR-002, and renumber them to avoid ADR-01 to ADR-10 in `docs/02` |
| D4 | Accept the edited baseline chapters with a new manifest, or restore them. `SHA256SUMS` reports 25 mismatches at this revision |
| D5 | Accept gRPC as a direct dependency. Item 2 may make it unnecessary |
| D6 | Decide whether an earlier reviewer may settle a liability. The code allows it |
| D7 | Accept, defer or close the architecture proposals in #12, #14, #15 and #16 |

## Already done, still unchecked in #18

Fifteen of the 24 unchecked boxes are complete in code or recorded evidence.
They cover the three P0 findings, model accounting and overage, the stranded
hold, route drift, the lookup race, the sweeper, schema determinism, example
coupling, signed M2 receipts, the per-PR review follow-ups and the merged-tree
rerun. The other nine are in the tables above, except independent release
attestation: 0.6.3 has an internal one only, and no public release is planned
in this list.

## Not verified by this inventory

This inventory read code, documents and GitHub state. It did not rerun the
database, broker or Kubernetes suites. A separate check of each version's
claims was still running. Add any gap it finds here.
