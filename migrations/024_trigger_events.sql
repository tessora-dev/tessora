BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- Keep all 023 receipts. NULL ancestry marks pre-upgrade runs and disallows
-- using those runs as the start of a new completion chain.
ALTER TABLE trigger_firing ADD COLUMN ancestry text[], ADD COLUMN version integer,
 ADD COLUMN replay_actor text;
CREATE TABLE trigger_budget (
 tenant text, ns text, capacity integer NOT NULL CHECK(capacity BETWEEN 1 AND 4096),
 PRIMARY KEY(tenant,ns)
);
CREATE TABLE trigger_version (
 tenant text, ns text, trigger_id text, version integer CHECK(version>=0),
 definition text NOT NULL, source_pin text NOT NULL, installed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,version),
 FOREIGN KEY(tenant,ns,trigger_id) REFERENCES trigger_cursor
);
CREATE TABLE trigger_decision (
 tenant text, ns text, trigger_id text, event_id text, digest text NOT NULL,
 version integer NOT NULL, disposition text NOT NULL CHECK(disposition IN ('FILTERED','DEAD')),
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,event_id),
 FOREIGN KEY(tenant,ns,trigger_id,version) REFERENCES trigger_version
);
CREATE TABLE trigger_consent (
 tenant text, ns text, trigger_id text, version integer, event_id text,
 digest text NOT NULL, owner_id text NOT NULL, member_revision bigint NOT NULL,
 case_id text NOT NULL, case_revision bigint NOT NULL, expires_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,trigger_id,version,event_id,digest,member_revision,case_revision,expires_at),
 FOREIGN KEY(tenant,ns,trigger_id,version) REFERENCES trigger_version
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['trigger_version','trigger_budget','trigger_decision','trigger_consent'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $rls$;
COMMIT;
