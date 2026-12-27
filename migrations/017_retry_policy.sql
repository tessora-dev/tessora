BEGIN;
DROP POLICY IF EXISTS obsolete_only ON wf.sweep_retry;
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
COMMIT;
