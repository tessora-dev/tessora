-- Same empty-store transaction. Seventh NOLOGIN group is tessora_retention.
SET LOCAL search_path=tessora,pg_catalog;
CREATE TABLE resource_heads(
 tenant token,ns token,resource token,revision bigint NOT NULL CHECK(revision>0),
 binding digest NOT NULL,enabled boolean NOT NULL,lock_marker boolean CHECK(lock_marker IS NULL),
 PRIMARY KEY(tenant,ns,resource),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE FUNCTION advance_head() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF NEW.revision<=OLD.revision OR (NEW.tenant,NEW.ns,NEW.resource) IS DISTINCT FROM (OLD.tenant,OLD.ns,OLD.resource)
 THEN RAISE EXCEPTION 'stale publication' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER immutable_head BEFORE UPDATE ON resource_heads FOR EACH ROW EXECUTE FUNCTION advance_head();
CREATE FUNCTION require_resource() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF NEW.state IN ('PENDING','EXECUTING') THEN
  PERFORM 1 FROM resource_heads WHERE (tenant,ns,resource)=(NEW.tenant,NEW.ns,NEW.resource)
   AND revision=NEW.resource_revision AND binding=NEW.binding AND enabled FOR SHARE;
  IF NOT FOUND THEN RAISE EXCEPTION 'precondition failed' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER verify_resource BEFORE INSERT OR UPDATE ON effects FOR EACH ROW EXECUTE FUNCTION require_resource();
CREATE TABLE fleet_heads(
 tenant token,ns token,worker token,generation bigint NOT NULL,admission bigint NOT NULL,
 live int NOT NULL DEFAULT 0 CHECK(live>=0),ceiling int NOT NULL CHECK(ceiling>=0),
 PRIMARY KEY(tenant,ns,worker),FOREIGN KEY(tenant,ns,worker,generation) REFERENCES runtime_generations(tenant,ns,worker,generation),
 CHECK(admission BETWEEN 1 AND generation));
ALTER TABLE runtime_generations ADD COLUMN admission_generation bigint GENERATED ALWAYS AS ((desired->>'admissionGeneration')::bigint) STORED NOT NULL;
CREATE FUNCTION advance_fleet() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
DECLARE prior jsonb; floor_seq bigint; cap int;
BEGIN
 SELECT desired INTO prior FROM runtime_generations WHERE (tenant,ns,worker,generation)=(NEW.tenant,NEW.ns,NEW.worker,NEW.generation-1);
 floor_seq:=CASE WHEN (prior-ARRAY['generation','replicas','admissionGeneration']) =
 (NEW.desired-ARRAY['generation','replicas','admissionGeneration']) THEN (prior->>'admissionGeneration')::bigint ELSE NEW.generation END;
 IF floor_seq IS DISTINCT FROM NEW.admission_generation THEN RAISE EXCEPTION 'admission floor' USING ERRCODE='23514'; END IF;
 SELECT NEW.replicas+CASE WHEN NEW.replicas>0 AND EXISTS(
 SELECT FROM worker_sessions s JOIN instance_bindings b ON (s.tenant,s.ns,s.id)=(b.tenant,b.ns,b.session_id)
 WHERE (s.tenant,s.ns,s.worker)=(NEW.tenant,NEW.ns,NEW.worker) AND s.state IN ('ACTIVE','DRAINING') AND b.set_digest<>NEW.set_digest)
 THEN surge ELSE 0 END INTO cap FROM worker_sets WHERE (tenant,ns,worker,content)=(NEW.tenant,NEW.ns,NEW.worker,NEW.set_digest);
 INSERT INTO fleet_heads VALUES(NEW.tenant,NEW.ns,NEW.worker,NEW.generation,floor_seq,0,cap)
 ON CONFLICT(tenant,ns,worker) DO UPDATE SET generation=excluded.generation,admission=excluded.admission,ceiling=excluded.ceiling;
 RETURN NEW;
END $$;
CREATE TRIGGER publish_target AFTER INSERT ON runtime_generations FOR EACH ROW EXECUTE FUNCTION advance_fleet();
CREATE FUNCTION count_session() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
DECLARE delta int:=0;
BEGIN
 IF TG_OP='INSERT' THEN
  IF NEW.state<>'ACTIVE' THEN RAISE EXCEPTION 'initial state' USING ERRCODE='23514'; END IF;
  delta:=1;
 ELSIF OLD.state IN ('ACTIVE','DRAINING') AND NEW.state IN ('CLOSED','EXPIRED') THEN delta:=-1;
 END IF;
 IF delta<>0 THEN
  UPDATE fleet_heads SET live=live+delta WHERE (tenant,ns,worker)=(NEW.tenant,NEW.ns,NEW.worker)
   AND (delta<0 OR live<ceiling);
  IF NOT FOUND THEN RAISE EXCEPTION 'replica limit' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER count_live AFTER INSERT OR UPDATE OF state ON worker_sessions FOR EACH ROW EXECUTE FUNCTION count_session();
CREATE TABLE broker_sessions(
 tenant token,ns token,session_id token,credential_ref token NOT NULL,consumer token NOT NULL,
 phase text NOT NULL CHECK(phase IN ('PROVISIONING','READY','FENCED','RETIRING','REMOVED')),
 due timestamptz NOT NULL,version bigint NOT NULL CHECK(version>0),
 PRIMARY KEY(tenant,ns,session_id),UNIQUE(tenant,ns,consumer),
 FOREIGN KEY(tenant,ns,session_id) REFERENCES instance_bindings);
CREATE TABLE retention_holds(
 tenant token,ns token,id token,kind text NOT NULL CHECK(kind IN ('LEGAL','AUDIT')),
 evidence digest NOT NULL,placed timestamptz NOT NULL,released timestamptz,
 target_type text NOT NULL CHECK(target_type IN ('namespace','case','run','task','effect','artifact')),
 target_id token NOT NULL, classes text[] NOT NULL,
 CHECK(target_type<>'namespace' OR target_id=ns),
 CHECK(cardinality(classes) BETWEEN 1 AND 5 AND array_position(classes,NULL) IS NULL AND
 classes <@ ARRAY['business','execution','command','artifact','heartbeat']),
 CHECK(NOT ('heartbeat'=ANY(classes)) OR target_type IN ('namespace','case','run','task')),
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns) REFERENCES scopes,CHECK(released>=placed));
CREATE TABLE pulse_heads(
 tenant token,ns token,session_id token,operation text CHECK(operation IN ('renew','observe','advertise')),
 stream_key text,seq bigint NOT NULL CHECK(seq>0),last_hash digest NOT NULL,last_response jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,session_id,operation,stream_key),FOREIGN KEY(tenant,ns,session_id) REFERENCES instance_bindings);
