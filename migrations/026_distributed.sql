BEGIN;
SET LOCAL search_path=wf,pg_catalog;
CREATE TABLE trigger_transition (
 tenant text, ns text, trigger_id text, version integer, step integer CHECK(step BETWEEN 1 AND 3),
 plan text NOT NULL, predecessor text NOT NULL, challenge text NOT NULL,
 barrier bigint NOT NULL CHECK(barrier>=0), changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,version,step),
 FOREIGN KEY(tenant,ns,trigger_id,version) REFERENCES trigger_version
);
CREATE TABLE trigger_replica (
 tenant text, ns text, trigger_id text, plan text, replica text,
 boot text NOT NULL, expires_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,trigger_id,plan,replica)
);
CREATE TABLE trigger_drain (
 tenant text, ns text, trigger_id text, plan text, producer text,
 proof text NOT NULL, observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,plan,producer)
);
CREATE TABLE restore_check (
 tenant text, ns text, epoch text, digest text NOT NULL, checked_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 dbname text NOT NULL, resumed boolean NOT NULL,
 PRIMARY KEY(tenant,ns,epoch,resumed)
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['trigger_transition','trigger_replica','trigger_drain','restore_check'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $rls$;
CREATE POLICY recovery_only ON restore_check AS RESTRICTIVE FOR INSERT WITH CHECK(session_user='recovery' AND current_user=session_user AND dbname=current_database());
GRANT UPDATE(boot,expires_at) ON trigger_replica TO tessora_runtime;
COMMIT;
