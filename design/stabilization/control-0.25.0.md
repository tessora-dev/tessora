# Workflow control 0.25.0

## ADR-015 · Structured control in the typed graph

Authors opt in with `control.version: 1`, a `vars` object and the [typed
data declaration](dataflow-0.24.0.md). The engine selects the separate
[control schema](../../contracts/workflow-control.schema.json) only for
these graphs. The compiler also validates the closed data shapes, node
bindings and control paths. The graph and capability lock determine the
plan digest. Existing releases retain their schemas and reader paths.

Use the [runnable workflow](../../examples/control.yaml) with an input such
as `{"items":["one","skip","two","stop","three"]}`. With the echo worker
it dispatches `one` and `two`. The summary contains count 2, last value
`two` and the original execution ID. The skip and stop cases never invoke
a worker. Run these commands from the repository root.

```sh
go run ./cmd/tessora validate examples/control.yaml
go test -race -count=1 -run '^TestControl' ./internal/compiler
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 4m -v -run '^TestControl'
```

## Authoring

| Kind | Binding | Edges |
| --- | --- | --- |
| `if` | `when` is Boolean | `then`, `else` |
| `switch` | `value` and `cases` mapping 1–32 labels to distinct comparable literal scalars | one per label plus `default` |
| `set` | variable names mapped to expressions evaluated against one prior frame | `ok` |
| `while` | `when`, `limit` | `body` if true, otherwise `done` |
| `doWhile` | `when`, `limit` | `body` once before the first test, then as for while |
| `forEach` | `items` is a path to a non-null array, plus `limit` | `body` in array order, `done` at the end |
| `continue` | none | `ok` to the innermost header |
| `break` | none | `ok` to that header’s `done` target |

The body normally returns to its own header. Each loop declares a limit
of 1–100 iterations. Conditions are checked again after continue. A false
condition after the final permitted iteration completes normally. A true
one produces a `LOOP_LIMIT` incident. For Each freezes the collection on
entry and rejects excess items before executing the first one. The array
schema can admit more items than this particular loop can process.
An empty array goes directly to done. The compiler bounds nesting at
eight and total visits at 1,024 including final header tests, multiplying
inner budgets by the enclosing limits. It rejects arbitrary cycles,
manual visit budgets, jumps across an active fork and early terminal
nodes inside a loop.

```yaml
control: {version: 1, vars: {n: 0}}
data:
  limit: {type: integer, default: 2}
nodes:
- {id: first, kind: while, bind: {when: {lt: [$vars.n, $input.limit]}, limit: 10}, edges: {body: step, done: finish}}
- {id: step, kind: set, bind: {n: {add: [$vars.n, 1]}}, edges: {ok: first}}
- {id: finish, kind: end, outcome: COMPLETED, bind: {count: $vars.n}, edges: {}}
```

### Expressions and scope

Use literal scalars, paths or a single operator with an array of operands.
For example, `{and: [{present: [$input.note]}, {not: [{isNull: [$input.note]}]}]}`
requires an explicitly submitted non-null field. The interpreter has no
clock, random source, script execution or application callbacks.

* `present` tests original top-level input membership before defaulting.
  `isNull` tests a resolved value. Nullable values require these operators.
* `and` and `or` short-circuit across 2–16 operands. `not` negates a Boolean.
  `eq` and `ne` compare typed scalars. `lt`, `le`, `gt`, `ge` compare
  numbers or strings. `add` and `sub` use bounded JSON numbers with
  magnitude below 2^53. Invalid evaluation opens `INVALID_EXPRESSION`.
* `in` tests scalar membership in an array, `contains` tests substrings
  and `size` counts array elements or Unicode code points. Each expression
  permits 128 terms and depth 12 from the root. Escape a leading dollar
  in expressions with `$$`. Switch case constants are already literal.
* `$input` and `$nodes.<id>.output` follow declared, available paths.
  Carry body results to a loop condition via `set` because the header
  must be valid on initial entry. `$item` refers to the innermost loop
  when it is a For Each. `$index` starts at zero in each loop body.
  Header expressions see the enclosing scope. `$execution.id` is the
  original run ID and `$execution.release` is the pinned plan digest.
* Declare up to 32 scalar variables within 8 KiB. A `$vars` field
  inherits its initial type. Integral values including 0.0 infer integer.
  A nonempty string initializer keeps a nonempty guarantee. An empty
  initializer permits empty strings and cannot satisfy a required nonempty
  port. Assignments respect these guarantees throughout execution.
* Fork visits copy the parent frame into each branch. Branch assignments
  stay local. Use an all-of join with `bind: {picked: left}` to select the
  named branch's final value. That branch must have a possible assignment.
  A path that skips it retains the inherited value. Concurrent writes to
  one variable require selection. Partial joins discard branch frames and
  cannot export variables. A join must finish before its parent loop exits.

## Recovery and rollout

The existing PostgreSQL snapshot, visit, history and outbox transactions
carry the control state. No additional migration follows 028. Upgrade all
readers and writers before admitting control graphs. The frame set includes
the original execution, input presence, loop entry visits, indices and
frozen items. A fork visit and label identify a branch. Each iteration
creates fresh visits and task identities. `CONTROL_STEP` stores the
selected edge and frame digest, with the active iteration when present.
Control events omit raw items and variable values. A frame set exceeding
256 KiB retains the last sealed state and produces `LIMIT_EXCEEDED`.

At a [supported checkpoint](continuity-0.23.0.md), continuation preserves
the original execution, visit budget and variables. A retry carries the
failed pure task's bound input. Completed tasks retain their individual
output digests even after later iterations replace the visible output.
A result with unknown outcome stays in incident handling. A repeated
message cannot authorize a second transition. Live control graphs refuse
cross-release migration. Finish the pinned run or start a separate run
under the new release with explicit inputs.

This profile combines control with pure catalog tasks, typed signal waits,
forks, joins and terminal summaries. Object access still requires a direct
authorized input port. External effects, human actions, child workflows
and parallel Map remain outside this profile. Domain decisions and
connectors belong to Domain Packs. Sequential For Each provides no
parallel throughput guarantee.
