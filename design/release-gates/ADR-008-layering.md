# ADR 008 · An orchestration core, with process management and agents as optional modules

**Decided by the owner on 1 January 2027.** The owner asked that the core of Tessora be
workflow orchestration only, that approval and accountability sit one layer above it,
and that a Domain Pack can be used without that layer. A layering proposal then put
seven questions with a recommendation for each, and the owner accepted all seven on that
day. The wording of this record was written by an agent after the decision. It revises
owner decision D10 of the [work list](../worklist.md#owner-decisions) and is recorded
there as D11. No code has changed. The work is items 34 to 40 of the work list.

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
| `internal/store/incidents.go`, `reconciliation.go`, `effect_review.go`, `operator.go` | The role names `workflow-operator` and `effect-reconciler` are written in the code. The initiator cannot review or recover their own run. Two people and a signed statement close an incident when a reconciliation key is set, and one operator may waive when it is not |
| `migrations/018_incident_review.sql` | A restrictive row policy on `wf.history` that names `COMPENSATION_WAIVED` and `incident_policy` |
| `internal/store/cases.go`, `purchase.go`, `grants.go`, `review_flow.go` | Cases and documents, purchase commands, bid grants |
| `internal/store/agents.go`, `budget.go` | An agent turn bound to a case, with its own lease and the subject `agent.v1.*`. Budgets of two fixed levels with limits written in the code |
| `internal/domainpack/runtime.go` | `HumanPolicy` and `AssignmentPolicy` with amount, currency and threshold. The extension name `procurement.purchase`. `CompareOnApproval`, `InvitationHandle` and `AgentFlow` on the Pack interface |
| Schema `wf` | Run, history, member, authority, delegation, human task, decision, case, purchase, budget and agent turn tables side by side |

`internal/store` is one Go package of 13,980 lines with one `Store` type. About 2,200
of them are the files above: roughly 1,700 for approval, cases, incident review and
purchase, and the rest for agent turns and budgets. Six events are appended by the
store and not by the kernel: `HUMAN_OPENED`, `HUMAN_NOTIFICATION`,
`INCIDENT_REVIEW_PROPOSED`, `INCIDENT_REVIEW_REJECTED`, `INCIDENT_CLOSED_FAILED` and
`COMPENSATION_WAIVED`.

Three things are already as the target wants them.

- The bundle format of a Domain Pack (`sdk/go/pack/pack.go`) has editions and tasks and
  no approval content. `examples/maintenance` has no human task. The compiler already
  refuses a `human` node when the Pack supplies no assignments
  (`internal/compiler/extended.go`).
- Identity is verified in one place. `NewSession` in `internal/store/identity.go`
  accepts a verified OIDC issuer and subject, does not create members, and takes no
  role from a claim. A request cannot name its actor or tenant
  (`internal/policy/principal.go`). Every allow and deny is written to `wf.audit`.
- Pause, resume and cancel are in the core (`internal/store/actions.go`).

The deployed composition `cmd/control` mounts recovery, incident review, Runtime and
Pack routes. Human tasks, cases and procurement are mounted only by the lab server
`cmd/server` (`internal/transport/access.go`).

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

### 2. Interfaces of the core

| Interface | The core provides | A module uses it to | On `main` today |
|---|---|---|---|
| Wait and reply | A node opens a wait and records the handler's name and the input. A reply is checked against the node's output contract and the run continues on the named edge. The core handles the timeout | BPM turns a wait into a human task and replies when it is decided. Without BPM an outside system calls the reply API | The kernel has it (`Resume` in `reducer.go`). The reply is not checked against a contract, and no general entry exists outside the store |
| Timer callback | A handler sets a named timer on a wait and is told when it is due | BPM sends reminders and escalates | `wf.timers` has `reminder`, `escalate` and `timeout` |
| Incident policy | The core defines the legal actions: restart, waive compensation, close as failed. It asks the policy before each | The default policy is one person with the operator role, and a record. BPM replaces it with two people and a signed statement | Both exist, chosen by whether a reconciliation key is set |
| Authorization | One entry. The core's own check first, then the conditions a module adds | BPM adds manager, limit, delegation and the ban on approving one's own request | `policy.Access` is an interface. Role names are also written in several functions |
| One transaction | A handler runs in the core's transaction | The decision record of BPM commits or fails with the state transition | True today, with no boundary |
| Decision reference | An event carries the digest of a module's decision record | A record of BPM can be found from the history | The whole statement is written into the event |
| Capability declaration | Loading a Pack checks that the modules it declares are installed. Compiling checks that each node's handler is registered | A Pack declares `bpm`, `ai`, both or neither in its bundle | The compile check exists. The declaration does not |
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

One person with the operator role closes an incident, and the action is recorded. This
is what `main` does when no reconciliation key is set. With BPM installed, closing
takes two people and a signed statement, as the deployed composition does today.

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

### 8. Human intervention

The core provides the wait, the reply from outside, the timeout, the contract check on
the reply, and the operator's pause, resume, cancel and restart. BPM provides who does
the work and how it is signed: assignment, inbox, claim, forms, sign-off rules,
delegation, reminder, escalation and cases.

Without BPM a run stops at a wait node and an outside system answers it with its own
identity: a sign-off system, a ticket system or a chat bot. The core checks only that
this identity may reply to this wait. Opening a wait no longer requires a case record.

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

### 10. Authentication and authorization

| Subject | Owner | On `main` today |
|---|---|---|
| Accounts, passwords, sign-in | The outside identity system, over OIDC | As decided |
| Verifying a token, the session, the identity of a worker or service, and deriving a trusted actor and tenant | Core | As decided. A request cannot name its actor |
| Authorization of core resources: release a flow, start, read, cancel, reply to a wait, operator actions, which identity may serve which pool | Core, one entry | The entry exists (`access` in `identity.go`). Role names are spread over functions |
| Members of the core roles | Core, the smallest table that does it | In `wf.member` together with unit and manager |
| Business authorization: who may approve, amount thresholds, no approval of one's own request, delegation | BPM | In `human.go` and in incident review |
| An agent's identity and tool permissions | The agent uses a worker identity. The grant that the core issues at claim is the upper bound. Tool permissions are set in the AI module and cannot exceed it | An agent has its own role. A worker cannot choose its grant (`workerGrant` in `grants.go`) |
| Access record | Core | Exists. Every allow and deny is written to `wf.audit` |

The core authenticates the person. BPM adds conditions in the same transaction, and the
actor on the event is the person the core verified. BPM does not call the core under a
service identity and attach an actor. That would break the rule in
[`AGENTS.md`](../../AGENTS.md) that no caller selects the actor. If BPM later becomes a
separate service, it needs the Bridge's mechanism of an independent issuer.

A Pack may grant only resources under its own namespace. Permissions on core resources
are defined by the core alone. Today a built-in Pack's grants are appended to the
permission matrix with a check of their length only (`internal/policy/access.go`).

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

Item 34 can be done at any time. Items 35 to 37 start after phase 3 is merged and are
finished before the first tag of phase 4. The reason is that the first release fixes
what people take the product to be, and by then the core should assemble and pass its
gate alone. Phase 4 moves later by the time these take. That time was not estimated.
Items 38 to 40 wait until after phase 4.

| Item | Step | Changes behaviour |
|---|---|---|
| 34 | A rule in the architecture check: the core does not import BPM or the AI module, and those two do not import each other | No |
| 35 | Draw the boundary. The core defines the wait, timer, incident policy and authorization interfaces. The approval, case, incident review and external write review files move to a BPM package that the binary registers | No |
| 36 | The generic wait. `wait` needs no case. A general reply entry with a contract check. `human` becomes a handler that BPM registers | Adds behaviour |
| 37 | A replaceable incident policy. The written role names move into policy | Adds behaviour |
| 38 | The Domain Pack interface: capability declaration, the approval and purchase parts leave the Pack interface and the store, and a Pack grants only its own resources | Yes |
| 39 | Agent turns become ordinary tasks. Metering no longer knows about cases | Yes |
| 40 | Tables move apart. `wf.member` is split into core members and organization data, and the tables of BPM and of the AI module move to their own schemas. Not done until a user needs it. It is the hardest step to take back | Yes |

## What stays as it is

- The snapshot `spec/tessora-0.6.1/`. This record moves `main` toward what the snapshot
  draws, with interfaces inside one process where the snapshot has the Bridge.
- The non-negotiable rules of [`AGENTS.md`](../../AGENTS.md). None is loosened.
- Decision D9.
- [`contracts/workflow.schema.json`](../../contracts/workflow.schema.json). The node
  kind `human` is kept, and stored flows keep running.
- The six events that the store appends keep their names, so the history and the hash
  chain of existing runs are not affected. The chain is computed for each event and
  does not look at its type.
- URLs of the control API, through items 35 and 37.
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
- **Human tasks and cases in the deployed composition.** They reach `cmd/control` with
  BPM, not as a move of lab routes under item 6.
- **The row policy of migration 018** is a rule of BPM on a table of the core. It
  stays through items 35 to 37, and item 40 settles where it lives.
- **The phase 1 gate** reviews an incident with two people on Kubernetes. The deployed
  composition keeps BPM for that gate, and a second gate runs with the core alone.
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
  test files in `internal/store`, `internal/transport` and `cmd/server`, 21 use the
  functions that move.
- Whether the reply route of item 36 falls under the pinned client contract was not
  checked. [`contracts/openapi.json`](../../contracts/openapi.json) is pinned by
  `profiles/legacy-supported-v4.json` and compared by `tests/parity.py` and
  `TestRouteParity`. If the route is added to that API, it needs a new profile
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
- The package names are not chosen. `internal/bpm` and `internal/ai` are a suggestion.

## To revert

Before item 35 there is nothing to revert but this record and the entries that point
to it. Items 35 to 37 move code and add interfaces without a migration, so each can be
reverted as a code change. Items 38 to 40 change a bundle format, a dispatch path and
the database, and each needs its own migration path when it is written.
