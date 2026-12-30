-- Apply as the trusted schema and table owner on an offline, fully migrated cell.
-- Unmapped sessions see no workflow rows, including after SET ROLE.
BEGIN;
SET LOCAL search_path = pg_catalog;
SET LOCAL client_min_messages = warning;
CREATE SCHEMA IF NOT EXISTS wf_security;
REVOKE ALL ON SCHEMA wf_security FROM PUBLIC;
CREATE TABLE IF NOT EXISTS wf_security.binding (
    login name PRIMARY KEY,
    login_oid oid NOT NULL UNIQUE,
    tenant text NOT NULL CHECK (tenant <> ''),
    ns text NOT NULL CHECK (ns <> '')
);
ALTER TABLE wf_security.binding ENABLE ROW LEVEL SECURITY;
ALTER TABLE wf_security.binding FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS registrar ON wf_security.binding;
CREATE POLICY registrar ON wf_security.binding TO CURRENT_USER USING (true);
DROP POLICY IF EXISTS own_login ON wf_security.binding;
CREATE POLICY own_login ON wf_security.binding FOR SELECT USING
    (login = session_user AND login_oid = (SELECT oid FROM pg_roles WHERE rolname=session_user));
GRANT USAGE ON SCHEMA wf_security TO tessora_runtime;
GRANT SELECT ON wf_security.binding TO tessora_runtime;

-- One scheduler cohort per database. Only the bound primary scheduler
-- login coordinates dispatch. This row contains no task IDs or payloads.
CREATE TABLE IF NOT EXISTS wf_security.dispatch_gate (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    tenant text NOT NULL,
    ns text NOT NULL,
    policy text NOT NULL CHECK (policy='local' OR policy ~ '^[0-9a-f]{64}$'),
    state jsonb NOT NULL CHECK (jsonb_typeof(state)='object' AND octet_length(state::text)<=65536)
);
ALTER TABLE wf_security.dispatch_gate ENABLE ROW LEVEL SECURITY;
ALTER TABLE wf_security.dispatch_gate FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS coordinator ON wf_security.dispatch_gate;
CREATE POLICY coordinator ON wf_security.dispatch_gate USING (
    session_user='scheduler' AND current_user=session_user AND
    EXISTS (SELECT FROM wf_security.binding b WHERE b.login=session_user
      AND b.login_oid=session_user::regrole AND b.tenant=dispatch_gate.tenant AND b.ns=dispatch_gate.ns)
);
GRANT SELECT,INSERT,UPDATE(state) ON wf_security.dispatch_gate TO tessora_runtime;

-- A planned cell transfer requires exactly one scope across all mapped
-- logins. Evaluate as the registrar, including rows invisible to the caller.
CREATE OR REPLACE FUNCTION wf_security.single_cell() RETURNS boolean
 LANGUAGE sql STABLE SECURITY DEFINER SET search_path=pg_catalog,pg_temp AS $$
 SELECT session_user='recovery' AND EXISTS(
  SELECT FROM wf_security.binding WHERE login=session_user AND login_oid=session_user::regrole)
 AND NOT EXISTS(SELECT FROM wf_security.binding
  WHERE tenant IS DISTINCT FROM current_setting('wf.tenant',true)
     OR ns IS DISTINCT FROM current_setting('wf.ns',true))
$$;
REVOKE ALL ON FUNCTION wf_security.single_cell() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION wf_security.single_cell() TO tessora_runtime;

-- The expected expression is derived from fresh DDL under the deployment
-- owner's control, not from any policy left in place by an earlier version.
CREATE TABLE IF NOT EXISTS wf_security.reference (guard text PRIMARY KEY);
TRUNCATE wf_security.reference;
GRANT SELECT ON wf_security.reference TO tessora_runtime;

-- In addition to permissive scoped (and addressed export) policies,
-- require both requested settings to match the authenticated session.
DO $install$
DECLARE r record;
BEGIN
  IF to_regclass('wf.sweep_retention') IS NULL OR NOT EXISTS (
      SELECT FROM pg_policy WHERE polrelid='wf.sweep_retry'::regclass
      AND polname='obsolete_only' AND NOT polpermissive AND polcmd='d') THEN
    RAISE EXCEPTION 'apply migrations 016 and 017 first';
  END IF;
  FOR r IN SELECT * FROM pg_class WHERE relnamespace='wf'::regnamespace
          AND relkind IN ('r','p') LOOP
    IF NOT r.relrowsecurity OR NOT r.relforcerowsecurity THEN
      RAISE EXCEPTION 'missing forced RLS on %', r.relname;
    END IF;
    EXECUTE format('DROP POLICY IF EXISTS login_scope ON wf.%I',r.relname);
    EXECUTE format($sql$
      CREATE POLICY login_scope ON wf.%I AS RESTRICTIVE USING (
        (SELECT EXISTS(SELECT 1 FROM wf_security.binding b
          WHERE b.login=session_user AND b.tenant=current_setting('wf.tenant',true)
            AND b.ns=current_setting('wf.ns',true)))
      )
    $sql$,r.relname);
  END LOOP;
END $install$;
INSERT INTO wf_security.reference
 SELECT pg_get_expr(polqual,polrelid) FROM pg_policy
 WHERE polrelid='wf.runs'::regclass AND polname='login_scope';
COMMIT;
