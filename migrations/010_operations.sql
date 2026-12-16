BEGIN;
SET LOCAL search_path=wf,pg_catalog;
ALTER TABLE outbox ADD COLUMN traceparent text NOT NULL DEFAULT '',ADD COLUMN tracestate text NOT NULL DEFAULT '';
CREATE TABLE retirement (
 tenant text, ns text, release_id text, actor text NOT NULL, retired_at timestamptz NOT NULL,
 PRIMARY KEY (tenant,ns,release_id),FOREIGN KEY(tenant,ns,release_id) REFERENCES releases
);
CREATE TABLE recovery_fence (
 tenant text,ns text,epoch text NOT NULL,opened_at timestamptz NOT NULL,actor text NOT NULL,
 PRIMARY KEY(tenant,ns)
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['retirement','recovery_fence'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $rls$;
COMMIT;
