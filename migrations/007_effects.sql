BEGIN;
SET LOCAL search_path=wf,pg_catalog;
ALTER TABLE effects ADD COLUMN case_id text,
 ADD COLUMN kind text, ADD COLUMN intent jsonb, ADD COLUMN deadline timestamptz,
 ADD COLUMN reserved_at timestamptz,
 ADD COLUMN generation bigint NOT NULL DEFAULT 1,
 ADD FOREIGN KEY(tenant,ns,case_id) REFERENCES case_record,
 ADD UNIQUE(tenant,ns,case_id,kind);
CREATE INDEX effect_queue ON effects(tenant,ns,deadline) WHERE state='PREPARED';
CREATE TABLE purchase (
 tenant text,ns text,case_id text,revision bigint NOT NULL CHECK(revision>0),
 snapshot jsonb NOT NULL,PRIMARY KEY(tenant,ns,case_id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES case_record
);
CREATE TABLE purchase_event (
 tenant text,ns text,case_id text,revision bigint,id text NOT NULL,
 action text NOT NULL,actor text NOT NULL,auth_ref text,reason text NOT NULL,
 digest text NOT NULL,snapshot jsonb NOT NULL,at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,case_id,revision),UNIQUE(tenant,ns,id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES purchase,
 FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session
);
CREATE TABLE incident (
 tenant text,ns text,id text,operation_key text NOT NULL,category text NOT NULL,
 owner text NOT NULL,state text NOT NULL,revision bigint NOT NULL CHECK(revision>0),
 opened_at timestamptz NOT NULL,resolved_at timestamptz,resolver text,reason text,
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,operation_key) REFERENCES effects,
 CHECK(state='OPEN' OR (state='RESOLVED' AND resolver IS NOT NULL AND reason<>'' AND resolved_at IS NOT NULL))
);
CREATE UNIQUE INDEX one_open_incident ON incident(tenant,ns,operation_key) WHERE state='OPEN';
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['purchase','purchase_event','incident'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT,INSERT,UPDATE(revision,snapshot) ON purchase TO tessora_runtime;
GRANT SELECT,INSERT ON purchase_event TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(state,revision,resolved_at,resolver,reason) ON incident TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(state,receipt_id,generation,deadline,reserved_at) ON effects TO tessora_runtime;
GRANT UPDATE(status,closed_at) ON case_record TO tessora_runtime;
COMMIT;
