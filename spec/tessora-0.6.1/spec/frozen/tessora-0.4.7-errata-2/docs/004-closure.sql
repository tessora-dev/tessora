-- 0.4.3 greenfield only. Same owner and transaction as 001 through 003.
SET LOCAL search_path=tessora,pg_catalog;
ALTER TABLE scopes ADD COLUMN lock_marker boolean CHECK(lock_marker IS NULL);
ALTER TABLE runtime_generations ADD COLUMN lock_marker boolean CHECK(lock_marker IS NULL);
GRANT UPDATE(lock_marker) ON scopes TO tessora_kernel,tessora_controller;
GRANT UPDATE(lock_marker) ON runtime_generations TO tessora_kernel;
ALTER TABLE adapter_calls ADD COLUMN connector_scope digest,
 ADD CHECK ((profile IN ('conductor_v1','temporal_workflow_v1','temporal_standalone_preview'))=(connector_scope IS NOT NULL)),
 ADD CHECK(remote_ref IS NULL OR (connector_scope IS NOT NULL AND length(remote_ref) BETWEEN 1 AND 255)),
 ADD CHECK(remote_run IS NULL OR (remote_ref IS NOT NULL AND length(remote_run) BETWEEN 1 AND 255)),
 ADD CHECK((phase='CLOSED')=(disposition IS NOT NULL));
CREATE UNIQUE INDEX bound_remote ON adapter_calls(tenant,ns,connector_scope,remote_ref) WHERE remote_ref IS NOT NULL;
CREATE FUNCTION protect_adapter_call() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF TG_OP='INSERT' THEN
  IF NEW.version<>1 OR NEW.phase<>'RESERVED' OR NEW.remote_ref IS NOT NULL OR NEW.remote_run IS NOT NULL
  THEN RAISE EXCEPTION 'invalid reservation' USING ERRCODE='23514'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.version<>OLD.version+1 OR
 (OLD.remote_ref IS NOT NULL AND NEW.remote_ref IS DISTINCT FROM OLD.remote_ref) OR
 (OLD.remote_run IS NOT NULL AND NEW.remote_run IS DISTINCT FROM OLD.remote_run) OR
 (NEW.connector_scope IS NOT NULL AND NEW.phase='ACTIVE' AND NEW.remote_ref IS NULL) OR
 (NEW.phase=OLD.phase AND NOT (NEW.phase='ACTIVE' AND OLD.remote_run IS NULL AND NEW.remote_run IS NOT NULL)) OR
 NOT ((OLD.phase='RESERVED' AND NEW.phase IN ('ACTIVE','UNCERTAIN','CANCEL_PENDING','FENCED')) OR
 (OLD.phase='ACTIVE' AND NEW.phase IN ('ACTIVE','UNCERTAIN','CANCEL_PENDING','CLOSED','FENCED')) OR
 (OLD.phase='UNCERTAIN' AND NEW.phase IN ('ACTIVE','CANCEL_PENDING','FENCED')) OR
 (OLD.phase='CANCEL_PENDING' AND NEW.phase='FENCED'))
 THEN RAISE EXCEPTION 'adapter transition rejected' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER protect_adapter_call BEFORE INSERT OR UPDATE ON adapter_calls FOR EACH ROW EXECUTE FUNCTION protect_adapter_call();
CREATE TABLE adapter_events(tenant token,ns token,task token,epoch bigint,version bigint,phase text NOT NULL,
 recorded_at timestamptz NOT NULL,PRIMARY KEY(tenant,ns,task,epoch,version),
 FOREIGN KEY(tenant,ns,task,epoch) REFERENCES adapter_calls);
CREATE TABLE trust_records(tenant token,ns token,kind text CHECK(kind IN ('issuer','binding','enrollment','bundle','features','negotiation')),
 id token,revision bigint CHECK(revision>0),document jsonb NOT NULL,content digest NOT NULL,
 PRIMARY KEY(tenant,ns,kind,id,revision),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE assertion_waits(tenant token,ns token,run token,node token,generation int CHECK(generation>0),
 wait_id token NOT NULL,activated timestamptz NOT NULL,deadline timestamptz NOT NULL,
 issuer token NOT NULL,correlation digest NOT NULL,schema_digest digest NOT NULL,
 state text NOT NULL CHECK(state IN ('WAITING','CONSUMED','EXPIRED')),
 PRIMARY KEY(tenant,ns,run,node,generation),UNIQUE(tenant,ns,wait_id),
 FOREIGN KEY(tenant,ns,run) REFERENCES runs,CHECK(activated<deadline));
CREATE TABLE assertion_uses(tenant token,ns token,issuer token,event_id token,wait_id token NOT NULL,
 signed_body jsonb NOT NULL,accepted timestamptz NOT NULL,PRIMARY KEY(tenant,ns,issuer,event_id),
 UNIQUE(tenant,ns,wait_id),FOREIGN KEY(tenant,ns,wait_id) REFERENCES assertion_waits(tenant,ns,wait_id));
CREATE TABLE authorization_evidence(tenant token,ns token,grant_id token,run token NOT NULL,node token NOT NULL,
 generation int NOT NULL CHECK(generation>0),target digest NOT NULL,actor token NOT NULL,signed_body jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,grant_id),UNIQUE(tenant,ns,run,node,generation),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE upload_sessions(tenant token,ns token,id token,task token NOT NULL,epoch bigint NOT NULL,
 content digest NOT NULL,bytes bigint NOT NULL CHECK(bytes BETWEEN 0 AND 1073741824),
 media_type text NOT NULL,classification text NOT NULL CHECK(classification IN ('internal','confidential','restricted')),
 ticket_hash digest NOT NULL,expires timestamptz NOT NULL,revision bigint NOT NULL CHECK(revision>0),
 state text NOT NULL CHECK(state IN ('ALLOCATED','UPLOADING','STAGED','VERIFIED','QUARANTINED','EXPIRED')),
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,task,epoch) REFERENCES attempts);
CREATE TABLE upload_parts(tenant token,ns token,upload token,part int CHECK(part BETWEEN 1 AND 128),
 content digest NOT NULL,bytes int NOT NULL CHECK(bytes BETWEEN 0 AND 8388608),stored_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,upload,part),FOREIGN KEY(tenant,ns,upload) REFERENCES upload_sessions);
