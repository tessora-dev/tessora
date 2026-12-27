\set ON_ERROR_STOP on
-- No signing material. A missing or mismatched row aborts via \gset.
BEGIN;
SET LOCAL wf.tenant=:'tenant';
SET LOCAL wf.ns=:'ns';
SELECT :'action'='register' AS registering, :'action'='revoke' AS revoking
\gset
\if :registering
INSERT INTO wf.reconciliation_record(tenant,ns,run_id,reference,evidence_sha256)
 SELECT :'tenant',:'ns',:'run',:'reference',:'digest' FROM
 (SELECT operation_key,state,revision FROM wf.effect_event
 WHERE tenant=:'tenant' AND ns=:'ns' AND run_id=:'run' ORDER BY revision DESC LIMIT 1) e
 WHERE state='ESCALATED' AND operation_key=:'operation' AND revision=:'revision'::bigint
 RETURNING reference AS registered
\gset
\elif :revoking
UPDATE wf.reconciliation_record SET revoked_at=clock_timestamp()
 WHERE tenant=:'tenant' AND ns=:'ns' AND run_id=:'run' AND reference=:'reference'
 AND evidence_sha256=:'digest' AND revoked_at IS NULL RETURNING reference AS revoked
\gset
\else
SELECT 1/0 AS invalid_action;
\endif
COMMIT;
