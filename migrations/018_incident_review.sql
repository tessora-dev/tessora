BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- The deployment owner pins the verifier. A separate evidence custodian
-- registers hashes of independently retained records. A runtime login
-- cannot grant itself either power.
CREATE TABLE incident_policy (
 tenant text, ns text, public_key text NOT NULL CHECK (public_key ~ '^[0-9a-f]{64}$'),
 lock_marker boolean, PRIMARY KEY (tenant,ns)
);
CREATE TABLE reconciliation_record (
 tenant text, ns text, reference text CHECK (reference ~ '^[A-Z][A-Z0-9]{1,15}-[0-9]{1,20}$'),
 run_id text NOT NULL, evidence_sha256 text NOT NULL CHECK (evidence_sha256 ~ '^[0-9a-f]{64}$'),
 revoked_at timestamptz, lock_marker boolean,
 PRIMARY KEY (tenant,ns,reference),
 FOREIGN KEY (tenant,ns) REFERENCES incident_policy
);
ALTER TABLE incident_policy ENABLE ROW LEVEL SECURITY;
ALTER TABLE incident_policy FORCE ROW LEVEL SECURITY;
ALTER TABLE reconciliation_record ENABLE ROW LEVEL SECURITY;
ALTER TABLE reconciliation_record FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON incident_policy USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON reconciliation_record USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT, UPDATE(lock_marker) ON incident_policy,reconciliation_record TO tessora_runtime;

-- A legacy replica cannot commit its old single-operator waiver in a
-- protected scope. Failing this insert also rolls back the snapshot change.
CREATE POLICY reviewed_waiver ON history AS RESTRICTIVE FOR INSERT WITH CHECK (
 event_type <> 'COMPENSATION_WAIVED'
 OR coalesce(payload->>'proposal','') ~ '^[0-9a-f]{64}$'
 OR NOT EXISTS(SELECT FROM wf.incident_policy p WHERE p.tenant=history.tenant AND p.ns=history.ns)
);
COMMIT;
