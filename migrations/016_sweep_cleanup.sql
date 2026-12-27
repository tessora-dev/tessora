BEGIN;
-- Runtime may prune retry metadata only. Existing scoped RLS still applies.
CREATE INDEX sweep_retention ON wf.sweep_retry (tenant,ns,retry_at,lane,item);
-- The application cursor limits work. Independently protect recent and
-- live retries even from a direct DELETE under a runtime login.
CREATE POLICY obsolete_only ON wf.sweep_retry AS RESTRICTIVE FOR DELETE USING (
 retry_at < now() - interval '24 hours' AND (
  (lane='lease' AND NOT EXISTS (
    SELECT FROM wf.tasks t WHERE t.tenant=sweep_retry.tenant AND t.ns=sweep_retry.ns
     AND t.id=sweep_retry.item AND t.state='RUNNING' AND t.epoch<=sweep_retry.generation))
  OR (lane='timer' AND NOT EXISTS (
    SELECT FROM wf.timers t JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run_id)
    WHERE t.tenant=sweep_retry.tenant AND t.ns=sweep_retry.ns AND t.id=sweep_retry.item
     AND NOT t.cancelled AND t.fired_at IS NULL AND r.revision<=sweep_retry.generation))
 ));
GRANT DELETE ON wf.sweep_retry TO tessora_runtime;
COMMIT;
