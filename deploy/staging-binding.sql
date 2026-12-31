-- Only for a fresh deployed cell. Provision after the migration job, with
-- the tenant and namespace of the cell's configuration:
--   psql -v tenant=acme -v ns=staging -f deploy/staging-binding.sql
-- A missing variable is a syntax error. Nothing is assigned by default.
INSERT INTO wf_security.binding(login,login_oid,tenant,ns) VALUES
 ('api','api'::regrole,:'tenant',:'ns'),
 ('scheduler','scheduler'::regrole,:'tenant',:'ns'),
 ('dispatcher','dispatcher'::regrole,:'tenant',:'ns');
