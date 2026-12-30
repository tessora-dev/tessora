# Token execution and joins

> **Status · Baseline · 0.1 baseline for `wf/v1`.** Target design: [runtime](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/runtime.md), [transitions](../spec/tessora-0.6.1/spec/frozen/tessora-0.4.7-errata-2/docs/transitions.md). Where they disagree, record it in implementation status. The owner decides whether the design or the code changes. See the [documentation map](README.md) and [implementation status](implementation-status.md).

## One transition
Lock the execution row, verify expected revision and terminal state, then consume the triggering token once. Allocate a visit ID, resolve inputs, validate them and write the next state. Create ready tasks, timers or user work with deterministic uniqueness keys. Increment the revision and append events and outbox rows before commit. Workers run outside this transaction.

![fork diagram](../design/fork.svg)

## Convergence rules
An exclusive choice consumes one token and emits one. An exclusive merge passes each arrival. A parallel fork persists the expected branch set before dispatch. Key arrivals by scope, fork visit and branch. The last unique arrival sets released once and emits a successor. A retry retains the branch key. A loop creates a fresh fork visit.

An unselected path creates no token. Reject arbitrary inclusive merges in v1. A structured conditional fork may use its frozen selected set in a later profile. On branch failure, apply the scope error route and cancel siblings. A late success cannot release a cancelled join.

## Dynamic work
Freeze map items and indices before scheduling. Empty maps return an empty list. Bound outstanding children, preserve input order and record failures by index. The default requires all. Threshold mode evaluates after all settle or deadline. Close the set atomically and ignore late arrivals for routing. Children inherit the root budget and cannot widen grants.
