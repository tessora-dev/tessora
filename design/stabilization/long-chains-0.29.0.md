# Long workflow chains 0.29.0

## ADR-019 · Ordered positions and reversible batches

A generation is a root run, starting at zero. The existing
[trace and compact](chain-0.28.0.md) operations still cover up to 4096
generations in a single request. Use the indexed API below for long chains.
This does not raise the compiler, continuation, retry or task limits.

Every ordinary root start and continuation inserts its scoped position in
the same PostgreSQL transaction as the corresponding event. A composite
foreign key requires the exact previous run at generation minus one.
The position table locates the evidence. It cannot replace the history.
Positions, batch progress, receipts and retention audits have separate roles.
Runtime roles can only read and append positions and progress. The two
generated history columns make reverse edge probes indexable under forced RLS.

## Upgrade and rollback

1. Drain all previous writers and recovery clients. Reserve a maintenance
   window and enough disk space for a rewrite of the history table. Apply
   [029](../../migrations/029_chain.sql) as the history owner after 028.
   Reinstall [tenant policies](../../deploy/tenant-isolation.sql) as the
   cell owner before enabling logins. Existing Compose volumes require this
   upgrade separately.
2. Backfill each existing scope through its bound login. Use trusted scope
   values. For example, in psql with ON_ERROR_STOP enabled,

   ```sql
   BEGIN;
   SET LOCAL wf.tenant = 'acme';
   SET LOCAL wf.ns = 'lab';
   SELECT wf.index_chains();
   SELECT wf.chain_complete();
   COMMIT;
   ```

   Expect true. A rerun preserves existing positions and root cursor keys.
   Missing or inconsistent links block Rebuild even when operator recovery is disabled.
   Repair the underlying evidence before retrying. Service tasks and nested
   executions are outside the root index. Analyze the new indexes after
   backfill. Keep old and new schedulers separate.
3. Keep both new tables, including the random root cursor keys, in every
   backup. The planned handoff seal includes their contents. Restore the
   entire sealed database before validation. Never rebuild a position table
   over a sealed backup. Fresh cursor keys invalidate outstanding cursors.
   Finish old handoffs before upgrading. If rolling back, first restore full
   snapshots, finish or stop any batch, and verify all generations. Retain
   the additive schema and rerun scoped backfill before upgrading again.

## Operator calls

Use OIDC, workflow recovery and an authorized workflow operator other than
the initiator as in [0.28](chain-0.28.0.md). Send the following
[commands](../../contracts/workflow-recovery.schema.json) to
`POST /v1/namespaces/{namespace}/registry/runs/{id}/recovery`.
Always supply Idempotency-Key. Reads accept any indexed root generation.
Writes address the completed latest generation. Use fresh keys for distinct
requests. Repeat a lost write with its original body and key.

### Locate and follow

```json
{"action":"segments","from":9876,"through":9876,"limit":1}
```

The response includes root, latest, lastGeneration, revision, status,
batch, target and segment summaries. The bounds are inclusive. Omit both
for a listing from zero. Use lastGeneration for the last segment. Each
page verifies the requested frames, adjacent seals and reverse edges.
This verifies a local range. To inspect the entire chain, walk every page.
Use limit 1–256 for reads and batches. When more is true send the returned
cursor with the same action and a limit, omitting both bounds.

```json
{"action":"events","from":40,"limit":128}
```

Events contain generation, run, sequence and type only. A final empty poll
may omit the events array. Persist the returned cursor **after** processing
the page. With no through bound, poll again with the cursor even when more
is false. Newly appended events in the same generation precede events of
its successor. A fixed through bound never moves to a later generation.

The cursor authenticates the scope, root, operator, operation, position,
upper bound and evidence at the boundary. Segment listings also bind the
current target. Restart a listing after a revision or storage change.
Event cursors bind the last delivered prefix and survive lossless layout
changes. If the tail changes during a read, retry the same cursor. If it
continues to conflict, recheck the original range and reconcile by run and
sequence before resuming. Never silently advance a rejected cursor.

### Compact or restore

Copy target and revision from a page response. For example, substitute
the current 64-hex digest for the placeholder below.

```json
{"action":"compactBatch","target":"<target>","revision":7,"reason":"history_limit","reference":"OPS-29","keep":2,"limit":128}
```

Each call commits at most one batch. The first pass (check) checks all
segments and their child trees before rewriting any copies. The second
pass (apply) rechecks each range and the completed tail under lock, rewrites eligible duplicate
arrays and verifies reconstruction before commit. The most recent run
always remains full. Keep counts additional full predecessors. Set keep
to lastGeneration for a full restore. Eligibility follows 0.28, including
the exclusions for unknown operations, open work and superseded incidents.

Use the returned target on every subsequent request. The batch fields are
phase, epoch, nextGeneration, keep, reference and changed. NextGeneration
resets at the transition to apply. Changed counts rewritten predecessors
in the current batch job. Stop at done. After an interruption, query any
generation and resume using the current target and the same ticket and keep.
There is no unattended background job. The completed tail lock, checked
target and unique epoch serialize concurrent operators. Each commit also
advances the 0.28 retention audit count. A layout round trip cannot reuse
an earlier decision. Legacy compact is blocked during check or apply.

Use abortBatch with the same reference, revision, target and reason,
omitting limit and keep, to stop future work. Committed changes remain
readable. To undo them, start a new full restore. A conflict requires a
fresh read. Investigate MISSING_EVIDENCE before any further work.

## Reproduction and bounds

```sh
sh tests/upgrade_015.sh
TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 6m -v -run '^Test(Chain|DataflowMigration|Barrier|Segment)'
TESSORA_CHAIN_SCALE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -timeout 12m -v -run '^TestChainScale$'
```

The [scale fixture](../../internal/transport/chain_scale_test.go) creates
10,001 synthetic generations and 20,002 events in PostgreSQL. It verifies
ordered scans, original snapshot and ledger digests, and overlapping reads
and live workflow work during blocked writes. [Operator tests](../../internal/transport/pages_test.go)
cover real cutovers, cursor conflicts, scope, lost responses, rollback and
resumption with new database connections. Each read still reconstructs
the ledger of each visited segment, including the boundary frames. The
64 MiB decoded-input guard is per reconstructed segment. Small event pages
in a single huge generation can repeatedly read the same history. Budget
for this cost and for the full scoped startup check. Results measure local
fixtures only. See the [evidence record](../backlog.md) for observed limits.
