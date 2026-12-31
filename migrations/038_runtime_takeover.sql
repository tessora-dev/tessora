BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- A Runtime instance that restarts takes over what its previous session
-- still holds. The Controller moves the hold to the instance's new session.
GRANT UPDATE (session) ON runtime_hold TO tessora_runtime;
INSERT INTO wf_meta.migration(version,name) VALUES (38,'runtime_takeover');
COMMIT;
