BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- A job names one immutable pair of roots. Every change records the exact
-- transitive release pairs, the authenticated operator and a monotonic revision.
CREATE TABLE upgrade_traffic (
 tenant text, ns text, job text, revision bigint CHECK (revision>0),
 percent int NOT NULL CHECK (percent BETWEEN 0 AND 100),
 actor text NOT NULL, pairs jsonb NOT NULL CHECK (jsonb_typeof(pairs)='object'),
 at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,job,revision),
 FOREIGN KEY(tenant,ns,job) REFERENCES upgrade_job
);
CREATE TABLE traffic_start (
 tenant text, ns text, job text NOT NULL, revision bigint NOT NULL,
 run_id text, bucket int NOT NULL CHECK (bucket BETWEEN 0 AND 99),
 destination boolean NOT NULL,
 PRIMARY KEY(tenant,ns,run_id),
 FOREIGN KEY(tenant,ns,job,revision) REFERENCES upgrade_traffic,
 FOREIGN KEY(tenant,ns,run_id) REFERENCES runs
);
CREATE UNIQUE INDEX traffic_stop ON upgrade_log(tenant,ns,job) WHERE action='stopTraffic';
CREATE INDEX traffic_totals ON traffic_start(tenant,ns,job,revision,destination);
ALTER TABLE upgrade_traffic ENABLE ROW LEVEL SECURITY;
ALTER TABLE upgrade_traffic FORCE ROW LEVEL SECURITY;
ALTER TABLE traffic_start ENABLE ROW LEVEL SECURITY;
ALTER TABLE traffic_start FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON upgrade_traffic USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON traffic_start USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON upgrade_traffic,traffic_start TO tessora_runtime;
COMMIT;
