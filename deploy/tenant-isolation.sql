-- Install once as database owner on an offline, fully migrated cell.
-- Unmapped sessions see no workflow rows, including after SET ROLE.
BEGIN;
SET LOCAL search_path = pg_catalog;
CREATE SCHEMA wf_security;
REVOKE ALL ON SCHEMA wf_security FROM PUBLIC;
CREATE TABLE wf_security.binding (
    login name PRIMARY KEY,
    login_oid oid NOT NULL UNIQUE,
    tenant text NOT NULL CHECK (tenant <> ''),
    ns text NOT NULL CHECK (ns <> '')
);
ALTER TABLE wf_security.binding ENABLE ROW LEVEL SECURITY;
ALTER TABLE wf_security.binding FORCE ROW LEVEL SECURITY;
CREATE POLICY own_login ON wf_security.binding FOR SELECT USING
    (login = session_user AND login_oid = (SELECT oid FROM pg_roles WHERE rolname=session_user));
GRANT USAGE ON SCHEMA wf_security TO tessora_runtime;
GRANT SELECT ON wf_security.binding TO tessora_runtime;

-- In addition to permissive scoped (and addressed export) policies,
-- require both requested settings to match the authenticated session.
DO $install$
DECLARE r record;
BEGIN
  IF to_regclass('wf.sweep_retention') IS NULL THEN
    RAISE EXCEPTION 'apply migration 016 first';
  END IF;
  FOR r IN SELECT * FROM pg_class WHERE relnamespace='wf'::regnamespace
          AND relkind IN ('r','p') LOOP
    IF NOT r.relrowsecurity OR NOT r.relforcerowsecurity THEN
      RAISE EXCEPTION 'missing forced RLS on %', r.relname;
    END IF;
    EXECUTE format($sql$
      CREATE POLICY login_scope ON wf.%I AS RESTRICTIVE USING (
        (SELECT EXISTS(SELECT 1 FROM wf_security.binding b
          WHERE b.login=session_user AND b.tenant=current_setting('wf.tenant',true)
            AND b.ns=current_setting('wf.ns',true)))
      )
    $sql$,r.relname);
  END LOOP;
END $install$;
COMMIT;
