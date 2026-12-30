-- Install in the M2 database under the migration owner. The caller controls the transaction.
-- Precreate m2_catalog NOLOGIN NOBYPASSRLS. Never grant kernel rights.
CREATE SCHEMA tessora_registry;
SET LOCAL search_path=tessora_registry,tessora_m2,pg_catalog;
REVOKE ALL ON SCHEMA tessora_registry FROM PUBLIC;
GRANT USAGE ON SCHEMA tessora_registry,tessora_m2 TO m2_catalog;
GRANT SELECT ON tessora_m2.scope_heads,tessora_m2.scope_directory,tessora_m2.policy_heads,tessora_m2.deployments TO m2_catalog;
CREATE TABLE records(tenant token,ns token,id digest,category token NOT NULL,content digest NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,id));
CREATE TABLE history(tenant token,ns token,stream digest,seq bigint CHECK(seq>0),generation bigint NOT NULL CHECK(generation>0),
 state text NOT NULL CHECK(state IN ('QUARANTINED','PUBLISHED','DEPRECATED','REVOKED')),actor token NOT NULL,previous digest,hash digest NOT NULL,evidence digest NOT NULL,
 at_time timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,stream,seq),UNIQUE(tenant,ns,stream,hash),
 CHECK((seq=1)=(previous IS NULL)),FOREIGN KEY(tenant,ns,stream) REFERENCES records);
CREATE FUNCTION guard_history() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_registry AS $$
DECLARE prev history%ROWTYPE;
BEGIN
 IF NOT isfinite(NEW.at_time) OR abs(extract(epoch FROM clock_timestamp()-NEW.at_time))>5 THEN RAISE EXCEPTION 'clock skew' USING ERRCODE='23514'; END IF;
 IF NEW.seq=1 AND NOT EXISTS(SELECT FROM records WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.stream) AND ((category='bundle' AND NEW.state='PUBLISHED') OR (category='candidate' AND NEW.state='QUARANTINED'))) THEN RAISE EXCEPTION 'wrong stream kind' USING ERRCODE='23514'; END IF;
 SELECT * INTO prev FROM history WHERE (tenant,ns,stream)=(NEW.tenant,NEW.ns,NEW.stream) ORDER BY seq DESC LIMIT 1;
 IF NOT FOUND THEN
 IF NEW.seq<>1 OR NEW.generation<>1 OR NEW.state NOT IN ('PUBLISHED','QUARANTINED') THEN RAISE EXCEPTION 'initial state' USING ERRCODE='23514'; END IF;
 ELSIF NEW.seq<>prev.seq+1 OR NEW.previous IS DISTINCT FROM prev.hash OR NEW.at_time<prev.at_time
 OR NEW.generation<>prev.generation+1
 OR NOT ((prev.state='PUBLISHED' AND NEW.state IN ('DEPRECATED','REVOKED')) OR (prev.state='DEPRECATED' AND NEW.state IN ('REVOKED'))) THEN RAISE EXCEPTION 'stale transition' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER ordered_history BEFORE INSERT ON history FOR EACH ROW EXECUTE FUNCTION guard_history();
CREATE TABLE receipts(tenant token,ns token,actor token,operation token,target text CHECK(length(target)>0),key text CHECK(key ~ '^[a-zA-Z0-9_-]{1,128}$'),
 command digest NOT NULL,response digest NOT NULL,PRIMARY KEY(tenant,ns,actor,operation,target,key));
CREATE TABLE queue(tenant token,ns token,id digest,stream digest NOT NULL,seq bigint NOT NULL,topic token NOT NULL,payload digest NOT NULL,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,stream,seq,topic),FOREIGN KEY(tenant,ns,stream,seq) REFERENCES history);
CREATE TABLE acks(tenant token,ns token,id digest,evidence digest NOT NULL,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,id) REFERENCES queue);
CREATE INDEX history_latest ON history(tenant,ns,stream,seq DESC);
CREATE TABLE members(tenant token,ns token,bundle digest,entry digest,kind token NOT NULL,name text NOT NULL,body digest NOT NULL,
 PRIMARY KEY(tenant,ns,bundle,entry),UNIQUE(tenant,ns,bundle,kind,name),FOREIGN KEY(tenant,ns,bundle) REFERENCES records);
CREATE INDEX lookup_member ON members(tenant,ns,kind,name,body);
CREATE TABLE dependencies(tenant token,ns token,bundle digest,entry digest,requires digest,CHECK(entry<>requires),
 PRIMARY KEY(tenant,ns,bundle,entry,requires),FOREIGN KEY(tenant,ns,bundle,entry) REFERENCES members,
 FOREIGN KEY(tenant,ns,bundle,requires) REFERENCES members);
CREATE INDEX required_by ON dependencies(tenant,ns,requires,bundle);
GRANT USAGE ON SCHEMA tessora_registry TO m2_audit;
GRANT SELECT ON history TO m2_audit;
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['records', 'history', 'receipts', 'queue', 'acks', 'members', 'dependencies'] LOOP
 EXECUTE format('ALTER TABLE tessora_registry.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora_registry.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora_registry.%I USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON records,history,receipts,queue,acks,members,dependencies TO m2_catalog;
