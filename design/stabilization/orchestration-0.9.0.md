# 0.9.0 workflow orchestration

This backend adds structured parallel waits to the wf/v1 reader. The release
digest covers the graph and its lock. Existing M1 graphs keep their implicit
all-of behavior. The [B03 examples](../b03-workflow.md) retain their aliases.
No new service endpoint or database migration is required after 014.

## Run a mixed graph

From the repository root with local dependencies installed, run

```sh
TESSORA_DOMAIN_PACK=maintenance@1.2.0 go run ./cmd/tessora validate examples/maintenance/pack/triage.yaml
sh tests/integration.sh -timeout 5m -v -run 'TestOrchestration|TestNestedGenerations|TestParallelContracts|TestTriage'
```

The [maintenance example](../../examples/maintenance/pack/triage.yaml)
evaluates an inspection decision and a local triage agent in parallel.
The new pack edition pins the agent contract and prefix classification rule.
The agent computes a priority suggestion only. A trusted host supplies pure,
bounded functions with no I/O. The platform does not grant a model credentials,
tools or authority to approve anything. The previous two maintenance editions
retain their original readers and reject the triage graph.

## Branches and bounded returns

Use reciprocal fork and join pairs. For example, these three tasks can run
independently and two successful arrivals release the join.

```yaml
apiVersion: wf/v1
kind: Workflow
namespace: lab
name: quorum
version: 1.0.0
start: split
nodes:
- {id: split, kind: fork, pair: merge, edges: {a: one, b: two, c: three}}
- {id: one, kind: task, uses: text.echo@1.0.0, bind: {text: one}, edges: {ok: merge}}
- {id: two, kind: task, uses: text.echo@1.0.0, bind: {text: two}, edges: {ok: merge}}
- {id: three, kind: task, uses: text.echo@1.0.0, bind: {text: three}, edges: {ok: merge}}
- {id: merge, kind: join, pair: split, uses: "quorum:2", edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {winners: $nodes.merge.output.branches}}
```

- Set join `uses` to `all`, `any` or `quorum:N` with N from one to the
  number of named branches. Multiple edges from a single branch do not
  create extra votes. A vote means that control reached the join. An
  explicit reject or timeout edge routed to it also counts. Incidents
  stop the run. This is not a voting protocol for authorizing payments.
- The fork visit identifies the generation. The run lock orders competing
  arrivals. An immediate winner may skip unstarted branches. The output
  lists winning labels in sorted order. Only values guaranteed on every
  applicable path may be read downstream. Partial joins exclude individual
  branch outputs. A timeout cannot supply a receipt.
- Nested forks retain their enclosing branch. A conditional edge may return
  to a previous step. Every node on a cycle needs `maxVisits` from 1 to 100.
  The extended graph budget is 1,024 visits. Exceeding a bound opens
  `LOOP_LIMIT`. See [the two-generation test](../../internal/kernel/parallel_test.go).
- Live waits are visits in the SQL snapshot. A run can be RUNNING while
  also waiting for a human, a signal or a child barrier. Pending is a
  compatibility cursor. A command resumes one visit. Multiple active waits
  for the same scoped correlation still cause `AMBIGUOUS_WAIT`.
- Pause starts only on a running root without open waits. A draining
  attempt can subsequently register waits. Resume requires the pinned
  reader and checks still-valid signals received before the original
  deadline before rotating queued dispatch IDs. Pausing never extends
  deadlines. Approved actions and consumed facts remain in audit history.

## Call a published workflow or map over objects

Publish the child first in the same tenant and namespace. Insert its
64-character lowercase release digest after `release:` in the parent.
The parent lock includes the digest. Validate locally, then publish and
start through the existing release and run commands. Local validation
cannot confirm the existence of a database release.

```yaml
- {id: one, kind: call, uses: "release:<digest>", deadline: 1h, bind: {input: $input}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {child: $nodes.one.output.result}}
```

For a batch, replace the two nodes with

```yaml
- {id: many, kind: map, uses: "release:<digest>", bind: {items: $input.items}, edges: {ok: done}}
- {id: done, kind: end, outcome: COMPLETED, edges: {}, bind: {list: $nodes.many.output.results}}
```

The map accepts up to 16 objects and returns summaries in input order.
An empty map returns an empty array immediately. All children must complete.
The parent waits for active children until the barrier deadline, 24 hours
by default. The scheduler resolves the barrier under parent then child locks.
A live child at timeout or an unsuccessful child causes `CHILD_FAILED`.
A late tick can collect children already completed within their windows.

At publication and start the store checks transitive release pins, active
status and text package access. A tree of published dependencies allows
eight levels below the root, 512 child runs and 8,192 visits in total.
Admission charges worst-case fan-out and bounded iterations. Large trees
may hold the root transaction open during creation. A child cannot change
a case ID or revision. Extended children inherit that context. Human
assignment and action authorization use the existing case and member checks.
Only the root admits an owner. No independent child spending authority is
created. Application approval hooks that launch work are rejected in
cancellable branches and child releases.

Retiring a dependency prevents new admission. Existing runs retain their
pins. Pack compatibility checks include references reachable through live
or unretired releases. Cancellation closes outstanding attempts, tasks,
timers and descendant waits in the same transaction. It does not erase
facts or reverse prior decisions. Workers still use the permission-free
pure task catalog. Native service writes cannot be loaded as child workflows.

## Deployment and evidence

Upgrade every scheduler, control process and result consumer in a namespace
before admitting a new graph. Older readers cannot interpret the multi-wait
snapshot. To roll back, stop new admissions and drain or cancel affected
runs with the compatible reader first. Retain historical readers and data.
This change adds no command to replay or compensate external writes.

[Integration cases](../../internal/transport/orchestration_test.go) cover
missing and retired graph dependencies, parent deadlines, cancellation, pause,
approved actions, worker leases and ordered child summaries.
[The broker test](../../internal/transport/orchestration_broker_test.go)
uses a test HTTP server, a real SDK worker, a separate result consumer and
PostgreSQL row contention. These tests exercise local services. They do
not establish cross-host failover, production load limits or release approval.
