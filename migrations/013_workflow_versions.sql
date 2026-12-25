BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- A draft is a mutable working copy. Its versions are append-only.
CREATE TABLE workflow_version (
 tenant text, ns text, draft_id text, version_no bigint CHECK(version_no>0),
 parent bigint, revision bigint NOT NULL CHECK(revision>0),
 author text NOT NULL, saved_at timestamptz NOT NULL,
 schema_version text NOT NULL CHECK(schema_version='wf/v1'),
 pack_id text NOT NULL, pack_version text NOT NULL,
 graph jsonb NOT NULL, layout jsonb NOT NULL, lockfile jsonb NOT NULL,
 digest text NOT NULL, lock_digest text NOT NULL, content_digest text NOT NULL,
 PRIMARY KEY (tenant,ns,draft_id,version_no),
 FOREIGN KEY (tenant,ns,draft_id) REFERENCES draft,
 FOREIGN KEY (tenant,ns,draft_id,parent) REFERENCES workflow_version,
 CHECK ((version_no=1 AND parent IS NULL) OR
        (version_no>1 AND parent IS NOT NULL AND parent=version_no-1))
);
ALTER TABLE workflow_version ENABLE ROW LEVEL SECURITY;
ALTER TABLE workflow_version FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON workflow_version USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON workflow_version TO tessora_runtime;
COMMIT;
