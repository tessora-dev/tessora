BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- Durable delegation, never a bearer token. Only scheduling state is mutable.
CREATE TABLE upgrade_auto (
 tenant text, ns text, job text, operator_id text NOT NULL,
 member_revision bigint NOT NULL CHECK(member_revision>0),
 approved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 due_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 batches bigint NOT NULL DEFAULT 0 CHECK(batches>=0),
 moves bigint NOT NULL DEFAULT 0 CHECK(moves>=0),
 failures int NOT NULL DEFAULT 0 CHECK(failures BETWEEN 0 AND 8),
 reason text NOT NULL DEFAULT '',
 PRIMARY KEY(tenant,ns,job),
 FOREIGN KEY(tenant,ns,job) REFERENCES upgrade_job,
 FOREIGN KEY(tenant,ns,operator_id) REFERENCES member
);
CREATE INDEX upgrade_due ON upgrade_auto(tenant,ns,due_at,job) WHERE isfinite(due_at);
CREATE UNIQUE INDEX upgrade_takeover ON upgrade_log(tenant,ns,job) WHERE action='takeOverUpgrade';
ALTER TABLE upgrade_auto ENABLE ROW LEVEL SECURITY;
ALTER TABLE upgrade_auto FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON upgrade_auto USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON upgrade_auto TO tessora_runtime;
GRANT UPDATE(due_at,batches,moves,failures,reason) ON upgrade_auto TO tessora_runtime;
COMMIT;
