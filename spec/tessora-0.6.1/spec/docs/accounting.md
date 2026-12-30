# D51-01 through D51-06 · Funding, admission and usage

For 0.6.0 apply engineering/docs/execution.md and edition.json first. The five-file installation, scoped delegation tree and preparation rules override earlier deployment assumptions.

## Object identity

| Object | Mutability | Signed dependency | Owner |
|---|---|---|---|
| Budget profile | New revision for changed ceilings, scope, parent or period | H(profile) recursively commits the entire parent chain | Registry |
| Funding envelope | Fixed ceiling with append-only allocation entries per period | Only its profile | Independent funding service |
| Budget instance | Counters derived from postings for one owner and period | Never | Funding creates, metering projects |
| Posting | Immutable reservation, settlement or release per operation and ancestor | Evidence digest, outside the release | Metering service |

Treat the local name child as a profile binding. Recompute the profile chain before admission and resume. Every reference ends at a trusted root with null parentProfile. Reject missing, repeated, revoked, cross-scope or mismatched digests and child limits above any parent. The default scope is case at authoring time. Require the expanded profile to carry an explicit scope before signing. Changing one byte of profile policy requires a new signed release. Spending, topping up and turning the calendar do not change its digest.

The supported path is optional tenant, namespace, case and optional session in order, one instance per level per period. The tenant level is a preallocated tenant slice within one namespace, never a cross-namespace SQL read. A separate trusted allocator must prevent oversubscription across slices. Disable shared tenant funding without that allocator. A namespace envelope is required. A case-scoped agent shares that case's allowance with sibling sessions. A session-scoped agent requires its own leaf under the case. Child business activations inherit the sponsoring parent case budget unless their own signed profile selects a narrower session budget. Never silently allocate an independent ceiling per map item.

At admission the funding authority resolves the unique tuple (tenant, namespace, profile digest, scope, owner ID, UTC period). Use a new opaque scoped token on first creation and the recorded ID on retry. Namespace owner is the namespace token. A case owner is the case ID. A session owner is the allocated session ID. Create a pending case identity before provisioning, persist a durable request, then activate only after the profile and owner bindings match. Create any required session identity before provisioning its leaf. Never reuse an instance from a different owner. Fixtures use root, child and child2 as deterministic test allocations.

## Funding and periods

A month is the half-open UTC interval from midnight on day one through the next month's start. Use pYYYYMM. The funding service verifies the period dates, the independently approved source of funds, the profile and its chain. A human with m2.fund and fresh MFA submits allocate or topup. Resolve approval to a signed record binding the amount vector, destination, period, operator, reason and independent approver. Require a new reference per distinct credit. An identical authorized command replays its receipt. A changed body under the same reference conflicts. Never honor expired credit or an increase beyond an immutable ceiling. The pilot permits positive increments in all three dimensions.

For tenant and namespace rows the effective cap is the smaller of the profile ceiling and the sum of approved credits. For case and session rows it is the profile ceiling, subject to every ancestor. No credits means zero availability for an envelope. An operator may top up a partially funded envelope without republishing. A shrink or reversal of committed usage is forbidden. Correct a billing dispute through separately approved compensating credit in a later envelope within its ceiling, retaining the dispute and original spend. Unused credit expires without automatic rollover.

New reservations must belong to the active period after all locks. Keep unsettled amounts in their original period even across month end. Allow late settlement or a proven release only against the original operation and original ancestor set. Never move an in-flight charge to a fresh period. When the next operation belongs to a later month, resolve a new path for the same owner under the same pinned profile. sessions.budget records the immutable admission-period instance. The new turn reservation stores the current instance ID. Require the same case and session owner as appropriate. Do not reset session IDs, checkpoints, ordinals or maxTurns. If the new period is unfunded, block without spending.

## Separated transactions

The controller cannot modify counters or issue credits. It sends an authenticated admission request with a stable operation key, quote and original profile references. The metering service validates current session authority via the controller's bounded, independently verifiable admission evidence. A client-supplied budget name is insufficient. Metering derives the eligible ancestor path, validates each binding, locks the complete path root first, then checks headroom in every dimension. The posting transaction includes one row per ancestor and its authorization audit. No network I/O occurs inside the transaction.

1. For each reserve insert version = budget.version + 1 and the same operation, quote and evidence on every path row. AFTER INSERT updates projected counters. An initially deferred check verifies matching parent legs before commit. The service verifies the exact leaf, path completeness and absence of unrelated rows. Reject an extra path even if every row fits separately. The service must never use a root-only reservation on behalf of a case.
2. The controller commits a HELD turn referencing the verified reservation receipt only after the entire metering transaction commits. Release provider I/O only after both records exist and current authority is reconfirmed. If the controller dies between commits, reconcile by key. A duplicate cannot create another quote. Release an orphan only with proof that no send occurred and all senders are fenced.
3. Persist model and tool receipts, then ask metering to settle the actual amount or release a proven unsent operation. Settle once per key across the original path in one transaction. Each row removes the original held amount. Settlement adds actual usage and one call. Release adds zero. Reject a second terminal posting or a conflicting receipt. No direct balance update is permitted.
4. Persist verified metering evidence with the controller's observation and checkpoint transaction. An interruption after debit resumes from that debit receipt. Never debit again or advance without accounting. A callback cannot promote a stale worker result. A paid call with no recoverable output consumes its original ordinal and requires the reviewed terminal disposition in lifecycle.md.

The two commits at each boundary replace the single-service atomicity assumption of 0.5.0. The bridge and accounting boundaries are independent. Database roles are never combined to achieve a distributed transaction.

## Worked probes

Use fixtures/postings.json in file order as two transaction pairs after full funding. Version 1 is pristine, 2 is the hold and 3 is the settled view. The first turn holds 100 tokens, 145 microUSD and one call. It settles 70, 95 and one. Both root and child show that debit. Count the amount once. Compare spent-budget to the child projection. Admit case2 with a new child2 and the same pinned profile. Its available local allowance starts at 5000, 12000 and 50. After its first identical usage the root shows 140 tokens, 190 microUSD and two calls.

In a separate trial allocate partial-funding then apply topup once. Replay it and try a conflicting reference. Require 10000 funded tokens with no excess. For contention run two independent connections with one quote of root capacity. Reverse acquisition order and repeat after abort. Observe exactly one durable winner or a clean rollback with no partial rows. Record p50, p95, p99 lock latency, queue depth, contention retries and per-namespace starvation at 100, 1000 and 10000 sessions. Hard limits remain authoritative. No unverified local credit cache is allowed.

## 0.5.2 integration

Excess in either dimension follows settlement.md, including route quarantine before any new admission. Use the original path and one settlement identity.
