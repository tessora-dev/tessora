# B02 · Human task and approval protocol

## Assignment and form evidence

A seat is one distinct required or eligible position. Resolve named identities from a pinned directory mapping, roles from the case scope, or the current direct manager of the requester. Freeze the eligible principals, seat IDs, quorum, veto seats, excluded relationships, form and target at creation. Named mapping and veto IDs must exist at publication or assignment, respectively. Reject duplicate principals, missing manager, cycles, empty eligible sets and quorum larger than capacity. On directory uncertainty block assignment. A replacement never silently inherits a signature.

The reference form is a closed JSON object. H(form-data-shape.json) equals form.schema. Resolve labels and display constraints separately from validation. Render only permitted fields. Display a trusted preview of the exact immutable target, revision and attachment hashes. Require an explicit action, reason code and document evidence. For the fixture, document equals the target and reason is verified. Draft text and autosave are never votes. Do not include forms or evidence in push notifications. Prevent bulk approval without an individual challenge and target check per task.

## Command transaction

Lock case, task and seats in order. Authenticate, check visibility, current membership, role, manager relation, exact target, generation, version and current policy. For a protected decision require verified MFA proof bound to the actor and action with age from zero through 300 seconds inclusive. Never trust the client's local clock. Fail closed on revocation, changed reporting line, missing facts, stale assurance or unavailable directory. Increment task version once per accepted command even when it emits several audit events. Write a receipt and notify through the outbox. No rejected command consumes a seat.

| Command | Preconditions | Outcome |
|---|---|---|
| claim | Eligible original or active delegate, available seat | Mark the seat held by the acting person. Task becomes CLAIMED |
| release | Same current holder, no vote | Clear holder. Return to OPEN when no other seat remains claimed |
| delegate | Current original holder, allowed by policy, live and independent recipient | Set one acting identity and expiry, release original claim, require delegate claim |
| reassign | Operator authority, new current mapping, fresh directory revision | Replace an unvoted seat, clear claim and delegation, increment task version |
| vote | Active holder, fresh authority, immutable target and valid form | Record signed receipt, evaluate quorum atomically |
| return | A vote with return decision and a configured target | Freeze revision and request correction under the case limit |

Persist claim holders in the internal seats document. The public task projection omits private holder metadata. An active delegation disables ordinary voting by the original until expiry or authorized reassignment. Both original and acting person must be eligible, independent and distinct from excluded parties. No chaining, implicit substitution, shared logins, self-delegation or broader delegated permission. Limit expiry to the task due instant. At expiry invalidate the delegated claim before any new admission. A signed valid past vote remains evidence. If a material role or authority change would invalidate an existing vote before finalization, supersede the task and require a new generation with fresh votes. Revalidate before issuing a protected approval.

Count affirmative seats with distinct humans. Reject intersections between the principal and actor sets of different votes, including a person acting in two capacities. A veto-seat rejection immediately rejects. Otherwise reject when affirmative plus undecided seats is below quorum. Approve only at quorum with every veto seat affirmatively resolved. Record an alternative outcome only once. Additional signers or changed scope require a new task generation. The case owner cannot silently reduce quorum.

A vote receipt commits task, seat, principal, actor, target, revision, policy, directory revision, form digest, decision and instant. Verify the signing service, scoped task and key purpose. Bind tenant and namespace through the trusted key mapping and unique scoped task lookup. The case service alone records the authoritative outcome. Keep cross-scope receipt replay impossible through separate issuer scope bindings. Human approval cannot change price, beneficiary, evidence, destination or effect key. Recompute authorization and target on use.

## Time and races

At floor(SLA seconds / 2) send one reminder if outstanding. At due block once, create one escalation to the configured role and invalidate further claims. Use authoritative time after locking. A late timer cannot rescue a vote at equality. Release does not reset deadlines. A duplicate timer does not increment version. Concurrent votes under the same expectedVersion serialize. The loser receives 409 stale_version after reauthorization. If access has been revoked, deny first. Resume requires an explicit reassignment or renewed generation. Never approve by timeout.

The manager example in fixtures uses Bob, John and a separate operator Dana. The delegation test grants Jane temporary authority. The manager-change test is a different case snapshot with Jane as current manager. The veto test seeds three eligible seats and existing claims, requires two approvals and gives Alex veto. These are isolated tests, not production directory entries.

## 0.5.2 integration

For each delegation enforce queries.md and atomically append the delegation-proof evidence. The delegated person must independently claim the released seat.
