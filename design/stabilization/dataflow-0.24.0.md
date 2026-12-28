# Workflow dataflow 0.24.0

## ADR-014 · Pin the projection with the workflow

An optional `data` member selects a closed input contract on a `wf/v1`
workflow. The compiler validates this extension separately and includes
it in the graph digest. Capability digests bind task port types. Existing
graphs omit `data` and retain the old contracts and digest encoding. Keep
transformations specific to an application in a Domain Pack.

See [the runnable workflow](../../examples/dataflow.yaml) and the
[declaration and descriptor schema](../../contracts/workflow-dataflow.schema.json).
Run `go run ./cmd/tessora validate examples/dataflow.yaml` from the root.
The following input selects the name, retains the list and preserves
the explicit null. The omitted fields become `active=true` and `score=0`.

```json
{"user":{"name":"Ada","tags":["review","internal"],"note":null}}
```

### Mapping rules

* Declare each field as string, boolean, integer, number, object, array or
  artifact. Use closed `properties` for objects and `items` with
  `maxItems` from 1 to 1024 for arrays. Each object has 1 to 64 fields.
  The root is depth zero. Depth is at most eight. The encoded declaration
  is limited to 32 KiB. Omit zero-valued options, including false nullable.
* All declared fields are required unless a scalar default supplies a
  missing value. Defaults apply during start and are persisted in the run
  input. Explicit null requires `nullable: true`. False, zero and empty
  values are present. String lengths count code points. Numbers use JSON
  binary64 with absolute value below 2^53. Use a Pack-defined string for
  exact decimal semantics. No defaults on case identity or array items.
* A binding selects a complete value by field name, e.g.
  `$input.user.name` or `$nodes.fetch.output.record.label`. A reference
  to the whole input is allowed only without artifacts. Use `$$` to escape
  an initial dollar. Nested literal containers are data. There is no
  script evaluation, indexing, string conversion or traversal through a
  nullable field. Only integer to number widening is implicit.
* Supported nodes are pure tasks, fork, join, signal wait and end.
  A wait requires the existing correlation contract, caseId and revision.
  A producer must be available on the incoming path. Parallel completion
  order does not choose a value. Early joins cannot assume that a losing
  branch produced a result. Invalid declarations or paths fail validation.
  Bad start data is rejected before creating a run. Missing required
  evidence on projection opens an incident. The submitted and normalized
  input, each projection and the complete serialized dispatch each have
  a 64 KiB ceiling. Account for envelope metadata when sizing a task.
* Go Pack authors use `pack.Port(pack.Shape{...})` to define canonical
  complex ports up to 8 KiB. Short forms are `string` (nonempty),
  `boolean`, `number`, `integer` and `artifact`. Only the first two
  are available without the extension. An artifact is an input port.
  A task may emit derived typed values. The host validates worker output.

## Passing large values

1. With the same non-worker execution session that will start the run,
   POST bytes to `/v1/namespaces/{namespace}/flow-objects`. Supply a bearer
   credential, an Idempotency-Key and exactly `application/json`,
   `text/plain` or `application/octet-stream`. Send 1 to 1,048,576 bytes.
   JSON and text require UTF-8. JSON must parse. The 201 response is the
   descriptor with `id`, `media`, `size` and `sha256`. Repeating the
   request with the same key returns the original receipt without
   extending its staging lifetime. Changed content with that key conflicts.
2. Declare up to eight required top-level artifact fields. Bind a task
   directly, for example `file: $input.attachment`. Pass the returned
   descriptor as the value of `attachment` at start. The transaction
   checks the actor, scope, digest, length, media and age before recording
   the pin. The broker receives only the descriptor. Nested references,
   literal grants, artifact outputs, child attachment and triggered
   attachment are unavailable.
3. Inside a Go SDK task handler call `sdk.ReadInput(ctx, "file")`. The SDK
   uses the current attempt and epoch to GET
   `/v1/namespaces/{namespace}/tasks/{id}/inputs/{port}`. The server checks
   the worker, task, pool, lease, grant, run and pinned port. Successful
   reads are audited. Both ends verify content and the SDK refuses redirects.
   Renewal preserves the attempt. A stale or revoked worker cannot read.
   Worker code needs no database credentials. Treat returned bytes as
   untrusted application data and keep them out of logs and task results.
   These routes extend the execution API independently of the frozen
   legacy OpenAPI inventory. The external process runner has no automatic
   byte expansion.

## Operation and recovery

Apply [028](../../migrations/028_dataflow.sql) after 027, rerun
[tenant isolation](../../deploy/tenant-isolation.sql), verify the login
bindings and upgrade every writer before admitting typed releases. An
existing Compose volume requires the same manual upgrade. Preserve the
tables on rollback and drain typed executions before reverting readers.

A fresh attachment expires after 24 hours. A retained run pins its objects
indefinitely, including while waiting. [Continuity](continuity-0.23.0.md)
copies the predecessor's pins in the cut transaction. A changed input
declaration, default, reader node, capability pin or artifact port binding
blocks migration that would grant new access. Use a new explicit start
for changed contracts. Keep both tables in database dumps. A planned
handoff seals their rows and rejects missing data.

Run `psql -X -v tenant=TENANT -v ns=NAMESPACE -f deploy/flow-object-gc.sql`
with a scoped maintenance operator on the intended database. Each pass
removes at most 100 expired, unpinned objects and respects recovery fences.
The runtime has no update or delete grant on either table. Retention of
pinned content follows run retention. There is no automatic unpin job or
tenant storage quota. Budget storage and backups accordingly. This version
uses PostgreSQL bytea and bounded reads. Streaming, remote object stores
for these ports and generated artifact outputs remain future work.

## Reproduce

Use disposable PostgreSQL, SeaweedFS and JetStream with the local test
runner. The transport suite exercises a real SDK handler and a published
sample Pack. The dedicated handoff mode also restores a damaged dump.

```sh
go test -race -count=1 -run '^TestDataflow' ./internal/compiler ./sdk/go
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 4m -v -run '^TestDataflow'
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=checkpoint sh tests/integration.sh -race -timeout 6m -v -run '^Test(PureHandoff|Handoff.*)$'
```
