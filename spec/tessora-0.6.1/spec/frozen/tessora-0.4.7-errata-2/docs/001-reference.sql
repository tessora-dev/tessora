-- Caller owns transaction. Execute once using a dedicated migration owner.
-- Greenfield 0.4.5 reference. Pre-provision the four NOLOGIN, NOBYPASSRLS
-- group roles named below. Never combine their grants with application roles.
CREATE SCHEMA tessora;
SET LOCAL search_path=tessora,pg_catalog;
CREATE DOMAIN token AS text CHECK (VALUE ~ '^[a-z][a-z0-9_-]{0,62}$');
CREATE DOMAIN digest AS text CHECK (VALUE ~ '^sha256:[0-9a-f]{64}$');
CREATE TABLE scopes(tenant token, ns token, PRIMARY KEY(tenant,ns));
CREATE TABLE releases(tenant token,ns token,hash digest,lock_doc jsonb NOT NULL,PRIMARY KEY(tenant,ns,hash),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE cases(tenant token,ns token,id token,business_key text NOT NULL,version bigint NOT NULL DEFAULT 1 CHECK(version>0),PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,business_key),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE runs(tenant token,ns token,id token,case_id token NOT NULL,release digest NOT NULL,state text NOT NULL CHECK(state IN ('ACTIVE','WAITING','SUSPENDING','SUSPENDED','COMPLETED','FAILED','CANCELLED')),
 outcome text,lock_marker boolean CHECK(lock_marker IS NULL),
 CHECK ((state='COMPLETED' AND outcome IS NOT NULL AND outcome IN ('SUCCEEDED','REJECTED'))
   OR (state<>'COMPLETED' AND outcome IS NULL)),version bigint NOT NULL DEFAULT 1 CHECK(version>0),PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,FOREIGN KEY(tenant,ns,release) REFERENCES releases);
CREATE TABLE tasks(tenant token,ns token,id token,run token NOT NULL,node token NOT NULL,item text NOT NULL DEFAULT '',generation int NOT NULL DEFAULT 1 CHECK(generation>0),epoch bigint NOT NULL DEFAULT 0 CHECK(epoch>=0),state text NOT NULL CHECK (state IN ('BLOCKED','READY','QUEUED','RUNNING','RESULT_PENDING','SUCCEEDED','RETRY_WAIT','INCIDENT','CANCELLED')),due_at timestamptz,lease_until timestamptz,holder token,lock_marker boolean CHECK(lock_marker IS NULL),PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,run) REFERENCES runs,UNIQUE(tenant,ns,run,node,item,generation));
CREATE INDEX ready_tasks ON tasks(tenant,ns,state,due_at) WHERE state IN ('READY','RETRY_WAIT');
CREATE INDEX dispatch_expiry ON tasks(tenant,ns,due_at) WHERE state='QUEUED';
CREATE TABLE tokens(tenant token,ns token,run token,target token,edge token,generation int CHECK(generation>0),item text,consumed_at timestamptz,PRIMARY KEY(tenant,ns,run,target,edge,generation,item),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE joins(tenant token,ns token,run token,node token,generation int CHECK(generation>0),item text,expected jsonb NOT NULL,emitted boolean NOT NULL DEFAULT false,PRIMARY KEY(tenant,ns,run,node,generation,item),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE outputs(tenant token,ns token,task token,content digest NOT NULL,ref text NOT NULL,PRIMARY KEY(tenant,ns,task),FOREIGN KEY(tenant,ns,task) REFERENCES tasks);
CREATE TABLE history(tenant token,ns token,run token,seq bigint CHECK(seq>0),kind text NOT NULL,revision int NOT NULL CHECK(revision>0),body jsonb NOT NULL,at_time timestamptz NOT NULL,PRIMARY KEY(tenant,ns,run,seq),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE receipts(tenant token,ns token,actor token,operation token,target text,request_key text CHECK(request_key ~ '^[A-Za-z0-9_-]{1,128}$'),body_hash digest NOT NULL,response jsonb NOT NULL,expires timestamptz,PRIMARY KEY(tenant,ns,actor,operation,target,request_key),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE subscriptions(tenant token,ns token,run token,node token,generation int CHECK(generation>0),name text NOT NULL,correlation text NOT NULL,consumed_event token,PRIMARY KEY(tenant,ns,run,node,generation),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE INDEX active_wait ON subscriptions(tenant,ns,run,name,correlation) WHERE consumed_event IS NULL;
CREATE TABLE subject_authority (
 tenant token NOT NULL, authority token NOT NULL, subject_id token NOT NULL,
 owning_ns token NOT NULL, ownership_version bigint NOT NULL DEFAULT 1 CHECK(ownership_version>0),
 provenance digest NOT NULL,
 PRIMARY KEY(tenant,authority,subject_id),
 UNIQUE(tenant,authority,subject_id,owning_ns),
 FOREIGN KEY(tenant,owning_ns) REFERENCES scopes(tenant,ns)
);
CREATE TABLE effects (
 tenant token NOT NULL, ns token NOT NULL, authority token NOT NULL,
 subject_id token NOT NULL, operation_key digest NOT NULL, id token NOT NULL,
 action text NOT NULL CHECK(action ~ '^[a-z][a-z0-9_-]{0,62}([.][a-z][a-z0-9_-]{0,62})*$'), unit token NOT NULL,
 task token NOT NULL, epoch bigint NOT NULL CHECK(epoch>0),
 intent digest NOT NULL, grant_id token NOT NULL,
 resource token NOT NULL, resource_revision bigint NOT NULL CHECK(resource_revision>0),
 binding digest NOT NULL, adapter digest NOT NULL,
 state text NOT NULL CHECK(state IN ('PENDING','EXECUTING','CONFIRMED','UNKNOWN','RECONCILING','MANUAL_REVIEW','FAILED')),
 version bigint NOT NULL DEFAULT 1 CHECK(version>0),
 provider_ref text CHECK(length(provider_ref) BETWEEN 1 AND 256),
 receipt token, evidence_digest digest,
 changed_at timestamptz NOT NULL, execute_by timestamptz,
 CHECK ((state='EXECUTING')=(execute_by IS NOT NULL)),
 CHECK (execute_by IS NULL OR execute_by>changed_at),
 PRIMARY KEY(tenant,authority,operation_key),
 UNIQUE(tenant,ns,id), UNIQUE(tenant,ns,grant_id),
 UNIQUE(tenant,authority,subject_id,action,unit),
 FOREIGN KEY(tenant,ns,task) REFERENCES tasks,
 FOREIGN KEY(tenant,authority,subject_id,ns)
   REFERENCES subject_authority(tenant,authority,subject_id,owning_ns),
 CHECK ((state='CONFIRMED')=(receipt IS NOT NULL)),
 CHECK (state NOT IN ('CONFIRMED','FAILED') OR
        (provider_ref IS NOT NULL AND evidence_digest IS NOT NULL))
);
-- The reservation's permanent key prevents any later reattachment.
CREATE TABLE grant_reservations (
 tenant token, ns token, grant_id token, effect_id token NOT NULL,
 reserved_version bigint NOT NULL CHECK(reserved_version>0),
 PRIMARY KEY(tenant,ns,grant_id), UNIQUE(tenant,ns,effect_id,reserved_version),
 UNIQUE(tenant,ns,grant_id,effect_id),
 FOREIGN KEY(tenant,ns,effect_id) REFERENCES effects(tenant,ns,id)
);
CREATE TABLE grant_consumptions (
 tenant token, ns token, grant_id token, effect_id token NOT NULL,
 execution_version bigint NOT NULL CHECK(execution_version>1),
 task token NOT NULL, epoch bigint NOT NULL CHECK(epoch>0),
 PRIMARY KEY(tenant,ns,grant_id), UNIQUE(tenant,ns,effect_id,execution_version),
 FOREIGN KEY(tenant,ns,grant_id,effect_id) REFERENCES grant_reservations(tenant,ns,grant_id,effect_id),
 FOREIGN KEY(tenant,ns,task) REFERENCES tasks
);
CREATE TABLE resolution_authorizations (
 tenant token, ns token, id token, effect_id token NOT NULL,
 expected_version bigint NOT NULL CHECK(expected_version>0), actor token NOT NULL,
 disposition text NOT NULL CHECK(disposition IN ('confirmed','proven_absent')),
 evidence_digest digest NOT NULL, provider_ref text NOT NULL, policy digest NOT NULL,
 expires timestamptz NOT NULL, rationale_ref token NOT NULL,
 PRIMARY KEY(tenant,ns,id), UNIQUE(tenant,ns,id,effect_id),
 FOREIGN KEY(tenant,ns,effect_id) REFERENCES effects(tenant,ns,id)
);
CREATE TABLE effect_evidence (
 tenant token, ns token, effect_id token, effect_version bigint CHECK(effect_version>0),
 disposition text NOT NULL, evidence_kind text NOT NULL, evidence_ref token NOT NULL,
 evidence_revision bigint NOT NULL CHECK(evidence_revision>0), evidence_digest digest NOT NULL,
 provider_ref text NOT NULL CHECK(length(provider_ref) BETWEEN 1 AND 256),
 recorded_at timestamptz NOT NULL, authorization_ref token,
 UNIQUE(tenant,ns,authorization_ref),
 FOREIGN KEY(tenant,ns,authorization_ref,effect_id) REFERENCES resolution_authorizations(tenant,ns,id,effect_id),
 PRIMARY KEY(tenant,ns,effect_id,effect_version),
 FOREIGN KEY(tenant,ns,effect_id) REFERENCES effects(tenant,ns,id),
 CHECK ((disposition,evidence_kind) IN
   (('confirmed','transfer_receipt'),('rejected','final_refusal'),
    ('proven_absent','certified_absence'),('unknown','inconclusive')))
);
-- Invariant trigger only. Provider validation and grant checks belong to the service contract.
CREATE FUNCTION protect_effect() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF NEW.state IN ('PENDING','EXECUTING') AND
    (NEW.receipt IS NOT NULL OR NEW.provider_ref IS NOT NULL OR NEW.evidence_digest IS NOT NULL)
 THEN RAISE EXCEPTION 'stale attempt metadata' USING ERRCODE='23514'; END IF;
 IF TG_OP='INSERT' THEN
   IF NEW.state<>'PENDING' OR NEW.version<>1 THEN
    RAISE EXCEPTION 'initial state must be PENDING v1' USING ERRCODE='23514';
   END IF;
   RETURN NEW;
 END IF;
 IF (NEW.task,NEW.epoch) IS DISTINCT FROM (OLD.task,OLD.epoch)
    AND (OLD.state,NEW.state) NOT IN (('FAILED','PENDING'),('PENDING','EXECUTING'))
 THEN RAISE EXCEPTION 'dispatch identity frozen' USING ERRCODE='23514'; END IF;
 IF ROW(NEW.tenant,NEW.ns,NEW.id,NEW.authority,NEW.operation_key,NEW.subject_id,
        NEW.action,NEW.unit,NEW.intent,NEW.resource,NEW.resource_revision,NEW.binding,NEW.adapter)
    IS DISTINCT FROM
    ROW(OLD.tenant,OLD.ns,OLD.id,OLD.authority,OLD.operation_key,OLD.subject_id,
        OLD.action,OLD.unit,OLD.intent,OLD.resource,OLD.resource_revision,OLD.binding,OLD.adapter)
 THEN RAISE EXCEPTION 'immutable effect identity or intent' USING ERRCODE='23514'; END IF;
 IF OLD.state='CONFIRMED' OR NEW.version<>OLD.version+1 THEN
   RAISE EXCEPTION 'terminal or invalid version' USING ERRCODE='23514';
 END IF;
 IF (OLD.state,NEW.state) NOT IN (
   ('PENDING','EXECUTING'),('EXECUTING','CONFIRMED'),('EXECUTING','UNKNOWN'),
   ('EXECUTING','FAILED'),('UNKNOWN','RECONCILING'),('RECONCILING','CONFIRMED'),
   ('RECONCILING','FAILED'),('RECONCILING','MANUAL_REVIEW'),
   ('MANUAL_REVIEW','CONFIRMED'),('MANUAL_REVIEW','FAILED'),('FAILED','PENDING'))
 THEN RAISE EXCEPTION 'invalid effect transition' USING ERRCODE='23514'; END IF;
 IF (NEW.grant_id IS DISTINCT FROM OLD.grant_id) IS DISTINCT FROM
    (OLD.state='FAILED' AND NEW.state='PENDING')
 THEN RAISE EXCEPTION 'invalid grant replacement' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER freeze_effect BEFORE INSERT OR UPDATE ON effects FOR EACH ROW EXECUTE FUNCTION protect_effect();

-- Invoker rights. A duplicate key aborts the entire reservation or begin transaction.
CREATE FUNCTION pin_effect_grant() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF NEW.state='PENDING' THEN
  INSERT INTO tessora.grant_reservations(tenant,ns,grant_id,effect_id,reserved_version)
  VALUES(NEW.tenant,NEW.ns,NEW.grant_id,NEW.id,NEW.version);
 ELSIF NEW.state='EXECUTING' THEN
  INSERT INTO tessora.grant_consumptions(tenant,ns,grant_id,effect_id,execution_version,task,epoch)
  VALUES(NEW.tenant,NEW.ns,NEW.grant_id,NEW.id,NEW.version,NEW.task,NEW.epoch);
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER pin_effect_grant AFTER INSERT OR UPDATE ON effects
 FOR EACH ROW EXECUTE FUNCTION pin_effect_grant();

CREATE INDEX due_execution ON effects(tenant,ns,execute_by,id) WHERE state='EXECUTING';
ALTER TABLE tasks ADD UNIQUE(tenant,ns,run,id);
CREATE TABLE effect_history(
 tenant token,ns token,run token NOT NULL,effect_id token,version bigint CHECK(version>0),
 task token NOT NULL,epoch bigint NOT NULL CHECK(epoch>0),operation_key digest NOT NULL,
 intent_digest digest NOT NULL,state text NOT NULL,receipt token,recorded_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,effect_id,version),UNIQUE(tenant,ns,run,effect_id,version),
 FOREIGN KEY(tenant,ns,effect_id) REFERENCES effects(tenant,ns,id),
 FOREIGN KEY(tenant,ns,run,task) REFERENCES tasks(tenant,ns,run,id),
 CHECK ((state='CONFIRMED')=(receipt IS NOT NULL)));
CREATE TABLE confirmations(
 LIKE effect_history INCLUDING CONSTRAINTS,
 PRIMARY KEY(tenant,ns,effect_id,version),UNIQUE(tenant,ns,effect_id),
 FOREIGN KEY(tenant,ns,run,effect_id,version) REFERENCES effect_history(tenant,ns,run,effect_id,version),
 CHECK(state='CONFIRMED'));
CREATE TABLE effect_imports(
 tenant token,ns token,run token NOT NULL,effect_id token,version bigint,seq bigint NOT NULL,
 PRIMARY KEY(tenant,ns,effect_id,version),UNIQUE(tenant,ns,run,seq),
 FOREIGN KEY(tenant,ns,run,seq) REFERENCES history,
 FOREIGN KEY(tenant,ns,run,effect_id,version) REFERENCES effect_history(tenant,ns,run,effect_id,version));
CREATE TABLE incidents(
 tenant token,ns token,id token,run token NOT NULL,task token NOT NULL,version bigint NOT NULL CHECK(version>0),
 reason text NOT NULL CHECK(reason IN ('retry_exhausted','ambiguous_effect','projection_lag','invalid_evidence','policy_denied','invalid_input','permission_revoked','internal_failure','business_unhandled','deadline_exceeded','execution_lost')),
 state text NOT NULL,owner token,decision text CHECK(decision IN ('retry','resume','cancel','acknowledge')),evidence digest,
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,run,task) REFERENCES tasks(tenant,ns,run,id),
 CHECK ((state='OPEN' AND owner IS NULL AND decision IS NULL AND evidence IS NULL)
 OR (state='CLAIMED' AND owner IS NOT NULL AND decision IS NULL AND evidence IS NULL)
 OR (state='RESOLVED' AND owner IS NOT NULL AND decision IS NOT NULL AND evidence IS NOT NULL)));
CREATE UNIQUE INDEX active_incident ON incidents(tenant,ns,task,reason) WHERE state<>'RESOLVED';
CREATE FUNCTION log_effect() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
DECLARE r text;
BEGIN
 SELECT run INTO STRICT r FROM tessora.tasks WHERE tenant=NEW.tenant AND ns=NEW.ns AND id=NEW.task;
 INSERT INTO tessora.effect_history VALUES(NEW.tenant,NEW.ns,r,NEW.id,NEW.version,NEW.task,NEW.epoch,
 NEW.operation_key,NEW.intent,NEW.state,NEW.receipt,NEW.changed_at);
 IF NEW.state='CONFIRMED' THEN
 INSERT INTO tessora.confirmations VALUES(NEW.tenant,NEW.ns,r,NEW.id,NEW.version,NEW.task,NEW.epoch,
 NEW.operation_key,NEW.intent,NEW.state,NEW.receipt,NEW.changed_at);
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER log_effect AFTER INSERT OR UPDATE ON effects FOR EACH ROW EXECUTE FUNCTION log_effect();

DO $body$
DECLARE t text;
BEGIN
 FOR t IN SELECT tablename FROM pg_tables WHERE schemaname='tessora' LOOP
  EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',t);
  EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',t);
  IF t<>'subject_authority' THEN
   EXECUTE format('CREATE POLICY scope ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',t);
  END IF;
 END LOOP;
END
$body$;
-- Tenant-wide SELECT only. Default scope policy still enforces the verified owner on writes.
CREATE POLICY authority_read ON subject_authority FOR SELECT
 TO tessora_effect,tessora_reconcile
 USING (tenant=current_setting('app.tenant',true));
CREATE POLICY authority_issue ON subject_authority FOR INSERT TO tessora_issuer
 WITH CHECK (tenant=current_setting('app.tenant',true) AND owning_ns=current_setting('app.ns',true));
CREATE POLICY ledger_read ON effects FOR SELECT TO tessora_effect,tessora_reconcile
 USING (tenant=current_setting('app.tenant',true));
CREATE POLICY proof_read ON effect_evidence FOR SELECT TO tessora_effect,tessora_reconcile
 USING (tenant=current_setting('app.tenant',true));
REVOKE ALL ON subject_authority,effects,effect_evidence FROM PUBLIC;
GRANT USAGE ON SCHEMA tessora TO tessora_effect,tessora_reconcile,tessora_issuer;
GRANT INSERT ON subject_authority TO tessora_issuer;
GRANT SELECT ON subject_authority,effects,effect_evidence TO tessora_effect,tessora_reconcile;
GRANT INSERT ON effects,effect_evidence TO tessora_effect;
GRANT UPDATE(changed_at,execute_by,state,version,provider_ref,receipt,evidence_digest,grant_id,task,epoch)
 ON effects TO tessora_effect;

-- Identity issuance can read only its own namespace. No cross-tenant lookup.
CREATE POLICY authority_owner_read ON subject_authority FOR SELECT TO tessora_issuer
 USING (tenant=current_setting('app.tenant',true) AND owning_ns=current_setting('app.ns',true));
GRANT SELECT ON subject_authority TO tessora_issuer;
REVOKE ALL ON ALL TABLES IN SCHEMA tessora FROM PUBLIC;
GRANT USAGE ON SCHEMA tessora TO tessora_kernel;
GRANT SELECT ON scopes,releases TO tessora_kernel;
GRANT SELECT,INSERT,UPDATE ON cases,runs,tasks,tokens,joins,subscriptions TO tessora_kernel;
GRANT SELECT,INSERT ON outputs,history,receipts,resolution_authorizations TO tessora_kernel;
REVOKE ALL ON effects,effect_evidence,subject_authority,grant_consumptions,grant_reservations FROM tessora_kernel;
GRANT SELECT ON resolution_authorizations TO tessora_effect;
GRANT SELECT,INSERT ON grant_reservations,grant_consumptions,receipts TO tessora_effect;
-- A nullable marker with a null-only CHECK confers row-lock privilege without modifying business columns.
GRANT SELECT(tenant,ns,id,run,state,epoch,holder,lease_until), UPDATE(lock_marker) ON tasks TO tessora_effect;

GRANT SELECT(tenant,ns,id,state),UPDATE(lock_marker) ON runs TO tessora_effect;
GRANT SELECT,INSERT ON effect_history,confirmations TO tessora_effect;
GRANT SELECT ON effect_history,confirmations TO tessora_kernel;
GRANT SELECT,INSERT ON effect_imports TO tessora_kernel;
GRANT SELECT,INSERT,UPDATE ON incidents TO tessora_kernel;
GRANT SELECT ON grant_reservations,grant_consumptions,effect_history TO tessora_reconcile;

CREATE FUNCTION incident_guard() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF TG_OP='INSERT' THEN
  IF NEW.state<>'OPEN' OR NEW.version<>1 THEN RAISE EXCEPTION 'initial incident' USING ERRCODE='23514'; END IF;
 ELSIF NEW.version<>OLD.version+1 OR
   (NEW.tenant,NEW.ns,NEW.id,NEW.run,NEW.task,NEW.reason) IS DISTINCT FROM
   (OLD.tenant,OLD.ns,OLD.id,OLD.run,OLD.task,OLD.reason) OR
   (OLD.state,NEW.state) NOT IN (('OPEN','CLAIMED'),('CLAIMED','RESOLVED')) OR
   (OLD.state='CLAIMED' AND NEW.owner IS DISTINCT FROM OLD.owner) OR
   (NEW.decision='retry' AND OLD.reason<>'retry_exhausted')
 THEN RAISE EXCEPTION 'invalid incident transition' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER incident_guard BEFORE INSERT OR UPDATE ON incidents FOR EACH ROW EXECUTE FUNCTION incident_guard();
CREATE INDEX incident_page ON incidents(tenant,ns,run,id);
