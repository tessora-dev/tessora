# Subworkflows and parallel data processing 0.26.0

## ADR-016 · A published child per input position

A typed [control workflow](control-0.25.0.md) can call another workflow
or apply one release to a bounded list. Each child has its own run, history
and normal worker leases. The parent owns the input order, release pin,
deadline and restart allowance. Business rules and task implementations
stay in Domain Packs.

Start with the [echo child](../../examples/echo-row.yaml) and the
[batch parent](../../examples/ordered-batch.yaml). Run from the repository root.

```sh
go run ./cmd/tessora validate examples/echo-row.yaml
go run ./cmd/tessora validate examples/ordered-batch.yaml
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestComposition'
```

Publish the child first. Use its graph digest in both parent references.
Changing the namespace or a locked definition requires revalidating the
child and updating those pins. CLI validation checks each graph locally.
Publication and root admission resolve the entire tree in the authenticated
tenant and namespace, check active releases and compare the child input
and every successful end against the parent's contract. A running parent
retains the original digest even if that release is later retired.

For input `{"rows":[{"label":"one"},{"label":"two"},{"label":"three"}]}`
the example calls the child once with `begin`, then launches two rows.
Even if `two` completes first, the third row starts only after the first
two succeed. The summary is equivalent to the following JSON.

```json
{
  "header": "begin",
  "ordered": [
    {"text": "one", "position": 0},
    {"text": "two", "position": 1},
    {"text": "three", "position": 2}
  ]
}
```

## Bindings and limits

Use `data`, `control: {version: 1, vars: {}}`, `uses: "release:<digest>"`
and one `ok` edge. The [control schema](../../contracts/workflow-control.schema.json)
allows the two node kinds. The compiler checks the bindings.

- A `call` takes `bind.input` as an object path or a field map of paths
  and scalar literals. Read its result through `$nodes.first.output.result`.
- A `map` takes `bind.items` as a bounded array path. Object elements
  can pass through directly. To reshape each element, set `bind.project`
  to a field map of paths. Within this projection `$item` names the element
  and `$index` its zero-based position. Other visible paths retain their
  parent scope. A subsequent Map can read `$nodes.batch.output.results`.
- Declare `bind.returns` as the closed field schema of one successful
  child summary. The child must declare typed inputs. Omitted defaulted
  fields keep their absence until child initialization. Result declarations
  exclude defaults and artifacts. Child graphs cannot receive object
  capabilities or declare caseId or revision as data inputs.
- Omit both `limit` and `window` for 16 each or supply both under `bind`.
  Set limit to 1–256 and window to 1–16 within that limit. The source
  maximum must fit. An empty list produces `[]` immediately. Each batch
  waits for all its members. One deadline covers every batch and retry
  of that visit and defaults to 24 hours.
- Admission counts maximum visits, collection sizes and every potential
  replacement against depth 8, 512 descendants and 8,192 tree visits.
  The projected input envelope and collected output envelope each have
  a 64 KiB limit using Go JSON encoding, including escaping and wrappers.
  Oversized aggregates raise `LIMIT_EXCEEDED` without a partial result.

## Evidence and recovery

The parent transaction records the frozen visit, child rows, history and
dispatches together. `WAIT_OPENED` binds the release and projected input
digest. `CHILD_STARTED` binds the visit, index, generation, child ID,
release digest and normalized input digest. Before advancing or replacing
an item the engine checks the stored binding, latest generations and
completion evidence under locks. The final barrier orders by ordinal,
validates each result and records `CHILDREN_COLLECTED` with count and digest.
An inconsistent batch stops with `MISSING_EVIDENCE`. Cancellation closes
live descendants and timers in the same transaction.

Restarts are off by default. The example opts into one restart per row.
Enable `TESSORA_WORKFLOW_RECOVERY=1` and configure the operator role as
described in [workflow recovery](recovery-0.11.0.md), or remove
`bind.restarts` from the example before publishing. Only sequential root
visits with eligible pure leaf children accept 1–3 replacements per item.
Once the batch settles, a confirmed task failure can hold the barrier.

A different authenticated workflow operator requests `status` on the
root recovery endpoint and uses the returned revision and one target for
`restart`. A replacement gets a new run and generation at the same ordinal.
The previous incident stays in history. Successful siblings remain untouched.
Unknown outcomes, expired windows, exhausted allowances and stale attempts
cannot authorize another dispatch. A failed batch provides no downstream
array. This profile has no partial-result mode or automatic retry of writes.

## Rollout

Keep migrations through 028 and the tenant policies in place. Upgrade
readers, writers and schedulers together before admitting the new graphs.
No new tables, worker protocol or recovery endpoint are required. Earlier
untyped call and Map graphs retain their existing contracts. Automatic
segmentation and in-flight version migration exclude graphs with these
child barriers. Keep compatible readers until such runs finish.