ALTER TABLE receipts ADD COLUMN recorded_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
 ADD COLUMN tombstone boolean NOT NULL DEFAULT false,
 ADD CHECK(expires IS NULL OR expires>=recorded_at),
 ADD CHECK(NOT tombstone OR response='{}'::jsonb);
CREATE FUNCTION redact_receipt() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF OLD.tombstone OR NOT NEW.tombstone OR OLD.expires IS NULL OR clock_timestamp()<OLD.expires
 THEN RAISE EXCEPTION 'receipt protected' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER redact_receipt BEFORE UPDATE ON receipts FOR EACH ROW EXECUTE FUNCTION redact_receipt();
DO $$
DECLARE n text;
BEGIN
 FOREACH n IN ARRAY ARRAY['adapter_events','trust_records','assertion_waits','assertion_uses','authorization_evidence','upload_sessions','upload_parts'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON adapter_events,assertion_waits,assertion_uses,authorization_evidence,upload_sessions,upload_parts TO tessora_kernel;
GRANT UPDATE(state) ON assertion_waits TO tessora_kernel;
GRANT UPDATE(state,expires,ticket_hash,revision) ON upload_sessions TO tessora_kernel;
GRANT SELECT,INSERT ON trust_records TO tessora_controller;

GRANT SELECT ON trust_records TO tessora_kernel,tessora_effect;
GRANT SELECT ON authorization_evidence,assertion_uses TO tessora_effect;
GRANT UPDATE(tombstone,response) ON receipts TO tessora_kernel;
CREATE INDEX receipt_expiry ON receipts(tenant,ns,expires) WHERE NOT tombstone;
CREATE INDEX upload_expiry ON upload_sessions(tenant,ns,expires) WHERE state IN ('ALLOCATED','UPLOADING','STAGED');
-- Kernel retention job may set one cutoff on a previously open receipt.
GRANT UPDATE(expires) ON receipts TO tessora_kernel;
CREATE OR REPLACE FUNCTION redact_receipt() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF OLD.tombstone THEN RAISE EXCEPTION 'immutable tombstone' USING ERRCODE='23514'; END IF;
 IF OLD.expires IS NULL AND NEW.expires IS NOT NULL AND NEW.expires>clock_timestamp()
 AND NEW.response=OLD.response AND NOT NEW.tombstone THEN RETURN NEW; END IF;
 IF NEW.expires IS DISTINCT FROM OLD.expires OR NOT NEW.tombstone OR OLD.expires IS NULL OR clock_timestamp()<OLD.expires
 THEN RAISE EXCEPTION 'receipt protected' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
ALTER TABLE upload_sessions ADD COLUMN terminal_at timestamptz,
 ADD CHECK((state IN ('EXPIRED','QUARANTINED','VERIFIED'))=(terminal_at IS NOT NULL));
GRANT UPDATE(terminal_at) ON upload_sessions TO tessora_kernel;
ALTER TABLE adapter_calls ADD COLUMN fenced_at timestamptz,ADD CHECK((phase='FENCED')=(fenced_at IS NOT NULL));
GRANT UPDATE(fenced_at) ON adapter_calls TO tessora_kernel;
CREATE TABLE enrollment_challenges(tenant token,ns token,id token,instance token NOT NULL,
 challenge_hash digest NOT NULL,expires timestamptz NOT NULL,used_at timestamptz,
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns) REFERENCES scopes);
ALTER TABLE enrollment_challenges ENABLE ROW LEVEL SECURITY;
ALTER TABLE enrollment_challenges FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON enrollment_challenges USING(tenant=current_setting('app.tenant',true) AND ns=current_setting('app.ns',true));
GRANT SELECT,INSERT,UPDATE(used_at) ON enrollment_challenges TO tessora_controller;
ALTER TABLE scheduling ADD CHECK(weight<=100);
