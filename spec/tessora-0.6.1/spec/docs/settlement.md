# Usage beyond authorization · D52-05–07

**Decision 052-02.** Budget postings account for authorized consumption. An immutable liability captures excess. Never discard a provider receipt because it cannot fit a budget. All amounts are integers in microUSD and token counts. One authorized operation covers one call. An extra provider call is a distinct incident requiring independent evidence, never a second settlement for the first key.

## Detection transaction

Metering is the only writer. The controller supplies evidence. For each model or tool charge identify the original leaf reservation op and the full frozen ancestor path. Use id = H([tenant,namespace,op]). Authenticate the provider receipt, route, model, request and price. Compare each dimension independently to its reservation, even if headroom remains. A suspected discrepancy without trusted measurements stays UNKNOWN under the existing manual review protocol. Stop the route while investigating.

With the exclusive scope barrier and all ancestor locks, verify no terminal posting. Insert budget_liabilities once with the exact held and actual amounts, route and evidence digest. Append QUARANTINED version 1 and restricted audit evidence in that same transaction. Detection is the immutable base row. There is no separately observable DETECTED state. Retain every hold. Duplicate evidence returns the existing identity. A different receipt for the same op preserves the original and opens a conflict incident. Late evidence after a terminal posting remains restricted incident evidence pending independent adjustment. Never mutate a settled posting.

A route is unavailable while any matching liability lacks a latest SETTLED event. The trusted metering admission service checks this under the shared barrier before a reservation and again at dispatch admission. No Agent direct read or write grant is needed. Fail closed during metering outage. Keep the independent deployment quarantine after accounting closure until an operator explicitly reauthorizes the route. Emit a linked case notice via the authorized case service after commit. A missed notice is recoverable by scanning unresolved liabilities.

## Resolution commands

| Command | From | To | Authority and evidence |
|---|---|---|---|
| review | QUARANTINED or DISPUTED | UNDER_REVIEW | Reviewer assigns an investigation with new evidence |
| dispute | UNDER_REVIEW | DISPUTED | Independent adjudicator supplies dispute reference |
| accept | UNDER_REVIEW | ACCEPTED | Independent adjudicator confirms the amount and reason |
| settle | ACCEPTED | SETTLED | Separate settlement officer supplies external accounting receipt |

Require fresh human MFA and m2.liability_resolve plus the action-specific duty. Bind authenticated identity to actor. Reporter, reviewing principal and adjudicator must be independent. The settlement officer may be the reviewer but cannot be the reporter or accepting principal. Actor separation beyond the SQL reporter guard is a service invariant. Verify current authority before idempotent replay. Compare stored receipt before expectedVersion, then require the exact latest version. Persist the command receipt with the new event. Return receipt.resource = leaf budget and version = new liability version. A dispute never releases the hold. A supplier credit must be evidenced separately and reconciled against the original gross amount. Never rewrite original measurements.

For each dimension authorized = min(actual,held) and excess = actual − authorized. Commit a single settle posting per ancestor for the authorized portion, one call each, release the original reservation through those postings and append SETTLED with audit and receipt in one transaction. Require matching external disposition of the excess before local close. External receipts are references to independently authorized accounting work. This endpoint cannot issue a transfer. A lost reply triggers lookup by liability identity. Unknown outcome leaves ACCEPTED and the reservation intact. Report gross usage as authorized consumption plus excess exactly once per leaf. Never sum ancestor balances. An unresolved liability blocks scope disable, evidence expiry and ordinary route restart.

In the overage trial the provider reports 70 tokens and 175 microUSD against 100 and 145. Post 70 and 145, release 30 unused tokens and retain external evidence for 30 microUSD. No refunded token may offset excess cost.

## Column mutability

storage/column-authority.json enumerates the effective UPDATE roles of each installed column. An empty set forbids client edits after insert. All clients lack DELETE. Column grants remain subject to RLS, trigger guards and the service state machine. Only the m2_head trigger advances the case journal head. Only posting projection changes balances. Timers, consumed inputs, sent timestamps, release of privacy holds and Bridge result bindings are write-once. Pending turn takeover requires the new current epoch and explicit authorized handoff. Terminal turn fields are sealed. Compare the matrix with effective privileges after installation, including inherited memberships. Reject a drifted installation.
