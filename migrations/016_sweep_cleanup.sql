BEGIN;
-- Runtime may prune retry metadata only. Existing scoped RLS still applies.
CREATE INDEX sweep_retention ON wf.sweep_retry (tenant,ns,retry_at,lane,item);
GRANT DELETE ON wf.sweep_retry TO tessora_runtime;
COMMIT;
