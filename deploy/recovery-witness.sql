-- Provision once in a separate, durable database. Never restore this
-- registry from a workflow dump. Run as its owner, after creating recovery.
\set ON_ERROR_STOP on
BEGIN;
CREATE SCHEMA custody;
REVOKE ALL ON SCHEMA custody FROM PUBLIC;
GRANT USAGE ON SCHEMA custody TO recovery;
CREATE TABLE custody.scope (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 tenant text NOT NULL, ns text NOT NULL, identity uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO custody.scope(tenant,ns) VALUES (:'tenant',:'ns');
CREATE TABLE custody.activation (
 digest text PRIMARY KEY CHECK(digest ~ '^[0-9a-f]{64}$'),
 destination oid NOT NULL, dbname name NOT NULL, target uuid NOT NULL,
 committed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
REVOKE ALL ON custody.scope,custody.activation FROM PUBLIC,recovery;
GRANT SELECT ON custody.scope,custody.activation TO recovery;
GRANT INSERT(digest,destination,dbname,target) ON custody.activation TO recovery;
COMMIT;
