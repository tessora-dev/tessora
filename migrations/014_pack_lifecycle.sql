BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- Append-only. The highest revision is the desired and observed state.
CREATE TABLE pack_event (
 tenant text, ns text, revision bigint CHECK (revision BETWEEN 1 AND 9007199254740991),
 active text NOT NULL CHECK (active <> ''),
 pin text NOT NULL CHECK (pin ~ '^[0-9a-f]{64}$'),
 pending text NOT NULL, pending_pin text NOT NULL,
 action text NOT NULL CHECK (action IN ('adopt','stage','cancel','activate')),
 actor text NOT NULL, changed_at timestamptz NOT NULL,
 PRIMARY KEY (tenant,ns,revision),
 CHECK (CASE WHEN action='stage' THEN pending <> '' AND pending <> active
     AND pending_pin ~ '^[0-9a-f]{64}$' ELSE pending='' AND pending_pin='' END)
);
ALTER TABLE pack_event ENABLE ROW LEVEL SECURITY;
ALTER TABLE pack_event FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON pack_event USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON pack_event TO tessora_runtime;
COMMIT;
