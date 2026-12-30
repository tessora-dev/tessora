-- Empty installation only. Complete the same transaction as 001 through 004.
SET LOCAL search_path=tessora,pg_catalog;
DROP INDEX live_worker;
CREATE UNIQUE INDEX live_instance ON worker_sessions(tenant,ns,worker,instance)
 WHERE state IN ('ACTIVE','DRAINING');
ALTER TABLE worker_sessions ADD UNIQUE(tenant,ns,worker,instance,id);
CREATE TABLE worker_sets(
 tenant token, ns token, worker token, content digest, revision bigint NOT NULL CHECK(revision>0),
 manifest digest NOT NULL, signed_doc jsonb NOT NULL,
 min_instances int NOT NULL CHECK(min_instances>=0), max_instances int NOT NULL CHECK(max_instances BETWEEN 1 AND 10000),
 slots int NOT NULL CHECK(slots BETWEEN 1 AND 1024), total_limit int NOT NULL CHECK(total_limit>0),
 surge int NOT NULL CHECK(surge>=0), unavailable int NOT NULL CHECK(unavailable>=0),
 PRIMARY KEY(tenant,ns,worker,content), UNIQUE(tenant,ns,worker,revision),
 UNIQUE(tenant,ns,worker,content,manifest),
 FOREIGN KEY(tenant,ns,worker,manifest) REFERENCES runtime_manifests,
 CHECK(min_instances<=max_instances AND total_limit<=max_instances*slots
 AND surge<=max_instances AND unavailable<=max_instances AND surge+unavailable>0));
-- Every positive generation above one must reference its immediate predecessor.
-- Immutable parent rows plus the unique key arbitrate even concurrent inserts.
ALTER TABLE runtime_generations
 ADD COLUMN predecessor bigint GENERATED ALWAYS AS (CASE WHEN generation>1 THEN generation-1 END) STORED,
 ADD COLUMN set_digest digest NOT NULL,
 ADD COLUMN replicas int NOT NULL CHECK(replicas BETWEEN 0 AND 10000),
 ADD FOREIGN KEY(tenant,ns,worker,predecessor) REFERENCES runtime_generations(tenant,ns,worker,generation),
 ADD FOREIGN KEY(tenant,ns,worker,set_digest,manifest) REFERENCES worker_sets(tenant,ns,worker,content,manifest),
 ADD UNIQUE(tenant,ns,worker,generation,set_digest);
CREATE FUNCTION check_target() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF NOT EXISTS (SELECT FROM worker_sets w WHERE (w.tenant,w.ns,w.worker,w.content) =
 (NEW.tenant,NEW.ns,NEW.worker,NEW.set_digest) AND NEW.replicas BETWEEN w.min_instances AND w.max_instances)
 OR (NEW.desired->>'generation',NEW.desired->>'replicas',NEW.desired->>'setDigest',NEW.desired->>'manifest',
 NEW.desired->>'tenant',NEW.desired->>'namespace',NEW.desired->>'worker')
 IS DISTINCT FROM (NEW.generation::text,NEW.replicas::text,NEW.set_digest::text,NEW.manifest::text,
 NEW.tenant::text,NEW.ns::text,NEW.worker::text) THEN
 RAISE EXCEPTION 'invalid target' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER validate_target BEFORE INSERT ON runtime_generations FOR EACH ROW EXECUTE FUNCTION check_target();
CREATE TABLE instance_bindings(
 tenant token,ns token,worker token NOT NULL,instance token NOT NULL,session_id token,
 admitted_generation bigint NOT NULL,set_digest digest NOT NULL,enrollment_hash digest NOT NULL,
 PRIMARY KEY(tenant,ns,session_id), UNIQUE(tenant,ns,enrollment_hash),
 FOREIGN KEY(tenant,ns,worker,instance,session_id) REFERENCES worker_sessions(tenant,ns,worker,instance,id),
 FOREIGN KEY(tenant,ns,worker,admitted_generation,set_digest) REFERENCES runtime_generations(tenant,ns,worker,generation,set_digest));
ALTER TABLE worker_sessions ADD CONSTRAINT binding_required FOREIGN KEY(tenant,ns,id)
 REFERENCES instance_bindings(tenant,ns,session_id) DEFERRABLE INITIALLY DEFERRED;
CREATE TABLE broker_names(
 tenant token,ns token,short_name token CHECK(short_name ~ '^[a-z][a-z2-7]{26}$'),full_hash digest NOT NULL,
 preimage jsonb NOT NULL,PRIMARY KEY(tenant,ns,short_name),FOREIGN KEY(tenant,ns) REFERENCES scopes);
ALTER TABLE history ADD CHECK(revision=3 AND kind<>'LeaseRenewed');
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['worker_sets','instance_bindings','broker_names'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scope ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 EXECUTE format('GRANT SELECT ON tessora.%I TO tessora_kernel',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON worker_sets,broker_names TO tessora_controller;
GRANT INSERT ON instance_bindings TO tessora_kernel;
-- Effect begin reads only the binding columns, under the same forced policies.
GRANT SELECT(tenant,ns,id,worker,instance,state,expires) ON worker_sessions TO tessora_effect;
GRANT SELECT(tenant,ns,worker,instance,session_id,set_digest,enrollment_hash) ON instance_bindings TO tessora_effect;
GRANT SELECT(tenant,ns,task,epoch,session_id,grant_hash,closed_at,lease_until) ON attempts TO tessora_effect;
GRANT SELECT(tenant,ns,worker,generation,desired) ON runtime_generations TO tessora_effect;
-- Preserve binding identity and prohibit revival of a terminal process session.
CREATE FUNCTION guard_runtime_session() RETURNS trigger LANGUAGE plpgsql SET search_path=tessora,pg_catalog AS $$
BEGIN
 IF (NEW.tenant,NEW.ns,NEW.id,NEW.worker,NEW.instance,NEW.registration) IS DISTINCT FROM
 (OLD.tenant,OLD.ns,OLD.id,OLD.worker,OLD.instance,OLD.registration)
 OR OLD.state IN ('CLOSED','EXPIRED')
 OR (OLD.state='DRAINING' AND (NEW.state='ACTIVE' OR NEW.expires>OLD.expires))
 OR NEW.seq<OLD.seq OR NEW.seq>OLD.seq+1 THEN
 RAISE EXCEPTION 'invalid session transition' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER runtime_session_transition BEFORE UPDATE ON worker_sessions
 FOR EACH ROW EXECUTE FUNCTION guard_runtime_session();
