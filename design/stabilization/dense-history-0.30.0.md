# Dense workflow history 0.30.0

## ADR-020 · Verified event ranges

The [0.29.0 recovery API](long-chains-0.29.0.md) keeps its request and
response shapes. Use `events` with a limit of 1–256. Treat the cursor as
opaque. Persist it only after processing a page. Event summaries contain
generation, run, sequence and type. The initial read still verifies the
full frame and adjacent seals against PostgreSQL history. No database
session or in-memory cache needs to survive the request.

When the page and lookahead stay in one generation, the signed cursor
also binds a verified view of the generation and its neighbors. This view
includes positions, release digests, layout nonces and final sequence
numbers. The database assigns a fresh nonce whenever a run changes.
Runtime history is append-only, sequence numbers start at one and the
initial scan requires a dense prefix. A new row cannot fit inside that
prefix. Administrative row changes invalidate the relevant layouts.
A statement trigger rejects truncation. Do not bypass the triggers or
replace parts of a sealed database.

The next request rechecks scope, membership, adjacency, reverse links,
latest state and the view. An unchanged view allows a range scan on the
existing scoped sequence key. The server folds the new events into the
authenticated prefix in sequence order. The API verifies the view again
before returning. A separate structural index narrows the startup check
to workflow boundary records. Recovery still checks both directions and
never repairs evidence automatically.

An append, cut, compaction, restore or different layout requires full
validation again. A 0.29 cursor is first verified with its original
prefix algorithm. Reusing a cursor on a different branch with the same
sequence numbers can fail with HTTP 409. Retry a revision conflict with
the same cursor. Investigate persistent conflicts and reconcile by run
and sequence. A missing-evidence incident requires investigation before
further progress. Never discard the cursor to skip a conflict.

## Upgrade

1. Drain old writers and operators. Back up the entire database including
   chain positions and cursor keys. Finish pending handoffs. An installation
   older than 029 must also follow the [029 backfill](long-chains-0.29.0.md).
2. Apply [030](../../migrations/030_dense.sql) after 029. Use a migration
   role with ownership rights on `wf.runs`, `wf.history` and the 029
   `wf.chain_complete()` function plus schema creation rights. Earlier
   grants for column references alone are insufficient. Do not grant
   these privileges to a scheduler. Plan for an exclusive table rewrite
   of runs, additional disk space and index construction on history.
   Existing Compose volumes require explicit migration. Fresh Compose
   initialization installs 029, 030, isolation and binding in that order.
3. Check login binding and startup recovery in each scope. Analyze
   `wf.history` and `wf.runs` after bulk import. Retain normal row-level
   policies and all three 030 triggers. Restore into an empty cell and
   validate the handoff before activation. Only the derived service flag
   and layout nonce are excluded from the runs projection of the seal.
4. For binary rollback stop maintainers, leave the additive schema in
   place and drain new writers. A 0.29 reader cannot consume a new
   stamped cursor. Reconcile from the last confirmed range before
   switching readers. Never mix versions during an active handoff.

## Background compaction and restore

The [maintainer](../../cmd/chain-maintainer/main.go) is a separate Go
process suitable for a supervisor. Each invocation drives one operator
decision to completion. It has no database, worker or broker credentials.
There is no global policy deleting history or automatically choosing
workflows. Each POST uses the normal recovery authorization and audit path.

Enable workflow recovery and OIDC. Obtain the completed tail ID, revision,
target and lastGeneration from a fresh segments response. Use a trusted
HTTPS origin and an owner-only regular file containing a current operator
session token. Keep the file outside the checkout and the token out of
shell arguments. For example, retain two full predecessors with

```sh
go run ./cmd/chain-maintainer -endpoint "$ORIGIN" -namespace "$NS" \
  -tail "$LATEST" -revision "$REVISION" -target "$TARGET" \
  -reference OPS-30 -keep 2 -limit 64 -interval 250ms -token-file "$SESSION_FILE"
```

The latest generation always stays full. Choose keep equal to lastGeneration
for a full restore. Only duplicate event arrays are rewritten. The first
pass performs eligibility checks. The second rechecks each range and
the completed tail under lock before writing. Each accepted request commits
its receipt, progress, audit and any layout change together.

A lost response or transient gateway failure retries the same command up
to twice. Restart the process with the same operator and parameters to
walk existing receipts. No local checkpoint file is required. If receipts
have expired, obtain current progress and reconcile the ticket, keep,
revision and epoch before authorizing a fresh target. A repeated finished
job returns historical receipts. Use segments to check current state.

An expired session, revocation, competing decision, invalid receipt or
exhausted retry budget stops the process. Fix the cause before resuming.
Stopping the process leaves committed work intact. To fence further
steps use [abortBatch](long-chains-0.29.0.md) with the current target,
then start a distinct restore decision if needed.

## Reproduction and limitations

Run the following in the checkout with local images, Go and nats-server.

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_DENSE_SCALE=1 sh tests/integration.sh -race -timeout 10m -v -run '^Test(Dense|Chain|DataflowMigration|Barrier|Segment)'
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments TESSORA_CHAIN_SCALE=1 sh tests/integration.sh -race -timeout 15m -v -run '^TestChainScale$'
TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30m sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$'
```

The [dense fixture](../../internal/transport/dense_test.go) seeds 100,000
synthetic events in one generation. The [query probe](../../internal/transport/dense_budget_test.go)
checks the actual range rows and frame queries after replacing connections.
The [mixed test](../../internal/transport/mixed_test.go) reads this fixture
alongside two other tenants performing live work, compensation, trigger
delivery and crash recovery. This is a paced correctness exercise. It
does not measure peak capacity. The [evidence record](../backlog.md)
distinguishes synthetic data, timed runs and scope.

Cold reads and changing layouts retain the 64 MiB reconstruction guard
per frame. Dense reads optimize a stable history. A continuously changing
tail may incur repeated full verification. The reducer still writes its
restart snapshot on transitions. Startup work still grows with the
number of generations. No compiler budget, effect policy or signature
rule changes.
