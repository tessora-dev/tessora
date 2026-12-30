BEGIN;
-- One row per applied migration, written by the migration in its own
-- transaction. The ledger lives outside wf because it has no tenant scope,
-- and the runtime role has no access to it.
CREATE SCHEMA wf_meta;
REVOKE ALL ON SCHEMA wf_meta FROM PUBLIC;
CREATE TABLE wf_meta.migration (
 version int PRIMARY KEY CHECK (version>0),
 name text NOT NULL UNIQUE,
 -- True for steps that ran before the ledger existed. Their time is unknown.
 adopted boolean NOT NULL DEFAULT false,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 recorded_by name NOT NULL DEFAULT session_user
);
REVOKE ALL ON wf_meta.migration FROM PUBLIC;
DO $baseline$
BEGIN
 -- Every installer applies the steps in order and stops on the first error.
 IF to_regclass('wf.traffic_totals') IS NULL THEN
  RAISE EXCEPTION 'apply migrations through 035 first';
 END IF;
END $baseline$;
INSERT INTO wf_meta.migration(version,name,adopted) VALUES
 (1,'kernel',true),(2,'runtime',true),(3,'identity',true),(4,'access',true),
 (5,'evidence',true),(6,'workflow',true),(7,'effects',true),(8,'agents',true),
 (9,'studio',true),(10,'operations',true),(11,'links',true),(12,'reader_retry',true),
 (13,'workflow_versions',true),(14,'pack_lifecycle',true),(15,'reliability',true),
 (16,'sweep_cleanup',true),(17,'retry_policy',true),(18,'incident_review',true),
 (19,'effect_series',true),(20,'effect_approval',true),(21,'pack_permit',true),
 (22,'pack_publisher',true),(23,'triggers',true),(24,'trigger_events',true),
 (25,'trigger_governance',true),(26,'distributed',true),(27,'handoff',true),
 (28,'dataflow',true),(29,'chain',true),(30,'dense',true),(31,'live',true),
 (32,'closed',true),(33,'upgrade',true),(34,'auto_upgrade',true),(35,'traffic',true),
 (36,'ledger',false);
COMMIT;
