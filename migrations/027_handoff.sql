BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- Older seals lack a witness. Do not silently upgrade an outstanding
-- handoff or an already activated cell to a witnessed one.
DO $$ BEGIN
 IF EXISTS (SELECT FROM restore_check) THEN
  RAISE EXCEPTION 'resolve legacy handoffs before installing 027';
 END IF;
END $$;
ALTER TABLE restore_check ADD COLUMN database_id oid NOT NULL,
 ADD COLUMN authority uuid NOT NULL, ADD COLUMN inventory jsonb NOT NULL;
CREATE TABLE restore_target (
 tenant text, ns text, epoch text, digest text NOT NULL,
 database_id oid NOT NULL, target uuid NOT NULL DEFAULT gen_random_uuid(),
 PRIMARY KEY(tenant,ns,epoch)
);
ALTER TABLE restore_target ENABLE ROW LEVEL SECURITY;
ALTER TABLE restore_target FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON restore_target USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY recovery_target ON restore_target AS RESTRICTIVE FOR INSERT
 WITH CHECK(session_user='recovery' AND current_user=session_user
 AND database_id=(SELECT oid FROM pg_database WHERE datname=current_database()));
GRANT SELECT, INSERT(tenant,ns,epoch,digest,database_id) ON restore_target TO tessora_runtime;
CREATE POLICY restore_identity ON restore_check AS RESTRICTIVE FOR INSERT WITH CHECK (
 database_id=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND (NOT resumed OR EXISTS(SELECT FROM restore_target t WHERE
 (t.tenant,t.ns,t.epoch,t.digest,t.database_id)=
 (restore_check.tenant,restore_check.ns,restore_check.epoch,restore_check.digest,restore_check.database_id))));
COMMIT;
