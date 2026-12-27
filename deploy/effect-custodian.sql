\set ON_ERROR_STOP on
-- Run once as the deployment owner after tenant-isolation.sql.
-- The supplied login must be a new dedicated, unprivileged account.
BEGIN;
INSERT INTO wf_security.binding(login,login_oid,tenant,ns)
 SELECT rolname,oid,:'tenant',:'ns' FROM pg_roles
 WHERE rolname=:'custodian' AND rolcanlogin AND NOT
 (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication
 OR pg_has_role(oid,'tessora_runtime','MEMBER')
 OR EXISTS (SELECT FROM pg_auth_members WHERE member=pg_roles.oid)
 OR has_table_privilege(oid,'wf.reconciliation_record','INSERT,UPDATE,DELETE,TRUNCATE'))
 RETURNING login AS bound_login
\gset
GRANT USAGE ON SCHEMA wf,wf_security TO :"bound_login";
GRANT SELECT ON wf_security.binding TO :"bound_login";
GRANT SELECT(tenant,ns,run_id,revision,state,operation_key) ON wf.effect_event TO :"bound_login";
GRANT SELECT,INSERT(tenant,ns,run_id,reference,evidence_sha256),UPDATE(revoked_at)
 ON wf.reconciliation_record TO :"bound_login";
COMMIT;