CREATE TABLE pulses(
 tenant token,ns token,session_id token,operation text,stream_key text,seq bigint CHECK(seq>0),
 received timestamptz NOT NULL,request_id token NOT NULL,body_hash digest NOT NULL,response jsonb NOT NULL,
 task token,epoch bigint,previous_until timestamptz,lease_until timestamptz,report jsonb, run_id token, case_ref token,
 PRIMARY KEY(tenant,ns,session_id,operation,stream_key,seq,received),
 FOREIGN KEY(tenant,ns,session_id,operation,stream_key) REFERENCES pulse_heads,
 FOREIGN KEY(tenant,ns,task,epoch,session_id) REFERENCES attempts(tenant,ns,task,epoch,session_id),
 CHECK((operation='observe')=(report IS NOT NULL)),
 CHECK(CASE WHEN operation='renew' THEN task IS NOT NULL AND epoch IS NOT NULL AND previous_until IS NOT NULL
 AND lease_until IS NOT NULL AND received<previous_until AND previous_until<=lease_until AND lease_until<=received+interval '60 seconds'
 AND stream_key=task::text||'/'||epoch::text ELSE task IS NULL AND epoch IS NULL AND previous_until IS NULL AND lease_until IS NULL AND stream_key='session' END)
) PARTITION BY RANGE(received);
-- Current UTC day, three preceding days and ninety days ahead. No service owns DDL.
DO $$ DECLARE first_day date:=(clock_timestamp() AT TIME ZONE 'UTC')::date; d date; n text;
BEGIN
 FOR i IN -3..90 LOOP
  d:=first_day+i; n:='pulses_'||to_char(d,'YYYYMMDD');
  EXECUTE format('CREATE TABLE tessora.%I PARTITION OF tessora.pulses FOR VALUES FROM (%L) TO (%L)',n,d::text||' 00:00:00+00',(d+1)::text||' 00:00:00+00');
  EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
  EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
  EXECUTE format('REVOKE ALL ON tessora.%I FROM PUBLIC',n);
 END LOOP;
END $$;
CREATE FUNCTION tag_pulse() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF NEW.operation='renew' THEN
  SELECT t.run,r.case_id INTO STRICT NEW.run_id,NEW.case_ref FROM tasks t JOIN runs r ON
   (r.tenant,r.ns,r.id)=(t.tenant,t.ns,t.run) WHERE (t.tenant,t.ns,t.id)=(NEW.tenant,NEW.ns,NEW.task);
 ELSE NEW.run_id:=NULL; NEW.case_ref:=NULL; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER pulse_lineage BEFORE INSERT ON pulses FOR EACH ROW EXECUTE FUNCTION tag_pulse();
