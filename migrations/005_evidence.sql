BEGIN;
SET LOCAL search_path=wf,pg_catalog;
ALTER TABLE audit ADD COLUMN object_version text;
CREATE TABLE evidence_incident (
 tenant text, ns text, id text, category text NOT NULL, scope_ref text NOT NULL,
 evidence_ref text NOT NULL, opened_at timestamptz NOT NULL, state text NOT NULL DEFAULT 'OPEN',
 revision bigint NOT NULL DEFAULT 1 CHECK(revision>0), owner text,
 PRIMARY KEY(tenant,ns,id)
);
CREATE UNIQUE INDEX open_evidence_incident ON evidence_incident(tenant,ns,scope_ref,evidence_ref) WHERE state='OPEN';
CREATE TABLE upload_grant (
 tenant text,ns text,id text,auth_ref text NOT NULL,expiry timestamptz NOT NULL,
 revoked_at timestamptz,PRIMARY KEY(tenant,ns,id),
 FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session
);
CREATE TABLE artifacts (
 tenant text,ns text,id text,object_version text NOT NULL UNIQUE,
 media text NOT NULL CHECK(media='text/plain'),size bigint NOT NULL CHECK(size BETWEEN 1 AND 1048576),
 digest text NOT NULL CHECK(digest ~ '^[0-9a-f]{64}$'),
 owner_attempt text NOT NULL,owner_id text NOT NULL,classification text NOT NULL,
 hold boolean NOT NULL DEFAULT false,expires_at timestamptz NOT NULL,
 status text NOT NULL CHECK(status IN ('STAGED','VERIFIED','COMMITTED','DELETING','TOMBSTONE')),
 upload_handle text NOT NULL,deleted_at timestamptz,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,owner_attempt),UNIQUE(tenant,ns,upload_handle),
 FOREIGN KEY(tenant,ns,owner_attempt) REFERENCES upload_grant,
 FOREIGN KEY(tenant,ns,owner_id) REFERENCES member
);
CREATE INDEX sweep ON artifacts(tenant,ns,status,expires_at);
CREATE TABLE case_record (
 tenant text,ns text,id text,business_key text NOT NULL,status text NOT NULL CHECK(status IN ('ACTIVE','CLOSED')),
 owner_id text NOT NULL,revision bigint NOT NULL CHECK(revision>0),root_budget_id text NOT NULL,
 closed_at timestamptz,retain_until timestamptz,hold boolean NOT NULL DEFAULT false,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,business_key),
 FOREIGN KEY(tenant,ns,owner_id) REFERENCES member
);
CREATE TABLE case_document (
 tenant text,ns text,id text,case_id text NOT NULL,kind text NOT NULL CHECK(kind='request'),
 version bigint NOT NULL CHECK(version>0),artifact_id text NOT NULL,digest text NOT NULL,
 submitted_by text NOT NULL,submitted_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,case_id,kind,version),UNIQUE(tenant,ns,artifact_id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES case_record,
 FOREIGN KEY(tenant,ns,artifact_id) REFERENCES artifacts
);
CREATE TABLE lineage (
 tenant text,ns text,parent_id text NOT NULL,child_id text,producer_visit text NOT NULL,
 input_port text,ordinal bigint,PRIMARY KEY(tenant,ns,child_id,input_port,ordinal),
 FOREIGN KEY(tenant,ns,parent_id) REFERENCES artifacts,FOREIGN KEY(tenant,ns,child_id) REFERENCES artifacts
);
CREATE TABLE invalidation (
 tenant text,ns text,decision_id text,document_id text NOT NULL,at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,decision_id),FOREIGN KEY(tenant,ns,decision_id) REFERENCES decision,
 FOREIGN KEY(tenant,ns,document_id) REFERENCES case_document
);
CREATE TABLE download_grant (
 tenant text,ns text,id text,auth_ref text NOT NULL,artifact_id text NOT NULL,
 expiry timestamptz NOT NULL,revoked_at timestamptz,
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session,
 FOREIGN KEY(tenant,ns,artifact_id) REFERENCES artifacts
);
-- External roots include active runs, investigations, fixtures and legal holds.
CREATE TABLE artifact_root (
 tenant text,ns text,artifact_id text,purpose text,reference text,
 PRIMARY KEY(tenant,ns,artifact_id,purpose,reference),
 FOREIGN KEY(tenant,ns,artifact_id) REFERENCES artifacts
);
-- Once a sweep has fenced a version, a new external pin must fail.
CREATE FUNCTION wf.pin_version() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 PERFORM 1 FROM wf.artifacts WHERE tenant=NEW.tenant AND ns=NEW.ns AND id=NEW.artifact_id
 AND status NOT IN ('DELETING','TOMBSTONE') FOR SHARE;
 IF NOT FOUND THEN RAISE EXCEPTION 'unavailable artifact'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER pin_version BEFORE INSERT OR UPDATE ON artifact_root
 FOR EACH ROW EXECUTE FUNCTION wf.pin_version();
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['evidence_incident','upload_grant','artifacts','case_record','case_document','lineage','invalidation','download_grant','artifact_root'] LOOP
 EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
 EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
 EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT,INSERT,UPDATE(revoked_at) ON upload_grant,download_grant TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(status,deleted_at) ON artifacts TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(revision) ON case_record TO tessora_runtime;
GRANT SELECT,INSERT ON case_document,lineage,invalidation,evidence_incident TO tessora_runtime;
GRANT SELECT ON artifact_root TO tessora_runtime;
COMMIT;
