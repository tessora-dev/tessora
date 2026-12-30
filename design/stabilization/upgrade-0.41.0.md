# K05 / B03 · Dynamic workflow upgrades 0.41.0

Use the [0.40 recovery endpoint](continuity-0.40.0.md) with an authenticated
workflow operator, the scoped session and CSRF protection. Enable
`TESSORA_WORKFLOW_RECOVERY=1` and provide OIDC. Apply migration 033 after
032 as the table owner, then reapply `deploy/tenant-isolation.sql` and
verify the login bindings. Roll out all API servers, trigger consumers,
schedulers and other admission clients together before starting a job.
Older writers cannot enforce the drain. The gate is in the store.
Do not downgrade while a fence is needed.

## Operating a change

POST to `/v1/namespaces/{namespace}/registry/runs/{id}/recovery` using
one root ID throughout. Its immutable release is the source. The operator
must be independent of that root's initiator. Choose an anchor whose
initiator will not operate the job. Use a fresh Idempotency-Key per step.
On response loss repeat the same key, actor, anchor and body. Reusing a
mutation key with a changed command conflicts. Read status separately
after a retry, since the original receipt records its own transaction.

1. Publish the destination and check dependencies, including parents and
   triggers pinned to the source. Plan with a change ticket.

   ```json
   {"action":"planUpgrade","release":"<destination-id>","reference":"OPS-41"}
   ```

   Save the returned job ID. The response includes release-wide issues,
   plus the number of active, compensating and incident roots recorded
   in the scoped inventory. Source and destination must differ. The
   inventory excludes service runs and descendants. A plan does not
   redirect traffic or reserve execution state.

2. Scan and inspect. These commands take the returned job ID.

   ```json
   {"action":"scanUpgrade","job":"<job>","limit":16}
   {"action":"upgradeStatus","job":"<job>","limit":32}
   ```

   Scan processes pending roots first and revisits the oldest blocked
   items. Each scan or advance handles 1–32 items. Status reports phase,
   source and destination release IDs, ticket, totals by result (missing
   means zero), and 1–64 items per page at most. Pass the returned
   `after` value on the next status request. Restart pagination after
   drain adds items. Each page reflects the latest committed job state.
   An operator's own roots are hidden from their page and cannot be
   migrated by that operator. Another independent operator can use
   the same anchor and job. Totals cover the entire job.

   Every eligible checkpoint reports all incompatible contracts in
   stable order. A positive probe runs the actual cut and rolls it back.
   Busy or paused roots can only receive a negative result until they
   reach a safe checkpoint. No payload is included. The existing single
   preview retains its first issue and adds the issues list.

3. Resolve baseline incompatibilities, wait for zero pending entries,
   and use `{"action":"drainUpgrade","job":"<job>"}`. At least one
   candidate must be ready or awaiting a safe point. Concurrent admission
   can cause 409. Retry with the same key. The transaction fences the
   source and adds intervening roots. Scan additions before moving them.
   Start new work explicitly on the target. The gate also rejects new
   parents that require the old release. Existing trees keep their
   deadlines, tasks, timers and ordinary scheduling. A wait may be
   consumed before the operator acts. Automatic and individual root
   cuts cannot bypass the drain.

4. Run `{"action":"advanceUpgrade","job":"<job>","limit":8}` repeatedly.
   Counts in the receipt refer only to this batch. A locked, changed,
   unsafe or inconsistent root stays on the source. Review issues and
   rescan. The actual transfer checks revision, owner, pinned readers,
   visited nodes, workflow identity, higher version, wait, child evidence,
   leases and compensation rules again. Active human authority, unknown
   effects, active loops and parallel forks do not transfer. A settled
   result records that the old root ended or was continued independently
   before the fence. It does not claim a move by this job.

5. Use `pauseUpgrade` and `resumeUpgrade` with just the job ID between
   batches. Pause holds the gate and leaves running workflows alone.
   After process failure read status or replay the interrupted command.
   A job row lock serializes operators. A per-item savepoint isolates
   typed failures. Unexpected storage failures abort the whole bounded
   batch including its receipt. Investigate persistent failures before
   retrying. Each committed move includes the successor, original timer
   transfer, history links, job progress and audit in one transaction.

6. Use `finishUpgrade` only when all entries are migrated or settled.
   This keeps old admission closed. `reopenUpgrade` explicitly releases
   that gate after finish. `abortUpgrade` ends a planned, draining or
   paused job and releases its gate. Neither operation reverses migrated
   work or overrides permanent retirement. If an incident requires a
   same-version retry, abort before normal incident handling. Never
   replay an unknown external write to finish a job.

## Evidence and scope

Join wf.upgrade_log to wf.upgrade_job using tenant, ns and job ID.
The append-only log retains phase changes and per-root decisions with
operator, time, revision, issue codes and successor. Source, destination,
creator and ticket are immutable to the runtime. Checkpoint manifests
include all three tables when populated. No external approval, routing
change, deployment or cross-cell coordinator is implied by this API.

Use `TESSORA_TEST_TMPFS=1 TESSORA_LOAD=segments sh tests/integration.sh -race -v -run '^TestUpgrade041'`.
For the separately timed capacity case add `TESSORA_UPGRADE_SCALE=1`
and run only TestUpgrade041Capacity without race instrumentation.
It creates ten thousand real roots with one settled Map window and
9,999 pending echo tasks. It verifies one move and 9,999 blocked roots.
It does not measure ten thousand successful transfers.
