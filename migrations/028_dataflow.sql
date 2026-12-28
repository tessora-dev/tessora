BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- Small immutable, versioned payloads outside the broker and run snapshots.
CREATE TABLE flow_object (
 tenant text, ns text, id text, owner_id text NOT NULL,
 media text NOT NULL CHECK (media IN ('application/json','text/plain','application/octet-stream')),
 payload bytea NOT NULL CHECK (octet_length(payload) BETWEEN 1 AND 1048576),
 digest text NOT NULL CHECK (encode(sha256(payload),'hex')=digest),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY (tenant,ns,id)
);
CREATE TABLE flow_pin (
 tenant text, ns text, run_id text, field text, object_id text NOT NULL,
 PRIMARY KEY (tenant,ns,run_id,field),
 FOREIGN KEY (tenant,ns,object_id) REFERENCES flow_object,
 FOREIGN KEY (tenant,ns,run_id) REFERENCES runs
);
CREATE INDEX flow_staging ON flow_object(tenant,ns,created_at,id);
CREATE INDEX flow_pin_object ON flow_pin(tenant,ns,object_id);
ALTER TABLE flow_object ENABLE ROW LEVEL SECURITY;
ALTER TABLE flow_object FORCE ROW LEVEL SECURITY;
ALTER TABLE flow_pin ENABLE ROW LEVEL SECURITY;
ALTER TABLE flow_pin FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON flow_object USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON flow_pin USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON flow_object,flow_pin TO tessora_runtime;
COMMIT;
