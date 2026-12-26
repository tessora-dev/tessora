BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- Keep each old child and its input, tasks, attempts and evidence immutable.
ALTER TABLE children ADD COLUMN generation integer NOT NULL DEFAULT 0 CHECK(generation BETWEEN 0 AND 3),
 DROP CONSTRAINT children_pkey, ADD PRIMARY KEY(tenant,ns,run_id,visit_id,ordinal,generation);
ALTER TABLE timers ADD COLUMN restart_pending boolean NOT NULL DEFAULT false;
GRANT UPDATE(restart_pending) ON timers TO tessora_runtime;

-- A failed scheduler transaction cannot write into its own rollback.
-- Persist only the claim identity and retry time in a separate transaction.
CREATE TABLE sweep_retry(
 tenant text, ns text, lane text CHECK(lane IN ('timer','lease')), item text,
 generation bigint NOT NULL, failures int NOT NULL CHECK(failures BETWEEN 1 AND 7),
 retry_at timestamptz NOT NULL, PRIMARY KEY(tenant,ns,lane,item)
);
ALTER TABLE sweep_retry ENABLE ROW LEVEL SECURITY;
ALTER TABLE sweep_retry FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON sweep_retry USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT,UPDATE(generation,failures,retry_at) ON sweep_retry TO tessora_runtime;
COMMIT;
