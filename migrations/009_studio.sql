BEGIN;
SET LOCAL search_path=wf,pg_catalog;

CREATE TABLE package_binding (
 tenant text, ns text, digest text, provider text NOT NULL, billing text NOT NULL,
 status text NOT NULL CHECK(status IN ('ACTIVE','DEPRECATED','RETIRED','REVOKED')),
 actor text NOT NULL, changed_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,digest)
);
CREATE TABLE package_export (
 tenant text, ns text, digest text, recipient text, classification text NOT NULL CHECK(classification='public'),
 status text NOT NULL DEFAULT 'ACTIVE' CHECK(status IN ('ACTIVE','DEPRECATED','RETIRED','REVOKED')), PRIMARY KEY(tenant,ns,digest,recipient),
 FOREIGN KEY(tenant,ns,digest) REFERENCES package_binding
);
CREATE TABLE draft (
 tenant text, ns text, id text, revision bigint NOT NULL CHECK(revision>0),
 graph jsonb NOT NULL, digest text NOT NULL, layout jsonb NOT NULL,
 evidence jsonb, author text NOT NULL, updated_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,id)
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['package_binding','package_export','draft'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $rls$;
-- The sole cross-domain projection is a grant addressed to this exact namespace.
CREATE POLICY addressed ON package_export FOR SELECT USING
 (tenant=current_setting('wf.tenant',true) AND recipient=current_setting('wf.ns',true));
GRANT UPDATE(status,actor,changed_at) ON package_binding TO tessora_runtime;
GRANT UPDATE(status) ON package_export TO tessora_runtime;
GRANT UPDATE(revision,graph,digest,layout,author,updated_at) ON draft TO tessora_runtime;
COMMIT;
