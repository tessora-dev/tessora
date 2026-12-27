BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- The deployment authority can approve an exact plan for a service login.
-- No runtime principal may create or change its own approval.
CREATE TABLE IF NOT EXISTS effect_approval (
 tenant text, ns text, run_id text, login name NOT NULL, login_oid oid NOT NULL,
 release_digest text NOT NULL, plan_digest text NOT NULL, expires_at timestamptz NOT NULL,
 revoked_at timestamptz, lock_marker boolean,
 PRIMARY KEY(tenant,ns,run_id), FOREIGN KEY(tenant,ns,run_id) REFERENCES runs
);
-- Support the early combined 019 without attesting who approved legacy rows.
ALTER TABLE effect_approval ADD COLUMN IF NOT EXISTS authorized_by name;
ALTER TABLE effect_approval ADD COLUMN IF NOT EXISTS authorized_at timestamptz;
ALTER TABLE effect_approval ALTER COLUMN authorized_by SET DEFAULT session_user;
ALTER TABLE effect_approval ALTER COLUMN authorized_at SET DEFAULT clock_timestamp();
ALTER TABLE effect_approval ENABLE ROW LEVEL SECURITY;
ALTER TABLE effect_approval FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS scoped ON effect_approval;
CREATE POLICY scoped ON effect_approval USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT, UPDATE(lock_marker) ON effect_approval TO tessora_runtime;

COMMIT;
