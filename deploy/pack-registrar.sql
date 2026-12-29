\set ON_ERROR_STOP on
-- Run as the deployment owner after 022 and login isolation. Bind a fresh
-- operator login to exactly one cell. Do not grant runtime membership.
BEGIN;
INSERT INTO wf_security.binding(login,login_oid,tenant,ns)
 SELECT rolname,oid,:'tenant',:'ns' FROM pg_roles r
 WHERE rolname=:'registrar' AND rolcanlogin AND NOT
 (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication
 OR EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid)
 OR EXISTS (SELECT FROM pg_class c WHERE c.relnamespace IN ('wf'::regnamespace,'wf_security'::regnamespace)
 AND c.relkind IN ('r','p') AND (c.relowner=r.oid OR has_any_column_privilege(r.oid,c.oid,'INSERT,UPDATE')
 OR has_table_privilege(r.oid,c.oid,'DELETE,TRUNCATE'))))
 RETURNING login AS bound_login
\gset
GRANT USAGE ON SCHEMA wf,wf_security TO :"bound_login";
GRANT SELECT ON wf_security.binding TO :"bound_login";
-- The enrollment guards check only for existing scoped workflow data.
GRANT SELECT(tenant,ns) ON wf.releases,wf.pack_event,wf.effects,wf.effect_series TO :"bound_login";
-- Optional split duties for two independent fresh logins. Older callers
-- retain the combined registrar profile when duty is omitted.
\if :{?duty}
\else
 \set duty combined
\endif
SELECT :'duty' IN ('enrollment','combined') AS enrollment,
       :'duty' IN ('approval','combined') AS approval \gset
GRANT SELECT ON wf.pack_publisher,wf.pack_permit TO :"bound_login";
-- Retirement cascades revocation to the developer's remaining permits.
GRANT UPDATE(revoked_at) ON wf.pack_permit TO :"bound_login";
\if :enrollment
 GRANT INSERT(tenant,ns,developer,publisher,builder,reference),UPDATE(revoked_at)
  ON wf.pack_publisher TO :"bound_login";
\elif :approval
 -- FOR SHARE in require_build needs an UPDATE privilege. guard_publisher
 -- makes reference immutable and this login cannot set revoked_at.
 GRANT UPDATE(reference) ON wf.pack_publisher TO :"bound_login";
\else
 SELECT 1/0;
\endif
\if :approval
 GRANT INSERT(tenant,ns,publisher,digest,source_sha256,release_sha256)
  ON wf.pack_permit TO :"bound_login";
\endif
COMMIT;
