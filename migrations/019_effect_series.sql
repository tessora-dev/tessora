BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- A revoked observation cannot be revived by a custodian.
CREATE POLICY permanent_revocation ON reconciliation_record AS RESTRICTIVE
 FOR UPDATE USING (revoked_at IS NULL) WITH CHECK (true);

-- The deployment authority can approve an exact plan for a service login.
-- No runtime principal may create or change its own approval.
CREATE TABLE effect_approval (
 tenant text, ns text, run_id text, login name NOT NULL, login_oid oid NOT NULL,
 release_digest text NOT NULL, plan_digest text NOT NULL, expires_at timestamptz NOT NULL,
 revoked_at timestamptz, lock_marker boolean,
 PRIMARY KEY(tenant,ns,run_id), FOREIGN KEY(tenant,ns,run_id) REFERENCES runs
);
ALTER TABLE effect_approval ENABLE ROW LEVEL SECURITY;
ALTER TABLE effect_approval FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON effect_approval USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT, UPDATE(lock_marker) ON effect_approval TO tessora_runtime;

-- A completed root can authorize at most one series. Its business key
-- cannot be reused by another root even after an ambiguous transmission.
CREATE TABLE effect_series (
 tenant text, ns text, run_id text, business_key text NOT NULL,
 initiator text NOT NULL, creator text NOT NULL, release_digest text NOT NULL,
 plan_digest text NOT NULL, steps jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,run_id), UNIQUE(tenant,ns,business_key),
 FOREIGN KEY(tenant,ns,run_id) REFERENCES runs
);
CREATE TABLE effect_event (
 tenant text, ns text, run_id text, revision bigint CHECK (revision>0),
 actor text NOT NULL, happened_at timestamptz NOT NULL,
 operation_key text NOT NULL, provider text NOT NULL, outcome text NOT NULL,
 receipt text, reference text, position int NOT NULL, reverse_step boolean NOT NULL,
 state text NOT NULL CHECK (state IN ('READY','UNKNOWN_OUTCOME','ESCALATED','SETTLED','REVERSED','STOPPED','CORRECTION_REQUIRED')),
 PRIMARY KEY(tenant,ns,run_id,revision),
 FOREIGN KEY(tenant,ns,run_id) REFERENCES effect_series,
 CHECK ((outcome IN ('CONFIRMED','NOT_EXECUTED'))=(receipt IS NOT NULL)),
 UNIQUE(tenant,ns,provider,receipt)
);
CREATE UNIQUE INDEX one_effect_send ON effect_event(tenant,ns,operation_key) WHERE outcome='RESERVED';
CREATE UNIQUE INDEX one_effect_fact ON effect_event(tenant,ns,operation_key) WHERE receipt IS NOT NULL;
CREATE UNIQUE INDEX one_effect_ticket ON effect_event(tenant,ns,reference) WHERE reference IS NOT NULL;
CREATE TABLE effect_attestation (
 tenant text, ns text, run_id text, revision bigint,
 statement text NOT NULL, signature text NOT NULL,
 PRIMARY KEY(tenant,ns,run_id,revision),
 FOREIGN KEY(tenant,ns,run_id,revision) REFERENCES effect_event
);
CREATE TABLE workflow_referral (
 tenant text, ns text, run_id text, revision bigint, actor text NOT NULL,
 reference text NOT NULL, referred_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,run_id,revision), UNIQUE(tenant,ns,reference),
 FOREIGN KEY(tenant,ns,run_id) REFERENCES runs
);
DO $scope$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['effect_series','effect_event','effect_attestation','workflow_referral'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $scope$;
COMMIT;
