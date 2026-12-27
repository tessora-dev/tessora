-- Run as an independently authorized database operator. The scheduler
-- cannot grant or revoke a package. Zero affected rows abort the transaction.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='15s';
SELECT set_config('wf.tenant',:'tenant',true),set_config('wf.ns',:'ns',true);
SELECT :'action'='approve' AS approving, :'action'='revoke' AS revoking \gset
\if :approving
 INSERT INTO wf.pack_permit(tenant,ns,publisher,digest) VALUES (:'tenant',:'ns',:'publisher',:'digest');
\elif :revoking
 UPDATE wf.pack_permit SET revoked_at=clock_timestamp()
 WHERE tenant=:'tenant' AND ns=:'ns' AND publisher=:'publisher' AND digest=:'digest' AND revoked_at IS NULL
 RETURNING digest AS revoked_digest \gset
\else
 SELECT 1/0;
\endif
COMMIT;
