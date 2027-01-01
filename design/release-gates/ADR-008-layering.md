# ADR 008 · An orchestration core, with process management and agents as optional modules

**Decided by the owner on 1 January 2027.** The owner asked that the core of Tessora be
workflow orchestration only, that approval and accountability sit one layer above it,
and that a Domain Pack can be used without that layer. A layering proposal then put
seven questions with a recommendation for each, and the owner accepted all seven on that
day. The wording of this record was written by an agent after the decision. It revises
owner decision D10 of the [work list](../worklist.md#owner-decisions) and is recorded
there as D11. No code has changed. The work is items 34 to 40 of the work list.

Two read-only reviews by Codex on the same day found that the first version of this
record described `main` wrongly in several places and missed some of the coupling.
This version corrects them. One of the seven recommendations rested on such an error.
The owner was asked again with the corrected facts and decided the point a second
time, as section 5 records. "Review of 1 January 2027" at the end lists what changed.

## Context

The specification already separates the two. Its overview draws "Case and human tasks"
above the kernel and reaching it through the Bridge
([`ARCHITECTURE.md`](../../spec/tessora-0.6.1/ARCHITECTURE.md)), and ADR 045 says that
the kernel must not contain business-domain-specific entities, rules or storage
dependencies
([authority](../../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/authority.md)).
The Bridge is not on `main`.

On `main` at `19e8303` the state machine is clean and the layer around it is not.

| Where | What it holds today |
|---|---|
| `internal/kernel` (1,099 lines) | No role, amount or approval. `wait`, `human`, `call` and `map` open one generic wait (`reducer.go`). An incident is a status and an event. `decision` and `agent` nodes are pure evaluation, not a model call |
| `internal/store/human.go` | Requester, unit, amount and currency on an assignment. Manager lookup and the ban on approving one's own request. `wf.authority` and `wf.delegation`. A fixed 48 hour deadline. The decision row. A hook that starts an agent turn on approval |
| `internal/store/workflow.go` | Opening a `human` or a `wait` node requires a `wf.case_record` and the member's unit. Amount, currency, reminder and escalation come from `Pack.HumanPolicy()` |
| `internal/store/signals.go` | A signal has a fixed receipt shape with a case and a correlation. There is no general reply to a wait |
| `internal/store/timers.go` | Reminder and escalation to the manager's manager |
| `internal/store/incidents.go`, `reconciliation.go`, `effect_review.go`, `operator.go` | The role names `workflow-operator` and `effect-reconciler` are written in the code. The initiator cannot review or recover their own run. Incident review (`propose`, then `approve` or `reject` by a second person, with a signed statement) is mounted only when a reconciliation key is set, and it is the only path to `INCIDENT_CLOSED_FAILED`. When recovery is enabled, one operator can restart a failed child run (`restartLeaf` in `lifecycle.go`), with or without a key. Without a key the operator can also waive one compensation at a time, and the waiver leaves the run in `INCIDENT` (`operator.go`, `TestRecoveryWaiver`). Retrying a failed task is an action of the lab server only and goes through `checkIncident` of `reconciliation.go` (`continuity.go`). No path lets one person close an incident |
| `internal/store/effect_series.go` | The ledger of external writes. `PrepareEffects`, `AdvanceEffects` and `SealEffect` call `effectPolicy`, which refuses unless recovery is on and a valid reconciliation key is set, and then applies `reviewPolicy` of `reconciliation.go`. A deployment without a key accepts no effect series |
| `migrations/018_incident_review.sql` | A restrictive row policy on `wf.history` that names `COMPENSATION_WAIVED` and `incident_policy` |
| `internal/store/cases.go`, `purchase.go`, `grants.go`, `review_flow.go` | Cases and documents, purchase commands, bid grants |
| `internal/store/agents.go`, `budget.go` | An agent turn bound to a case, with its own lease and the subject `agent.v1.*`. Budgets of two fixed levels with limits written in the code |
| `internal/domainpack/runtime.go` | `HumanPolicy` and `AssignmentPolicy` with amount, currency and threshold. The extension name `procurement.purchase`. `CompareOnApproval`, `InvitationHandle` and `AgentFlow` on the Pack interface |
| Schema `wf` | Run, history, member, authority, delegation, human task, decision, case, purchase, budget and agent turn tables side by side |
| 17 other files of `internal/store` | They read or write those tables directly: `timers.go`, `continuity.go`, `trigger_control.go`, `scheduler_binding.go`, `chain.go`, `workflow.go`, `store.go`, `signals.go`, `retention.go`, `recovery.go`, `persist.go`, `packages.go`, `lifecycle.go`, `children.go`, `checkpoint.go`, `barrier.go` and `artifacts.go`. So cancellation, tree reads, continuation, the checkpoint, retention and the chain all assume that the tables of both modules exist |
| `deploy/core/install.psql` | Uses its own reduced `003_identity.sql`, `004_access.sql` and `007_effects.sql`, which leave out `authority`, `delegation`, `invitation`, `bid_access` and the purchase tables. It still installs the human task, decision, case and agent tables. There is no installation of the core alone |

`internal/store` is one Go package of 13,980 lines with one `Store` type. Ten of its
files are named above as a whole: `human.go`, `cases.go`, `incidents.go`,
`reconciliation.go`, `effect_review.go`, `review_flow.go`, `purchase.go` and
`grants.go` are 1,610 lines by `wc -l`, and `agents.go` and `budget.go` are 454. That
is 2,064 lines. The parts of `workflow.go`, `timers.go`, `signals.go`, `operator.go`
and `effect_series.go` that belong with them were not counted, nor were the lines in
the 17 files that touch the tables.

The store appends many kinds of event itself, not only the kernel: `TASK_CLAIMED`,
`SIGNAL_CONSUMED`, `TIMER_FIRED` and `TASK_EXPIRED` among some thirty. Six of them
belong to approval and incident review: `HUMAN_OPENED`, `HUMAN_NOTIFICATION`,
`INCIDENT_REVIEW_PROPOSED`, `INCIDENT_REVIEW_REJECTED`, `INCIDENT_CLOSED_FAILED` and
`COMPENSATION_WAIVED`.

The approval code and the agent code call each other. `human.go` starts an agent turn
when an approval is given. `agents.go` reads the case and calls `reviewFlow`.
`dependencies.go` asks the Pack's `CompareOnApproval` when it checks cancellation.

Three things are already as the target wants them.

- The bundle format of a Domain Pack (`sdk/go/pack/pack.go`) has editions and tasks and
  no approval content. `examples/maintenance` has no human task. The compiler already
  refuses a `human` node when the Pack supplies no assignments
  (`internal/compiler/extended.go`).
- A person's session does not depend on the business layer. `NewSession` in
  `internal/store/identity.go` accepts a verified OIDC issuer and subject, does not
  create members, and takes no role from a claim. A request cannot name its actor or
  tenant (`internal/policy/principal.go`). `access` writes an allow or a deny to
  `wf.audit` for the outcomes it classifies. Three limits. A request that fails
  authentication, which includes a CSRF mismatch, returns before that row is written.
  So does one that ends in another error, such as a conflict on a human decision.
  And `access` is not the only way in: the lab API calls the store directly to start,
  read and cancel a run (`internal/transport/http.go`), other callers are verified by
  lab bearer tokens, client certificates and the Runtime's subjects, and the operator
  role is also checked in `runtimes.go`, `auto_upgrade.go` and `trigger_control.go`.
- Pause, resume and cancel are in the core (`internal/store/actions.go`).

The deployed composition `cmd/control` serves its operator routes only in the `api`
role and only when member sign-in is configured. There it always mounts the Runtime
route. It mounts recovery when recovery is enabled, incident review when a
reconciliation key is also set, and the routes that a Pack declares. Human tasks,
cases and procurement are mounted only by the lab server `cmd/server`
(`internal/transport/access.go`). `TestDeployedOperator` requires `404` on the
deployed handler for `human-tasks`, the procurement case route, the bid route and five
more. It does not probe the general case routes.

## Decision

### 1. Three parts in one process

| Part | Installed | Holds |
|---|---|---|
| Orchestration core | Always | Compile and release, dispatch, lease, retry and timeout, data passing, timers, signals, child runs, compensation. A generic wait and its reply. Pause, resume, cancel, restart. The incident state and the ledger of external writes. The event history, the actor on each event and the hash chain. Tenant isolation, authentication and the authorization of core resources. Signature, permit, loading and capability check of a Domain Pack. Neutral metering |
| Process management module, called BPM here | Optional | Human tasks: assignment, inbox, claim, sign-off. The organization directory: manager, authority limit, delegation. Cases and documents. Reminder and escalation. Closing an incident with two people. Review of an external write. The content of decision records, and accountability reports |
| AI module | Optional | Models, prompts and tool calls. Quotes and rates. Checking and correcting output. The SDK of an agent worker |

A Domain Pack sits on the core. It may use BPM, the AI module, both or neither.

The parts are Go packages in the same process, joined by interfaces that the core
defines, and a module's handler runs inside the core's database transaction. BPM is not
a separate service behind the Bridge. That course was considered and not taken now: the
Bridge is not on `main`, and a separate service loses the commit of a decision record
with its state transition unless a resendable command protocol and an independent
issuer are built first. After items 35 to 37 the interfaces have the shape of
commands, so a later move to a service does not start again.

The core does not import BPM or the AI module. BPM and the AI module do not import
each other. A module may only narrow what the core allows.

An import rule does not see every dependency. A core file can still name a module's
table in SQL or a module's subject on the broker, and 17 files do the first today. So
the guard of item 34 also lists each core file that names a table of a module, and
that list may only shrink.

**External writes without BPM.** The ledger of external writes is in the core, and
its policy today needs the reconciliation key and `reviewPolicy`, which belong with
BPM. Until the owner decides otherwise, a composition without BPM accepts no effect
series, as a deployment without a key does today. Whether the core alone may accept
them under a policy of its own is open. A financial write fails closed.

### 2. Interfaces of the core

| Interface | The core provides | A module uses it to | On `main` today |
|---|---|---|---|
| Wait and reply | A node opens a wait and records the handler's name and the input. A reply is authorized on its own terms: which identity may answer this wait, for which visit, and with which outcomes. It is checked against the node's output contract, and the run continues on the named edge. The core handles the timeout. A reply, a timeout, a cancellation and a repeated reply have one winner | BPM turns a wait into a human task and replies when it is decided. Without BPM an outside system calls the reply API | The kernel has it (`Resume` in `reducer.go`), and checks the plan, the waiting visit and the edge only. The reply is not checked against a contract, and no general entry exists outside the store. A continuation rebuilds a wait's output only as a receipt or a timeout (`continuity.go`), and `wf.signals` requires a case and a revision (`migrations/006_workflow.sql`) |
| Timer callback | A handler sets a named timer on a wait and is told when it is due | BPM sends reminders and escalates | `wf.timers` has `reminder`, `escalate` and `timeout` |
| Incident policy | The core defines the legal actions: restart, waive compensation, close as failed. It asks the policy before each | The default policy lets one operator close as failed when no compensation is outstanding, with a record (section 5). BPM replaces it with two people and a signed statement | Two fixed paths, chosen by whether a reconciliation key is set. Restart of a failed child run does not depend on the key. Without a key one operator can waive one compensation. With a key: review by two people, which alone can close |
| Authorization | One entry. The core's own check first, then the conditions a module adds | BPM adds manager, limit, delegation and the ban on approving one's own request | `policy.Access` is an interface, and `access` in `identity.go` is the entry for a member's session. The lab API reaches the store without it, and role names are written in several functions |
| One transaction | A handler runs in the core's transaction | The decision record of BPM commits or fails with the state transition | True today, with no boundary |
| Decision reference | An event carries the digest of a module's decision record | A record of BPM can be found from the history | An incident proposal writes its whole signed statement into the event. A human decision is a row in `wf.decision`. How its events refer to that row was not compared |
| Capability declaration | Loading a Pack checks that the modules it declares are installed. Compiling checks that each node's handler is registered | A Pack declares `bpm`, `ai`, both or neither in its bundle | The compiler refuses a `human` node when the Pack supplies no assignments. When it has assignments and the Pack has no `HumanPolicy` at run time, the run is blocked only when the node opens (`workflow.go`). The declaration does not exist |
| Metering | Reserve before dispatch, settle on completion, keep the hold when the outcome is unknown | The AI module supplies rates and quotes | Exists, bound to a case and with fixed limits |

### 3. Scope of BPM

BPM holds what the table in section 1 lists. A case leaves one thing in the core: a
key that groups runs.

### 4. Audit and accountability

Evidence stays in the core and is always on: the actor of each event, the append-only
history, the hash chain, the access record, and the guarantee that a decision record
commits with its state transition. Someone who uses orchestration alone still needs to
know who started, cancelled or restarted a run. This is the required part of D9 and it
does not change.

Rules and reports are in BPM: who may decide, separation of two people, authority
limits and delegation, signed statements, audit explanations and accountability
reports. A report is a read-only view of the core's history and the decision records of
BPM.

There is no separate audit layer. Only BPM would feed it today.

### 5. An incident with the core alone

**Decided by the owner a second time on 1 January 2027, with the corrected facts.**
With the core alone, one person with the operator role may close an incident as
failed when no compensation is outstanding. The event records the actor and the
reason.

This is a new privileged action. The proposal had said that `main` already lets one
operator close an incident when no reconciliation key is set, and the owner first
accepted the recommendation on that statement. It was wrong. Without a key one
operator can restart a failed task or waive one compensation, and the run stays
`INCIDENT`. `TestRecoveryWaiver` requires exactly that. Closing an incident as failed
exists only in the review by two people. The owner was told so and chose the action in
this narrower form over the alternative, which was that the core alone keeps today's
two actions and closing requires BPM. The reason is that a composition without BPM
could otherwise restart a run but never end one that cannot be repaired.

The condition matters. While a compensation is outstanding, one operator cannot close
the incident. Each compensation is completed or waived first, and a waiver stays a
recorded action of its own, as today. The action needs its own tests and a mutant in
`tests/mutants.json`.

The action must not become a way around the review by two people. Four rules follow,
raised by the second Codex review.

- **No downgrade.** A scope that has a row in `wf.incident_policy` requires two
  people. The core refuses a close by one operator there, whichever binary serves the
  request, including a replica that does not link BPM.
- **The database enforces it too.** The restrictive row policy of migration 018 stops
  a replica from writing `COMPENSATION_WAIVED` without a proposal in a protected
  scope. It covers that one event. The event of the new action gets the same
  protection.
- **No close beside a proposal.** The action is refused while a proposal is pending,
  as the waiver is today.
- **The command is a command.** It names the revision of the run it was decided on,
  is idempotent under its key, and its event carries the actor, the reason and the
  reference of the evidence.

"No compensation is outstanding" is established under the run lock from the history,
as `checkedStack` in `internal/store/stack.go` does for a compensation: every
registered or carried compensation has its completion or its waiver. An empty list in
the snapshot is not enough. This was raised by the third Codex review and belongs to
the design of item 37.

With BPM installed, closing takes two people and a signed statement, as the deployed
composition does today when a key is set. One person cannot close there.

### 6. Recovering one's own run

The rule that the person who started a run cannot recover it becomes a policy of the
core. It is on by default, so behaviour does not change, and a deployment can turn it
off. The agent that wrote the proposal marked this recommendation as the one it was
least sure of, because turning the rule off loosens what `main` enforces.

### 7. Cost limits

The mechanism is in the core as metering that does not know what is being metered. A
reservation has to commit in the same transaction as the dispatch, or the limit does
not hold. That is the reason D10 gave, and it stands. Prices, models and quotes belong
to the AI module.

A budget is created and funded through the core's metering, not through a case. Today
the root budget of a turn is read from `wf.case_record` (`agents.go`), so a
composition with the AI module and without BPM would have no budget to reserve
against. Funding therefore stays with the core, and only the provisioning of a case
belongs to BPM.

Whose budget a turn draws on when the AI module runs without BPM is not decided. It
is settled before item 39. Until then nothing may open a new budget for each task,
because that would remove the limit.

The specification draws this boundary differently, and the difference is open.
[Accounting](../../spec/tessora-0.6.1/spec/docs/accounting.md) separates the funding
authority from the metering service, says that the controller cannot modify counters,
and has the controller commit a `HELD` turn only after the whole metering transaction
has committed and returned a verified reservation receipt. This record and D10 ask
for the reservation in the same transaction as the dispatch, which is what
`reserveUsage` in the store does today. Which of the two holds, and what moves if the
specification's does, is settled with item 39.

### 8. Human intervention

The core provides the wait, the reply from outside, the timeout, the contract check on
the reply, and the operator's pause, resume, cancel and restart. BPM provides who does
the work and how it is signed: assignment, inbox, claim, forms, sign-off rules,
delegation, reminder, escalation and cases.

Without BPM a run stops at a wait node and an outside system answers it with its own
identity: a sign-off system, a ticket system or a chat bot. The core checks that this
identity may reply to this wait, that the reply names the visit that is waiting now,
and that its outcome is one the node allows. A late or repeated reply loses to
whatever settled the wait first. Opening a wait no longer requires a case record.
That last point reaches further than the check in `workflow.go`: continuation and
`wf.signals` assume a case too, and item 36 has to change both.

### 9. Agents

To the core an agent is a worker. A flow sends it work through a task node on a pool,
and the agent's Runtime claims and reports like any other. The second lease and the
`agent.v1.*` dispatch are removed, so an operator's pause and drain reach an agent
without further work. Today they do not: the relay mode of the sidecar has no session
(`internal/runtime/agent.go`).

An agent's output is a proposal. The core checks it against the task's output
contract, as it does for any task. A flow that needs a person to confirm adds a wait
node of the core, and uses a human task of BPM only when it needs roles and sign-off
rules. "Start an agent after approval", which is code in `human.go` today, becomes an
edge in the Pack's flow.

Two consequences have to be designed before item 39. On `main` a task whose lease
expires is dispatched again, up to the third claim (`recovery.go`), and a failure that
the worker reports opens an incident at once. Phase 3, which is not merged yet, adds a
new dispatch after a retryable failure. For an agent either kind of new dispatch can
repeat a model call that was already paid for. Today a lost reply of an agent turn stops in
an incident and keeps its hold. An agent task therefore needs a rule of its own: an
attempt whose outcome is unknown is not dispatched again by itself. And the calls
between approval code and agent code have to be cut before the files move, so the
callback that runs inside the core's transaction is part of item 35, not of item 38.

### 10. Authentication and authorization

| Subject | Owner | On `main` today |
|---|---|---|
| Accounts, passwords, sign-in | The outside identity system, over OIDC | As decided |
| Verifying a token, the session, the identity of a worker or service, and deriving a trusted actor and tenant | Core | As decided. A request cannot name its actor |
| Authorization of core resources: release a flow, start, read, cancel, reply to a wait, operator actions, which identity may serve which pool | Core, one entry | Not one entry yet. `access` in `identity.go` serves a member's session. The lab API calls the store directly to start, read and cancel, and role checks are spread over functions |
| Members of the core roles | Core, the smallest table that does it | In `wf.member` together with unit and manager |
| Business authorization: who may approve, amount thresholds, no approval of one's own request, delegation | BPM | In `human.go` and in incident review |
| An agent's identity and tool permissions | The agent uses a worker identity. The grant that the core issues at claim is the upper bound. Tool permissions are set in the AI module and cannot exceed it | An agent has its own role. A worker cannot choose its grant (`workerGrant` in `grants.go`) |
| Access record | Core | `access` writes an allow or a deny to `wf.audit` for the outcomes it classifies. A request that fails authentication, or that ends in another error such as a conflict, returns before the row is written |

The core authenticates the person. BPM adds conditions in the same transaction, and the
actor on the event is the person the core verified. BPM does not call the core under a
service identity and attach an actor. That would break the rule in
[`AGENTS.md`](../../AGENTS.md) that no caller selects the actor. If BPM later becomes a
separate service, it needs the Bridge's mechanism of an independent issuer.

A Pack may grant only resources under its own namespace. Permissions on core resources
are defined by the core alone. Today a built-in Pack's grants are appended to the
permission matrix after three checks: each has three fields, none is empty, and Casbin
accepts them (`internal/policy/access.go`). Nothing checks whose resource a grant
names.

### 11. Domain Packs

A bundle declares the modules it needs. A Pack that declares a module that is not
installed is refused when it is loaded, and a node whose handler is not registered is
refused when the flow is compiled. A bundle without a declaration uses the core alone.
The declaration arrives with a new `apiVersion` of the bundle. A signed bundle of today
is not signed again.

`HumanPolicy`, `CompareOnApproval`, the invitation handle and the name
`procurement.purchase` leave `internal/domainpack`, and `PurchaseCommand` leaves the
store.

### 12. Order

Items 34 to 37 are phase 3a. They start after phase 3 is merged and are finished
before the first tag of phase 4. Item 34 lands before or with item 35, so that the
guard exists while the files move. The reason is that the first release fixes
what people take the product to be, and by then the core should assemble and pass its
gate alone. Phase 4 moves later by the time these take. That time was not estimated.
Items 38 to 40 wait until after phase 4.

| Item | Step | Changes behaviour |
|---|---|---|
| 34 | Two rules in the architecture check. The core does not import BPM or the AI module, and those two do not import each other. Each core file that names a table of a module is listed, and the list only shrinks | No |
| 35 | Draw the boundary. The core defines the wait, timer, incident policy and authorization interfaces and a callback inside its transaction. The approval, case, incident review and external write review files move to a BPM package that the binary registers. `reconciliation.go` is split and not moved whole, because `continuity.go`, `fleet.go` and the readiness check of `cmd/control` use its checks. No route is added or removed: the deployed composition still answers `404` for human tasks and cases | No |
| 36 | The generic wait. `wait` needs no case, in `workflow.go`, in continuation and in the signal table. A general reply entry with its own authorization and a contract check. `human` becomes a handler that BPM registers | Adds behaviour, and needs a migration |
| 37 | A replaceable incident policy. The written role names move into policy. The default policy of the core adds closing by one operator when no compensation is outstanding, under the four rules of section 5 | Adds behaviour |
| 38 | The Domain Pack interface: capability declaration, the approval and purchase parts leave the Pack interface and the store, and a Pack grants only its own resources | Yes |
| 39 | Agent turns become ordinary tasks, with a rule that an attempt of unknown outcome is not dispatched again by itself. Metering no longer knows about cases | Yes |
| 40 | Tables move apart. `wf.member` is split into core members and organization data, and the tables of BPM and of the AI module move to their own schemas, with an installation of the core alone. The row policies that isolate tenants are installed on schema `wf` today and have to cover the new schemas. Not done until a user needs it. It is the hardest step to take back | Yes |

## What stays as it is

- The snapshot `spec/tessora-0.6.1/`. This record moves `main` toward what the snapshot
  draws, with interfaces inside one process where the snapshot has the Bridge.
- The non-negotiable rules of [`AGENTS.md`](../../AGENTS.md). None is loosened.
- Decision D9.
- [`contracts/workflow.schema.json`](../../contracts/workflow.schema.json). The node
  kind `human` is kept, and stored flows keep running.
- The six events of approval and incident review keep their names and the shape of
  their data when their code moves. The chain reads each event's sequence, type, id
  and data (`chain.go`), so stored events verify as before only if a moved writer
  produces the same type and data. How the per-event chain of phase 3 hashes an event
  was not read again for this record.
- URLs of the control API through item 35, which mounts nothing new. Item 36 adds the
  reply entry. Mounting human tasks and cases in the deployed composition is a step of
  its own that the owner has not asked for.
- ADR 001 to 007.
- The candidate editions 0.6.2 and 0.6.3.

## What this revises

- **D10.** Strict checks on a human approval and responsibility assignment were
  "built into the engine, off by default". They are now in BPM, in the core's
  transaction. The reason D10 gave, that they must commit with the state transition,
  is kept, and the one-transaction interface is how. Hierarchical budgets stay in the
  core as neutral metering. Agent turns and model quotes were plugins under D10 and
  are the AI module here.
- **Work list items 14, 15, 16 and 18.** Item 14 belongs to BPM. Item 15 is split:
  reservation and settlement are core metering, and liability review is BPM. Item 16
  is split: agent turns are the AI module, which is item 39, and the review of an
  external write is BPM. The audit explanation of item 18 is a read-only report of BPM.
- **Human tasks and cases in the deployed composition.** When the owner asks for them,
  they are mounted by registering routes of BPM, not by moving lab routes under item 6.
  No item of this record mounts them.
- **The row policy of migration 018** is a rule of BPM on a table of the core. It
  stays through items 35 to 37, and item 40 settles where it lives.
- **The phase 1 gate** reviews an incident with two people on Kubernetes. The deployed
  composition keeps BPM for that gate, and a second gate runs with a composition that
  links neither module. That second gate also has to show that the approval behaviour
  is absent there, because a gate that only passes with the core alone would also pass
  if the behaviour had stayed in the core. A refused `human` node does not show it by
  itself: a signed bundle is compiled with a catalog that has no assignments
  (`internal/domainpack/bundle.go`), so such a flow is refused today for that reason.
  The gate needs the pair: the same flow is accepted with BPM and refused without it
  because no handler is registered.
- **`tests/mutants.json`.** Six of its 94 mutants point at files that move:
  `incident-second-person`, `incident-initiator`, `incident-signature`,
  `approval-owner`, `approval-evidence` and `budget-limit`. Their paths change in the
  pull request that moves each file.

## Not verified

- Nothing was built or run for this record. The statements about `main` come from
  reading the code at `19e8303`.
- The largest cost is in item 35. The files that move call unexported functions of the
  store to lock a run, build a transition, append history and authenticate. Those have
  to become interfaces of the core first. How many there are was not counted. Of 112
  test files in `internal/store`, `internal/transport` and `cmd/server`, between 14
  and 20 call the functions that move: a text match on the exported method names of
  the ten files gives 20, and the Codex review counted 14 direct callers. The first
  version of this record said 21, which could not be reproduced.
- Whether a run in `INCIDENT` can be cancelled was not read.
- How the events of a human decision refer to its row in `wf.decision` was not read.
- Whether the reply route of item 36 falls under the pinned client contract was not
  checked. [`contracts/openapi.json`](../../contracts/openapi.json) is pinned by
  `profiles/legacy-supported-v4.json` and compared by `tests/parity.py`.
  `TestRouteParity` compares the mounted routes with the route list and the groups of
  the profile. If the route is added to that API, it needs a new profile
  version, as [ADR 007](ADR-007-worker-http-retired.md) did.
- Read, not run: `Parse` in `sdk/go/pack/pack.go` accepts one `apiVersion` and refuses
  a bundle whose bytes differ from its own canonical encoding, so it refuses a bundle
  with a field it does not know. Item 38 therefore needs a parser that accepts a
  second `apiVersion` beside today's. A Controller from before item 38 refuses the new
  bundle, which is the safe direction.
- The phase 3 branch was compared with this plan when the proposal was written. It
  changed no file of `internal/kernel` and none of the files that move. It and item 35
  both edit `store.go`, `persist.go`, `recovery.go` and `live.go`, which is why item 35
  waits for phase 3 to merge.
- The package names were not chosen by this record. Item 34 took `internal/bpm` and `internal/ai`, in `tests/architecture.json`.

## Review of 1 January 2027

Two independent read-only reviews by Codex of the first version of this record
(`26dae2a`). Nothing was built or run by them or for the corrections. Each point below
was then read in the code by the agent that wrote this record, unless it says
otherwise.

| Finding | What changed here |
|---|---|
| One operator cannot close an incident on `main`. A waiver removes one compensation and the run stays `INCIDENT` | Context, the incident policy row, section 5 and item 37. The owner was asked again and chose to add the action, limited to an incident with no compensation outstanding |
| The store appends some thirty kinds of event, not six | Context |
| "About 2,200 lines" was not reproducible | Context now gives the ten files and 2,064 lines and says what is not counted |
| Item 35 said that no URL changes and also that human tasks reach the deployed composition | Item 35 mounts nothing. Mounting is a separate step |
| The ledger of external writes needs `ValidReconciliationKey` and `reviewPolicy` | "External writes without BPM" in section 1. Open for the owner, closed until then |
| The guard was outside phase 3a, and an import rule misses SQL and broker dependencies | Item 34 is in phase 3a and has a second rule. The gate of the core alone must show that approval is absent |
| A reply to a wait needs its own authorization and one winner | The wait and reply row, section 8 and item 36 |
| A wait with no case fails at continuation, and a signal needs a case | The wait and reply row and item 36, which now needs a migration |
| Approval code and agent code call each other | Context and section 9. The callback moves to item 35 |
| An agent as an ordinary task can repeat a paid model call on retry | Section 9 and item 39 |
| Installation, cancellation, tree reads, compaction and restore assume both modules | Context, with the 17 files, and item 40. Only the table references were read, not each code path |
| "Identity is verified in one place" and "every allow and deny is written" were too broad | Context |
| `cmd/control` mounts recovery and incident review only on conditions, and a bundle declares no route | Context. That a bundle Pack declares no route was not read |
| The decision record description fits only an incident proposal, and "21" test files was not reproducible | The decision reference row and "Not verified" |
| The work list gave case provisioning to the engine | Work list, "M2 capabilities to carry over" |

A second review by Codex, of `51974ae`, found the descriptions of the one-operator
close consistent and asked for these further corrections. The points marked "read"
were read in the code for this record. The others are recorded as Codex stated them.

| Finding | What changed here |
|---|---|
| "What stays" still said that the store appends six events, and that the chain does not look at the type. Read: `chain.go` reads sequence, type, id and data | "What stays as it is" |
| Pack grants are checked for more than length. Read | Section 10 and item 38 |
| A close by one operator must not downgrade a scope that requires two people, and migration 018 protects only the waiver. Read: the policy of migration 018 | Four rules in section 5, item 37 and the gate of phase 3a |
| With the AI module alone, nothing said where a budget comes from. Read: `agents.go` reads the root budget from the case | Section 7 and the work list. Funding is the core's |
| A refused `human` node can pass for the wrong reason. Read: a bundle compiles with a catalog that has no assignments | "What this revises", the phase 1 gate, and the gate of phase 3a |
| Restart does not depend on the reconciliation key and targets a failed child run. Read | Context and the incident policy row |
| The sentence on new dispatch mixed `main` and phase 3. Read: `recovery.go` | Section 9 |
| The core install script leaves out six tables and still installs human task, case and agent tables. Read | Context |
| Operator routes of `cmd/control` exist only with member sign-in, and the deployed test does not probe general case routes. Read | Context |
| An authenticated request can still end without an audit row. Read: `access` returns other errors before the row | Context and section 10 |
| Authorization is not behind one entry: the lab API calls the store directly. Read: `http.go` | Context, section 2 and section 10 |
| The compile check for a `human` node is partial. Read: `workflow.go` blocks at run time when the Pack has no `HumanPolicy` | The capability declaration row |
| `TestRouteParity` does not compare OpenAPI | "Not verified" |
| `reconciliation.go` cannot move whole. Read: `continuity.go`, `fleet.go`, `cmd/control/main.go` | Item 35 |

A third review by Codex, of `59d7e31`, read only the two passages that were new: the
four rules of section 5 and the funding of a budget. It found their statements about
`main` true and asked for three sentences to be corrected: "To revert" now says that
item 37 needs a migration and that its row policy outlives a code revert, the gate of
phase 3a in the work list names its composition exactly, and section 7 marks the
budget of a turn without BPM as undecided. It also raised two points for the design
of the items, recorded in sections 5 and 7: the check for outstanding compensations
(read: `stack.go`) and the boundary that the accounting specification draws (read:
the cited lines of `accounting.md`).

## To revert

Before item 35 there is nothing to revert but this record and the entries that point
to it. Item 35 moves code and adds interfaces without a migration, so it can be
reverted as a code change. Item 36 changes how a signal is stored. Item 37 needs a
migration for the row policy that refuses the close event in a protected scope. That
policy stays in place when the code of item 37 is reverted, for as long as any writer
that can issue the close command may still be running. Items 38 to 40 change a bundle
format, a dispatch path and the database. Each of those five needs its own migration
path when it is written.
