# K05 / B03 · Complex workflow lifecycle and recovery 0.39.0

This additive wf/v1 profile builds on [typed composition](composition-0.38.0.md).
It needs compatible API, scheduler and recovery binaries and the existing
workflow recovery configuration. Drain older readers before admitting new
graphs or transferring compensation entries. Roll back only after draining
those runs. There is no new database role or migration. Assignment policies,
domain evidence and external writes remain outside this extension.

## Inspect before acting

POST to `/v1/namespaces/{namespace}/registry/runs/{id}/recovery` with the
existing scoped session, CSRF protection and idempotency key. Use
`{"action":"tree"}` on a root segment. A workflow operator independent of
the initiator gets one database snapshot. Direct child and service targets
are denied. The [request schema](../../contracts/workflow-recovery.schema.json)
does not accept an actor or extra filters for this action.

- The result includes root, revision, canCancel, canResume, restartTargets
  and nodes. The two booleans describe state eligibility. Existing action
  authorization still applies. A timer marks a pending signal with
  awaitsSignal. Human tasks show visit, state and deadline. Work shows
  visit, state, epoch and expiry. No inputs, assignees, correlation values,
  worker tokens or approval documents are returned.
- Nodes include parent, visit, ordinal, generation, depth, current, release,
  state, revision, incident, undoDepth and afterUndo. Old generations remain
  inspectable. Current identifies the latest generation along each edge,
  including terminal nodes. The incident field gives the last opening code.
  The limit is one root plus 512 children and eight descendant levels.
- Use the existing segments action for the timeline. Inspect each root
  separately to see its descendants. A checkpoint leaves the physical
  children and their proofs with the predecessor.

## Replace one failed leaf

For a target returned by the tree, submit a fresh request such as

```json
{"action":"restart","target":"<failed-run-id>","revision":7,"reason":"transient_failure","reference":"OPS-39"}
```

The revision belongs to the root segment. The target is advisory. The
transaction locks from root to leaf, verifies current edges, parent input,
pinned releases, generation, remaining budget, authoritative failure and
attempt disposition, and checks the original ancestor deadlines. Stale
commands fail. A retry with the same key and body returns the receipt.
The new run belongs to the same ordinal. Earlier generations and successful
siblings remain intact. A nested replacement records DESCENDANT_RESTARTED
at the root and the authorization and child events at its immediate parent.

Declare bind.restarts on a typed call or Map with a pure leaf. All-of
parallel branches are eligible. Early-release paths, inherited-case targets,
trigger-bound replacement, compensated forward calls and whole handler
restarts are excluded. An unknown outcome, expiry or rejection gives no
authority to replace work. Cancel at the root to retire an in-flight tree.

## Continue and compensate

Use the existing operator continue command at a single settled root call or
Map window with the same release. Mixed graphs require a manual checkpoint.
An open child, an active human task, outstanding work, an unresolved retry
or an expired deadline blocks the transfer. Completed human decisions in
children stay with those children. Roots with their own human-task rows
remain ineligible. No live branch moves between runs.

The transaction preserves control state, ordered results, initiator and
absolute deadline. A successful compensated call still awaiting collection
registers its receipt in the closing segment. The successor records
COMPENSATION_CARRIED in order and refers back to each original run and
visit. Cancelling before the first scheduler tick still reverses that call.
Repeated continuation cannot register the same result again.

A handler can compose pinned pure subflows. Only an explicitly budgeted,
definitively failed pure leaf inside that handler can be replaced. The
outer stack waits for the whole handler before advancing to the preceding
entry. Independent child undo stacks and automatic external resubmission
remain forbidden. Original registrations and settled outputs are checked
when carrying and dispatching entries. A mismatch stops progress.

For a failed reversal, use the [incident review](incidents-0.13.0.md)
procedure. With signed review enabled, each waiver is checked against the
carried evidence and requires separate proposal and approval. Waiving one
layer leaves the incident open. It never creates a completion receipt or
starts the next handler.

## Reproduce

From the repository root with the local integration prerequisites, run

```sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 6m -v -run '^TestLifecycle'
```

[Lifecycle scenarios](../../internal/transport/lifecycle_test.go) cover
nested replacement, scope and evidence checks, simultaneous retries,
cancellation, human and signal waits, Map windows, reversal, signed review,
and a parallel join. The fixtures use local services and synthetic evidence.
They do not certify a production deployment or an external provider.
