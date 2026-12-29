-- Read-only preflight for an offline, dedicated workflow cell.
-- Invoke with psql -X -v retiring=... -v replacement=... -v owner=...
\set ON_ERROR_STOP on
BEGIN READ ONLY;
SET LOCAL search_path=pg_catalog;
SELECT set_config('pilot.retiring', :'retiring', true),
       set_config('pilot.replacement', :'replacement', true),
       set_config('pilot.owner', :'owner', true);
DO $guard$
DECLARE
 old_name text := current_setting('pilot.retiring');
 new_name text := current_setting('pilot.replacement');
BEGIN
 IF current_user <> session_user OR current_user <> current_setting('pilot.owner')
    OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname=session_user AND rolcanlogin
      AND NOT (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication))
    OR NOT EXISTS (SELECT FROM pg_namespace WHERE nspname='wf' AND nspowner=session_user::regrole)
    OR pg_has_role(session_user,'tessora_runtime','MEMBER') THEN
  RAISE EXCEPTION 'invalid migration owner';
 END IF;
 IF new_name !~ '^[a-z][a-z0-9_]{0,62}$' OR octet_length(new_name)>63 OR EXISTS (SELECT FROM pg_roles WHERE rolname=new_name)
    OR NOT EXISTS (SELECT FROM pg_roles WHERE rolname=old_name AND NOT rolcanlogin
      AND NOT (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication)
      AND NOT pg_has_role(oid,'tessora_runtime','MEMBER')) THEN
  RAISE EXCEPTION 'unsafe role transition';
 END IF;
 IF EXISTS (SELECT FROM pg_stat_activity WHERE pid<>pg_backend_pid()
   AND (usename=old_name OR (datname=current_database() AND usename IS NOT NULL)))
    OR EXISTS (SELECT FROM pg_prepared_xacts WHERE database=current_database()) THEN
  RAISE EXCEPTION 'cell is not drained';
 END IF;
 IF EXISTS (SELECT FROM pg_roles WHERE rolcanlogin AND NOT rolsuper
            AND rolname<>session_user AND has_database_privilege(oid,current_database(),'CONNECT'))
    OR EXISTS (SELECT FROM pg_database d CROSS JOIN LATERAL
      aclexplode(coalesce(d.datacl,acldefault('d',d.datdba))) a
      WHERE d.datname=current_database() AND a.grantee=0 AND a.privilege_type='CONNECT') THEN
  RAISE EXCEPTION 'other logins can connect';
 END IF;
 IF EXISTS (SELECT FROM pg_class WHERE relnamespace='wf'::regnamespace AND relkind IN ('r','p')
            AND (relowner<>session_user::regrole OR NOT relrowsecurity OR NOT relforcerowsecurity)) THEN
  RAISE EXCEPTION 'unexpected table ownership or missing forced RLS';
 END IF;
END $guard$;
COMMIT;
