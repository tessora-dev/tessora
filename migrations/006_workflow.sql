BEGIN;
SET LOCAL search_path=wf,pg_catalog;
ALTER TABLE human_task ADD COLUMN escalated boolean NOT NULL DEFAULT false;
ALTER TABLE human_task DROP CONSTRAINT human_task_status_check;
ALTER TABLE human_task ADD CHECK(status IN ('PENDING','CLAIMED','DECIDED','INCIDENT','CANCELLED'));
GRANT UPDATE(escalated) ON human_task TO tessora_runtime;
-- Directory refresh cannot resurrect a cancelled task or silently restore a former owner.
CREATE FUNCTION guard_escalation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.status='CANCELLED' THEN RETURN OLD; END IF;
 IF OLD.escalated AND NEW.status IN ('PENDING','CLAIMED') THEN
   NEW.status:='INCIDENT'; NEW.assignee:=NULL;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER guard_escalation BEFORE UPDATE ON human_task FOR EACH ROW EXECUTE FUNCTION guard_escalation();
CREATE TABLE timers(
 tenant text, ns text, id text, run_id text NOT NULL, visit_id text NOT NULL, kind text NOT NULL,
 generation integer NOT NULL CHECK(generation>0), due_at timestamptz NOT NULL, fired_at timestamptz,
 correlation text, cancelled boolean NOT NULL DEFAULT false,
 PRIMARY KEY(tenant,ns,id), UNIQUE(tenant,ns,run_id,visit_id,kind,generation),
 FOREIGN KEY(tenant,ns,run_id,visit_id) REFERENCES visits DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX timer_due ON timers(tenant,ns,due_at) WHERE fired_at IS NULL AND NOT cancelled;
CREATE UNIQUE INDEX single_wait ON timers(tenant,ns,correlation) WHERE fired_at IS NULL AND NOT cancelled;
CREATE TABLE signals(
 tenant text, ns text, source text, message_id text, case_id text NOT NULL, revision bigint NOT NULL,
 correlation text NOT NULL, reference text NOT NULL, payload_ref text NOT NULL,digest text NOT NULL,
 received_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,consumed_by text, alerted_at timestamptz,
 PRIMARY KEY(tenant,ns,source,message_id), UNIQUE(tenant,ns,consumed_by)
);
CREATE INDEX unmatched ON signals(tenant,ns,correlation,received_at) WHERE consumed_by IS NULL;
CREATE TABLE children(
 tenant text, ns text, run_id text,visit_id text,ordinal integer CHECK(ordinal>=0), child_id text NOT NULL,
 PRIMARY KEY(tenant,ns,run_id,visit_id,ordinal), UNIQUE(tenant,ns,child_id),
 FOREIGN KEY(tenant,ns,run_id,visit_id) REFERENCES visits DEFERRABLE INITIALLY DEFERRED,
 FOREIGN KEY(tenant,ns,child_id) REFERENCES runs
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['timers','signals','children'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT,INSERT ON timers,signals,children TO tessora_runtime;
GRANT UPDATE(fired_at,cancelled) ON timers TO tessora_runtime;
GRANT UPDATE(consumed_by,alerted_at) ON signals TO tessora_runtime;
COMMIT;
