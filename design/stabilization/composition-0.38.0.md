# K05 / B03 · Advanced workflow composition 0.38.0

## Scope

Use the existing `wf/v1` control profile with typed data. The change is
additive. No new endpoint, migration, service role or worker credential is
needed. Deploy compatible readers on every scheduler before publishing a
graph with the new bindings. Keep the old release and its Pack available
for pinned executions. Drain incompatible graphs before rollback.

## Case-bound children

Declare a non-null string `caseId` with positive minimum length and a
non-null integer `revision`, both without defaults, on the parent and
the target. Set `bind.inheritCase: true` on a pinned call or Map. For
example, a Map can project a separate correlation value per item.

```yaml
bind:
  inheritCase: true
  items: $input.references
  project: {reference: $item}
  returns: {text: {type: string, minLength: 1}}
  limit: 8
  window: 2
```

The caller cannot map either reserved field. The root start checks the
active case and owner. Each child launch window checks the admitted
parent input and active case revision in the same scoped transaction.
The engine adds the two fields to a fresh input object. Each child keeps
its own run, visit, task and timer identities. Choose distinct correlation
values for simultaneous waits on one case. Assignment, evidence terms
and correlation fields come from the installed Domain Pack. A typed
human step cannot use an approval hook that starts additional work.

A quorum releases once. A losing branch is cancelled and late work cannot
advance it. A parent timeout closes the child window even before the next
timer sweep. Process restart resumes durable waits. In 0.38 these graphs
keep human authority and undo state on the current run. See
[lifecycle recovery](lifecycle-0.39.0.md) for the 0.39 manual transfer
rules at settled checkpoints.

## Bounded nested work

Publish [echo-row](../../examples/echo-row.yaml) before
[nested-batch](../../examples/nested-batch.yaml) in the same namespace.
If the namespace changes, recompile the leaf and pin its new digest in
the parent. The inner loop skips a batch on `skip`, exits that group on
`stop`, and otherwise maps the labels with at most two children per window.
A root can admit at most 4 × 3 × 8 × 2 = 192 leaf executions in this graph,
including the one optional replacement per ordinal.

Enable workflow recovery for the retry example. An independent operator
can replace a definitively failed pure leaf using the current root revision
and recovery target. Other ordinals keep their existing results. Inherited
cases and compensated calls reject a restart budget. Unknown outcomes
and expired leases never authorize this replacement.

## Reverse handling

On a sequential root call, set `bind.compensate` to a different
`release:<digest>`. The handler must accept the declared return object
and pass the pure trigger checks. It receives no inherited case identity.
The parent registers a handler only as it collects a successful result.
On cancellation, rejection or a supported definite failure, each queued
handler checks the outstanding registration order and both copies of its
input against committed child history. A mismatch opens
`COMPENSATION_INVALID`. Completed handlers are excluded from later steps.

Cancelling a running pure child discards its unfinished work. Only settled
calls are reversed. An ambiguous result keeps the stack for investigation.
A failed or ambiguous handler stops the sequence. This mechanism never
resubmits external writes. Provider-specific reconciliation and the
effect ledger retain their own authorization and receipt requirements.

## Reproduce

Use the local prerequisites in [integration.sh](../../tests/integration.sh).
The integration run needs Docker and nats-server on PATH. It starts
disposable services and uses synthetic cases, identities and signals.

```sh
go run ./cmd/tessora validate examples/nested-batch.yaml
go test -race -count=1 ./internal/compiler -run '^TestAdvanced'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 5m -v -run '^TestAdvanced'
```

Check for passes of AdvancedBounds, AdvancedParallel, AdvancedUndo,
AdvancedNestedRetry and AdvancedMapCase. A skipped suite leaves the
corresponding behavior unverified. The cases exercise local recovery and
database contention. They establish no distributed outage or throughput
guarantee.
