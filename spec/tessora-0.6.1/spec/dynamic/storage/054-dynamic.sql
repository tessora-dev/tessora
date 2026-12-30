-- Install in the M2 database under the migration owner. The caller controls the transaction.
-- Precreate m2_planner NOLOGIN NOBYPASSRLS. Never grant kernel rights.
CREATE SCHEMA tessora_dynamic;
SET LOCAL search_path=tessora_dynamic,tessora_m2,pg_catalog;
REVOKE ALL ON SCHEMA tessora_dynamic FROM PUBLIC;
GRANT USAGE ON SCHEMA tessora_dynamic,tessora_m2 TO m2_planner;
GRANT SELECT ON tessora_m2.scope_heads,tessora_m2.scope_directory,tessora_m2.policy_heads,tessora_m2.deployments TO m2_planner;
CREATE TABLE records(tenant token,ns token,id digest,category token NOT NULL,content digest NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,id));
CREATE TABLE history(tenant token,ns token,stream digest,seq bigint CHECK(seq>0),generation bigint NOT NULL CHECK(generation>0),
 state text NOT NULL CHECK(state IN ('DRAFT','ADMITTED','RUNNING','PAUSED','WAITING','FENCED','CANCELLING','CANCELLED','COMPLETED','FAILED')),actor token NOT NULL,previous digest,hash digest NOT NULL,evidence digest NOT NULL,
 at_time timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,stream,seq),UNIQUE(tenant,ns,stream,hash),
 CHECK((seq=1)=(previous IS NULL)),FOREIGN KEY(tenant,ns,stream) REFERENCES records);
CREATE FUNCTION guard_history() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_dynamic AS $$
DECLARE prev history%ROWTYPE;
BEGIN
 IF NOT isfinite(NEW.at_time) OR abs(extract(epoch FROM clock_timestamp()-NEW.at_time))>5 THEN RAISE EXCEPTION 'clock skew' USING ERRCODE='23514'; END IF;
 IF NEW.seq=1 AND NOT EXISTS(SELECT FROM records WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.stream) AND ((category='plan' AND NEW.state='DRAFT') OR (category='run' AND NEW.state='ADMITTED'))) THEN RAISE EXCEPTION 'wrong stream kind' USING ERRCODE='23514'; END IF;
 SELECT * INTO prev FROM history WHERE (tenant,ns,stream)=(NEW.tenant,NEW.ns,NEW.stream) ORDER BY seq DESC LIMIT 1;
 IF NOT FOUND THEN
 IF NEW.seq<>1 OR NEW.generation<>1 OR NEW.state NOT IN ('DRAFT','ADMITTED') THEN RAISE EXCEPTION 'initial state' USING ERRCODE='23514'; END IF;
 ELSIF NEW.seq<>prev.seq+1 OR NEW.previous IS DISTINCT FROM prev.hash OR NEW.at_time<prev.at_time
 OR NEW.generation<>prev.generation+ (CASE WHEN NEW.state IN ('PAUSED','FENCED','CANCELLING') OR (prev.state='PAUSED' AND NEW.state='RUNNING') THEN 1 ELSE 0 END)
 OR NOT ((prev.state='ADMITTED' AND NEW.state IN ('RUNNING','PAUSED','FENCED','CANCELLING','FAILED')) OR (prev.state='RUNNING' AND NEW.state IN ('RUNNING','PAUSED','WAITING','FENCED','CANCELLING','COMPLETED','FAILED')) OR (prev.state='WAITING' AND NEW.state IN ('RUNNING','PAUSED','FENCED','CANCELLING','FAILED')) OR (prev.state='PAUSED' AND NEW.state IN ('RUNNING','FENCED','CANCELLING')) OR (prev.state='FENCED' AND NEW.state IN ('CANCELLING','CANCELLED','FAILED')) OR (prev.state='CANCELLING' AND NEW.state IN ('CANCELLED'))) THEN RAISE EXCEPTION 'stale transition' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ordered_history BEFORE INSERT ON history FOR EACH ROW EXECUTE FUNCTION guard_history();
CREATE TABLE receipts(tenant token,ns token,actor token,operation token,target text CHECK(length(target)>0),key text CHECK(key ~ '^[a-zA-Z0-9_-]{1,128}$'),
 command digest NOT NULL,response digest NOT NULL,PRIMARY KEY(tenant,ns,actor,operation,target,key));
CREATE TABLE queue(tenant token,ns token,id digest,stream digest NOT NULL,seq bigint NOT NULL,topic token NOT NULL,payload digest NOT NULL,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,stream,seq,topic),FOREIGN KEY(tenant,ns,stream,seq) REFERENCES history);
CREATE TABLE acks(tenant token,ns token,id digest,evidence digest NOT NULL,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,id) REFERENCES queue);
CREATE INDEX history_latest ON history(tenant,ns,stream,seq DESC);
GRANT USAGE ON SCHEMA tessora_registry TO m2_planner;
GRANT SELECT ON tessora_registry.history,tessora_registry.members,tessora_registry.dependencies TO m2_planner;
CREATE TABLE plans(tenant token,ns token,id token,version bigint CHECK(version>0),hash digest NOT NULL,parent digest,author token NOT NULL,owner_id token NOT NULL,
 prior_version bigint GENERATED ALWAYS AS (version-1) STORED,
 PRIMARY KEY(tenant,ns,id,version),UNIQUE(tenant,ns,hash),UNIQUE(tenant,ns,id,version,hash),CHECK((version=1)=(parent IS NULL)),
 FOREIGN KEY(tenant,ns,hash) REFERENCES records,FOREIGN KEY(tenant,ns,id,prior_version,parent) REFERENCES plans(tenant,ns,id,version,hash));
CREATE TABLE runs(tenant token,ns token,id token,stream digest NOT NULL,plan digest NOT NULL,boundary digest NOT NULL,admission digest NOT NULL,
 activation digest NOT NULL,PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,stream),UNIQUE(tenant,ns,activation),
 FOREIGN KEY(tenant,ns,plan) REFERENCES plans(tenant,ns,hash),FOREIGN KEY(tenant,ns,stream) REFERENCES records);
CREATE TABLE allocations(tenant token,ns token,run token,activation digest,ordinal int NOT NULL CHECK(ordinal BETWEEN 1 AND 256),parent digest NOT NULL,
 child digest NOT NULL,receipt digest NOT NULL,CHECK(parent<>child),PRIMARY KEY(tenant,ns,run,activation),UNIQUE(tenant,ns,run,parent,ordinal),
 FOREIGN KEY(tenant,ns,run) REFERENCES runs);
GRANT USAGE ON SCHEMA tessora_dynamic TO m2_audit;
GRANT SELECT ON history TO m2_audit;
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['records', 'history', 'receipts', 'queue', 'acks', 'plans', 'runs', 'allocations'] LOOP
 EXECUTE format('ALTER TABLE tessora_dynamic.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora_dynamic.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora_dynamic.%I USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON records,history,receipts,queue,acks,plans,runs,allocations TO m2_planner;
