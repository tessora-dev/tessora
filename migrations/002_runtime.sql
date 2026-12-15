-- Apply after design/kernel.sql as migration owner on a new M1 database.
BEGIN;
ALTER TABLE wf.runs ADD COLUMN snapshot jsonb NOT NULL;
CREATE TABLE wf.quarantine (
 tenant text, ns text, source text, id text, digest text,
 received_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (tenant,ns,source,id,digest)
);
ALTER TABLE wf.quarantine ENABLE ROW LEVEL SECURITY;
ALTER TABLE wf.quarantine FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON wf.quarantine USING (
 tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true)
);
CREATE ROLE tessora_runtime NOLOGIN NOSUPERUSER NOBYPASSRLS;
GRANT USAGE ON SCHEMA wf TO tessora_runtime;
GRANT SELECT, INSERT ON wf.releases,wf.outputs,wf.history,wf.tokens,wf.arrivals,wf.quarantine TO tessora_runtime;
GRANT SELECT, INSERT, UPDATE ON wf.runs,wf.tasks,wf.visits,wf.attempts,wf.inbox,wf.outbox TO tessora_runtime;
COMMIT;
