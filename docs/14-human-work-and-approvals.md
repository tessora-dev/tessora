# Human work and approvals

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [trust](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/trust.md), [human task protocol](../spec/tessora-0.6.1/spec/docs/human.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## Qualification is checked twice
Resolve the assignment policy at creation and record its source revision. At decision time revalidate active membership, delegation dates, action, applicable policy limits, separation of duties and signed evidence. If authority changes, revoke the old assignment and resolve again. An unresolved required assignment opens an incident. The procurement policy additionally checks authority limits, amount, currency and manager relationships. A timer never grants approval.

Each application defines the projections and actions for its own principals. A requester cannot approve their own request. A channel cannot broaden task visibility or delegate execution authority.

## Human state and races
PENDING → CLAIMED → DECIDED. Direct assignment starts CLAIMED. A manager can reassign with reason and increment the revision. Delegation is time-bound and non-transitive. Additional signers create child tasks with an all-of join. Cancel and expiry leave immutable terminal records. Concurrent claims use one version predicate.

The application policy sets reminder and escalation intervals. The procurement fixture uses 24 and 48 elapsed hours. A production business calendar snapshots holidays, IANA zone and computed UTC deadline. Escalation reassigns only after eligibility checks. Notify by outbox. A durable human wait holds no job or goroutine.
