\set ON_ERROR_STOP on
-- Run as a database maintenance principal. One bounded batch per call.
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL lock_timeout='5s';
SELECT set_config('wf.tenant', :'tenant', true), set_config('wf.ns', :'ns', true);
SELECT pg_advisory_xact_lock_shared(hashtextextended(:'tenant'||'/'||:'ns'||'/restore',1));
WITH expired AS (
 SELECT o.tenant,o.ns,o.id FROM wf.flow_object o
 WHERE o.tenant=:'tenant' AND o.ns=:'ns'
 AND o.created_at<=now()-interval '24 hours'
 AND NOT EXISTS (SELECT FROM wf.flow_pin f WHERE (f.tenant,f.ns,f.object_id)=(o.tenant,o.ns,o.id))
 AND NOT EXISTS (SELECT FROM wf.recovery_fence WHERE tenant=:'tenant' AND ns=:'ns')
 AND NOT EXISTS (SELECT FROM wf.restore_check s WHERE s.tenant=:'tenant' AND s.ns=:'ns' AND NOT resumed
 AND NOT EXISTS (SELECT FROM wf.restore_check r JOIN wf.restore_target t USING(tenant,ns,epoch,digest,database_id)
 WHERE r.tenant=s.tenant AND r.ns=s.ns AND r.epoch=s.epoch AND r.resumed AND r.digest=s.digest AND r.authority=s.authority
 AND r.dbname=current_database() AND database_id=(SELECT oid FROM pg_database WHERE datname=current_database())))
 ORDER BY o.created_at,o.id LIMIT 100 FOR UPDATE OF o SKIP LOCKED
)
DELETE FROM wf.flow_object o USING expired e
WHERE (o.tenant,o.ns,o.id)=(e.tenant,e.ns,e.id);
COMMIT;
