-- Run under a scoped operator login. Values are identifiers or digests only.
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL READ COMMITTED;
SET LOCAL lock_timeout='5s';
SET LOCAL statement_timeout='15s';
SELECT set_config('wf.tenant',:'tenant',true),set_config('wf.ns',:'ns',true);
SELECT :'action'='enroll' AS enrolling, :'action'='approve' AS approving, :'action'='retire' AS retiring \gset
\if :enrolling
 INSERT INTO wf.pack_publisher(tenant,ns,developer,publisher,builder,reference)
 VALUES (:'tenant',:'ns',:'developer',:'publisher',:'builder',:'reference');
\elif :approving
 INSERT INTO wf.pack_permit(tenant,ns,publisher,digest,source_sha256,release_sha256)
 SELECT tenant,ns,publisher,:'digest',:'source',:'release' FROM wf.pack_publisher
 WHERE tenant=:'tenant' AND ns=:'ns' AND publisher=:'publisher' AND developer=:'developer'
 AND builder=:'builder' AND revoked_at IS NULL RETURNING digest \gset
\elif :retiring
 -- Queue behind earlier readers and prevent newly admitted work from
 -- continually delaying revocation. Acquire before taking the row lock.
 SELECT pg_advisory_xact_lock(hashtextextended(:'tenant'||'/'||:'ns'||'/pack-reader',1));
 UPDATE wf.pack_publisher SET revoked_at=clock_timestamp()
 WHERE tenant=:'tenant' AND ns=:'ns' AND publisher=:'publisher' AND developer=:'developer'
 AND builder=:'builder' AND revoked_at IS NULL RETURNING developer \gset
\else
 SELECT 1/0;
\endif
COMMIT;
