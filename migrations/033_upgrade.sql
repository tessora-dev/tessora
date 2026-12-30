BEGIN;
SET LOCAL search_path=wf,pg_catalog;

CREATE TABLE upgrade_job (
 tenant text, ns text, id text, anchor text NOT NULL,
 source text NOT NULL, destination text NOT NULL CHECK(destination<>source),
 creator text NOT NULL, reference text NOT NULL, created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 phase text NOT NULL CHECK(phase IN ('planned','draining','paused','aborted','finished','reopened')),
 PRIMARY KEY(tenant,ns,id),
 FOREIGN KEY(tenant,ns,anchor) REFERENCES runs,
 FOREIGN KEY(tenant,ns,source) REFERENCES releases,
 FOREIGN KEY(tenant,ns,destination) REFERENCES releases
);
CREATE UNIQUE INDEX one_drain ON upgrade_job(tenant,ns,source) WHERE phase IN ('draining','paused','finished');
CREATE INDEX upgrade_roots ON runs(tenant,ns,release_id,id)
 WHERE NOT service_run AND state IN ('RUNNING','WAITING','PAUSING','PAUSED','COMPENSATING','INCIDENT');

CREATE TABLE upgrade_item (
 tenant text, ns text, job text, run_id text,
 revision bigint, successor text, issues text[] NOT NULL DEFAULT '{}',
 result text NOT NULL DEFAULT 'pending' CHECK(result IN ('pending','ready','blocked','settled','migrated')),
 checked_at timestamptz, actor text,
 PRIMARY KEY(tenant,ns,job,run_id),
 FOREIGN KEY(tenant,ns,job) REFERENCES upgrade_job,
 FOREIGN KEY(tenant,ns,run_id) REFERENCES runs,
 FOREIGN KEY(tenant,ns,successor) REFERENCES runs,
 CHECK((result='migrated')=(successor IS NOT NULL))
);
CREATE INDEX upgrade_queue ON upgrade_item(tenant,ns,job,result,checked_at NULLS FIRST,run_id);
CREATE TABLE upgrade_log (
 tenant text, ns text, job text, id text, actor text NOT NULL, action text NOT NULL,
 run_id text, revision bigint, successor text, result text NOT NULL, issues text[],
 at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,job,id),
 FOREIGN KEY(tenant,ns,job) REFERENCES upgrade_job,
 FOREIGN KEY(tenant,ns,job,run_id) REFERENCES upgrade_item
);
ALTER TABLE upgrade_job ENABLE ROW LEVEL SECURITY;
ALTER TABLE upgrade_job FORCE ROW LEVEL SECURITY;
ALTER TABLE upgrade_item ENABLE ROW LEVEL SECURITY;
ALTER TABLE upgrade_item FORCE ROW LEVEL SECURITY;
ALTER TABLE upgrade_log ENABLE ROW LEVEL SECURITY;
ALTER TABLE upgrade_log FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON upgrade_job USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON upgrade_item USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON upgrade_log USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON upgrade_job,upgrade_item,upgrade_log TO tessora_runtime;
GRANT UPDATE(phase) ON upgrade_job TO tessora_runtime;
GRANT UPDATE(revision,successor,issues,result,checked_at,actor) ON upgrade_item TO tessora_runtime;
COMMIT;
