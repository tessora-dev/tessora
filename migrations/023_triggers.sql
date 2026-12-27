BEGIN;
SET LOCAL search_path=wf,pg_catalog;
CREATE TABLE trigger_cursor (
 tenant text, ns text, id text, definition text NOT NULL,
 enabled boolean NOT NULL DEFAULT true, next_at timestamptz,
 PRIMARY KEY(tenant,ns,id)
);
CREATE TABLE trigger_firing (
 tenant text, ns text, trigger_id text, event_id text,
 digest text NOT NULL, run_id text NOT NULL, receipt jsonb NOT NULL,
 fired_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,event_id),
 UNIQUE(tenant,ns,run_id),
 FOREIGN KEY(tenant,ns,trigger_id) REFERENCES trigger_cursor,
 FOREIGN KEY(tenant,ns,run_id) REFERENCES runs
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['trigger_cursor','trigger_firing'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT, INSERT(tenant,ns,id,definition,next_at), UPDATE(next_at) ON trigger_cursor TO tessora_runtime;
GRANT SELECT, INSERT ON trigger_firing TO tessora_runtime;
COMMIT;