ALTER TABLE receipts ADD COLUMN retention_targets text[] NOT NULL DEFAULT '{}',
 ADD COLUMN retention_class text NOT NULL DEFAULT 'command' CHECK(retention_class IN ('command','business','execution','artifact'));
CREATE INDEX pulse_expiry ON pulses(tenant,ns,received);
ALTER TABLE receipts ADD CHECK(operation NOT IN ('renew','observe','advertise'));
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['resource_heads','fleet_heads','broker_sessions','retention_holds','pulse_heads','pulses'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 EXECUTE format('GRANT SELECT ON tessora.%I TO tessora_kernel',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT,UPDATE(revision,binding,enabled) ON resource_heads TO tessora_issuer;
GRANT SELECT,UPDATE(lock_marker) ON resource_heads TO tessora_effect;
GRANT INSERT,UPDATE ON fleet_heads,pulse_heads TO tessora_kernel;
GRANT INSERT ON pulses TO tessora_kernel;
GRANT SELECT,INSERT,UPDATE(phase,due,version,credential_ref) ON broker_sessions TO tessora_controller;
GRANT SELECT,INSERT,UPDATE(released) ON retention_holds TO tessora_issuer;
GRANT USAGE ON SCHEMA tessora TO tessora_retention;
GRANT SELECT(tenant,ns,target_type,target_id,classes,released) ON retention_holds TO tessora_retention;
GRANT SELECT ON scope_directory TO tessora_retention;
GRANT INSERT(tenant,ns,reader,revision,scan) ON directory_audit TO tessora_retention;
CREATE POLICY retention_directory ON scope_directory FOR SELECT TO tessora_retention USING(reader=session_user);
CREATE POLICY retention_scan ON directory_audit FOR INSERT TO tessora_retention WITH CHECK(reader=session_user);
GRANT SELECT(tenant,ns,session_id,operation,stream_key,seq,received),DELETE ON pulses TO tessora_retention;
-- Identical eligibility on SELECT and DELETE avoids starvation behind a held prefix.
CREATE POLICY expiry ON pulses AS RESTRICTIVE FOR ALL TO tessora_retention USING(
 received<=statement_timestamp()-interval '24 hours'
 AND COALESCE((SELECT d.enabled FROM scope_directory d WHERE d.reader=session_user
 AND (d.tenant,d.ns)=(pulses.tenant,pulses.ns) ORDER BY d.revision DESC LIMIT 1),false)
 AND NOT EXISTS (SELECT FROM retention_holds h WHERE (h.tenant,h.ns)=(pulses.tenant,pulses.ns)
 AND h.released IS NULL AND 'heartbeat'=ANY(h.classes) AND
 (h.target_type='namespace' OR (h.target_type='case' AND h.target_id=pulses.case_ref)
 OR (h.target_type='run' AND h.target_id=pulses.run_id) OR (h.target_type='task' AND h.target_id=pulses.task))));
CREATE FUNCTION guard_redaction() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF NEW.tombstone AND EXISTS(SELECT FROM retention_holds WHERE (tenant,ns)=(NEW.tenant,NEW.ns) AND released IS NULL
 AND NEW.retention_class=ANY(classes)
 AND (target_type='namespace' OR target_type||'/'||target_id=ANY(NEW.retention_targets)))
 THEN RAISE EXCEPTION 'held' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER check_hold BEFORE UPDATE ON receipts FOR EACH ROW EXECUTE FUNCTION guard_redaction();
CREATE FUNCTION advance_pulse() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF TG_OP='INSERT' THEN
  IF NEW.seq<>1 THEN RAISE EXCEPTION 'initial sequence' USING ERRCODE='23514'; END IF;
 ELSIF (NEW.tenant,NEW.ns,NEW.session_id,NEW.operation,NEW.stream_key) IS DISTINCT FROM
 (OLD.tenant,OLD.ns,OLD.session_id,OLD.operation,OLD.stream_key) OR NEW.seq<>OLD.seq+1
 THEN RAISE EXCEPTION 'sequence conflict' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER pulse_order BEFORE INSERT OR UPDATE ON pulse_heads FOR EACH ROW EXECUTE FUNCTION advance_pulse();
CREATE FUNCTION release_hold() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF (TG_OP='INSERT' AND NEW.released IS NOT NULL) OR
 (TG_OP='UPDATE' AND (OLD.released IS NOT NULL OR NEW.released IS NULL OR NEW.released>clock_timestamp()))
 THEN RAISE EXCEPTION 'invalid hold release' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER hold_once BEFORE INSERT OR UPDATE ON retention_holds FOR EACH ROW EXECUTE FUNCTION release_hold();
