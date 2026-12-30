-- Install after the corrected 050, 053 and 054. One new NOLOGIN group m2_scheduler.
SET LOCAL search_path=tessora_dynamic,tessora_m2,pg_catalog;
GRANT USAGE ON SCHEMA tessora_dynamic,tessora_m2 TO m2_scheduler;
GRANT SELECT ON tessora_m2.scope_directory,tessora_m2.scope_heads TO m2_scheduler;
ALTER TABLE tessora_m2.cases ADD UNIQUE(tenant,ns,id,release);
ALTER TABLE tessora_m2.budgets ADD UNIQUE(tenant,ns,id,case_id,profile);
ALTER TABLE runs ADD COLUMN case_id token NOT NULL, ADD COLUMN host digest NOT NULL,
 ADD COLUMN budget token NOT NULL, ADD COLUMN profile digest NOT NULL,
 ADD COLUMN parent digest, ADD COLUMN delegation digest, ADD COLUMN parent_activation digest,
 ADD COLUMN root_id token NOT NULL, ADD COLUMN root_gen bigint NOT NULL CHECK(root_gen>0),
 ADD COLUMN owner_id token NOT NULL, ADD COLUMN mode token NOT NULL CHECK(mode IN ('personal','managed','shared','restricted','ephemeral')),
 ADD UNIQUE(tenant,ns,case_id), ADD UNIQUE(tenant,ns,admission), ADD UNIQUE(tenant,ns,id,budget),
 ADD CHECK((parent IS NULL AND delegation IS NULL AND parent_activation IS NULL AND root_id=id) OR
 (parent IS NOT NULL AND delegation IS NOT NULL AND parent_activation IS NOT NULL AND parent<>admission)),
 ADD FOREIGN KEY(tenant,ns,case_id,host) REFERENCES tessora_m2.cases(tenant,ns,id,release),
 ADD FOREIGN KEY(tenant,ns,budget,case_id,profile) REFERENCES tessora_m2.budgets(tenant,ns,id,case_id,profile);
CREATE UNIQUE INDEX one_child ON runs(tenant,ns,parent,parent_activation) WHERE parent IS NOT NULL;
ALTER TABLE allocations ADD COLUMN delegation digest NOT NULL, ADD COLUMN child_plan digest NOT NULL,
 ADD UNIQUE(tenant,ns,parent,activation);
CREATE TABLE accepted_edges(tenant token,ns token,parent digest,activation digest,delegation digest NOT NULL,
 source_ns token NOT NULL,attestation digest NOT NULL,child_plan digest NOT NULL,PRIMARY KEY(tenant,ns,parent,activation),
 UNIQUE(tenant,ns,parent,activation,delegation,child_plan));
ALTER TABLE runs ADD FOREIGN KEY(tenant,ns,parent,parent_activation,delegation,plan)
 REFERENCES accepted_edges(tenant,ns,parent,activation,delegation,child_plan);
CREATE TABLE operation_links(tenant token,ns token,op digest,run token NOT NULL,leaf token NOT NULL,
 node token NOT NULL,activation digest NOT NULL,ordinal int NOT NULL CHECK(ordinal>0),phase text NOT NULL DEFAULT 'reserve' CHECK(phase='reserve'),
 attribution digest NOT NULL,PRIMARY KEY(tenant,ns,op),UNIQUE(tenant,ns,run,activation,ordinal),
 FOREIGN KEY(tenant,ns,run,leaf) REFERENCES runs(tenant,ns,id,budget),
 FOREIGN KEY(tenant,ns,leaf,op,phase) REFERENCES tessora_m2.postings(tenant,ns,budget,op,phase) DEFERRABLE INITIALLY DEFERRED);
CREATE TABLE revocations(tenant token,ns token,admission digest,revoked_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 evidence digest NOT NULL,PRIMARY KEY(tenant,ns,admission),FOREIGN KEY(tenant,ns,admission) REFERENCES runs(tenant,ns,admission));
CREATE TABLE schedules(tenant token,ns token,id token,plan digest NOT NULL,owner_id token NOT NULL,service token NOT NULL,
 mandate digest NOT NULL,period_seconds int NOT NULL CHECK(period_seconds BETWEEN 60 AND 31536000),
 starts timestamptz NOT NULL,ends timestamptz NOT NULL CHECK(ends>starts),max_ticks int NOT NULL CHECK(max_ticks>0),
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,plan) REFERENCES plans(tenant,ns,hash));
CREATE TABLE schedule_events(tenant token,ns token,id token,generation bigint CHECK(generation>0),
 state text NOT NULL CHECK(state IN ('ACTIVE','PAUSED','SUSPENDED','ENDED')),evidence digest NOT NULL,
 PRIMARY KEY(tenant,ns,id,generation),FOREIGN KEY(tenant,ns,id) REFERENCES schedules);
CREATE TABLE ticks(tenant token,ns token,id token,generation bigint NOT NULL,due timestamptz,activation digest NOT NULL,
 PRIMARY KEY(tenant,ns,id,due),UNIQUE(tenant,ns,activation),FOREIGN KEY(tenant,ns,id,generation) REFERENCES schedule_events);
CREATE FUNCTION schedule_guard() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_dynamic AS $$
DECLARE v bigint; s text; a schedules%ROWTYPE; elapsed numeric;
BEGIN
 SELECT generation,state INTO v,s FROM schedule_events WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id) ORDER BY generation DESC LIMIT 1;
 IF TG_TABLE_NAME='schedule_events' THEN
 IF NEW.generation<>coalesce(v,0)+1 OR (v IS NULL AND NEW.state<>'ACTIVE') OR s='ENDED' OR s=NEW.state
 THEN RAISE EXCEPTION 'schedule transition' USING ERRCODE='23514'; END IF;
 ELSE
 SELECT * INTO STRICT a FROM schedules WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id);
 elapsed:=extract(epoch FROM NEW.due-a.starts);
 IF s IS DISTINCT FROM 'ACTIVE' OR v<>NEW.generation OR elapsed<0 OR mod(elapsed,a.period_seconds)<>0 OR NEW.due>=a.ends
 OR elapsed/a.period_seconds>=a.max_ticks OR NEW.due>clock_timestamp()
 THEN RAISE EXCEPTION 'ineligible tick' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER schedule_step BEFORE INSERT ON schedule_events FOR EACH ROW EXECUTE FUNCTION schedule_guard();
CREATE TRIGGER tick_step BEFORE INSERT ON ticks FOR EACH ROW EXECUTE FUNCTION schedule_guard();
GRANT SELECT,INSERT ON schedules,schedule_events,ticks TO m2_scheduler;
GRANT SELECT ON schedules,schedule_events,ticks TO m2_planner;
GRANT SELECT,INSERT ON accepted_edges,revocations TO m2_planner;
GRANT USAGE ON SCHEMA tessora_dynamic TO m2_metering;
GRANT SELECT,INSERT ON operation_links TO m2_metering;
GRANT SELECT ON runs,revocations,accepted_edges TO m2_metering;
GRANT SELECT ON tessora_registry.records TO m2_planner;
CREATE INDEX runs_owner ON runs(tenant,ns,owner_id,id);
CREATE INDEX schedules_owner ON schedules(tenant,ns,owner_id,id);
SET LOCAL search_path=tessora_registry,tessora_m2,pg_catalog;
CREATE TABLE version_names(tenant token,ns token,kind token,name text,body digest NOT NULL,
 PRIMARY KEY(tenant,ns,kind,name),UNIQUE(tenant,ns,kind,name,body));
ALTER TABLE members ADD FOREIGN KEY(tenant,ns,kind,name,body) REFERENCES version_names(tenant,ns,kind,name,body);
CREATE TABLE triage(tenant token,ns token,candidate digest,disposition text NOT NULL CHECK(disposition IN ('DISMISSED','REVIEWED')),
 evidence digest NOT NULL,PRIMARY KEY(tenant,ns,candidate),FOREIGN KEY(tenant,ns,candidate) REFERENCES records);
GRANT SELECT,INSERT ON version_names,triage TO m2_catalog;
CREATE FUNCTION unsealed() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_registry AS $$
BEGIN
 IF EXISTS(SELECT FROM history WHERE (tenant,ns,stream)=(NEW.tenant,NEW.ns,NEW.bundle))
 THEN RAISE EXCEPTION 'sealed' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER member_guard BEFORE INSERT ON members FOR EACH ROW EXECUTE FUNCTION unsealed();
CREATE TRIGGER edge_guard BEFORE INSERT ON dependencies FOR EACH ROW EXECUTE FUNCTION unsealed();
DO $$ DECLARE t text; BEGIN
 FOREACH t IN ARRAY ARRAY['tessora_registry.version_names','tessora_registry.triage','tessora_dynamic.accepted_edges','tessora_dynamic.revocations','tessora_dynamic.operation_links','tessora_dynamic.schedules','tessora_dynamic.schedule_events','tessora_dynamic.ticks'] LOOP
 EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY',t);
 EXECUTE format('ALTER TABLE %s FORCE ROW LEVEL SECURITY',t);
 EXECUTE format('CREATE POLICY scoped ON %s USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',t);
 END LOOP;
END $$;
-- Rebuildable pending index. Only the trigger owner can modify this projection.
DO $$ DECLARE s text; r text; BEGIN
 FOREACH s IN ARRAY ARRAY['tessora_registry','tessora_dynamic'] LOOP
 r:=CASE WHEN s='tessora_registry' THEN 'm2_catalog' ELSE 'm2_planner' END;
 EXECUTE format('CREATE TABLE %I.pending(tenant token,ns token,id digest,pos bigint GENERATED ALWAYS AS IDENTITY, PRIMARY KEY(tenant,ns,id), UNIQUE(tenant,ns,pos), FOREIGN KEY(tenant,ns,id) REFERENCES %I.queue)',s,s);
 EXECUTE format('ALTER TABLE %I.pending ENABLE ROW LEVEL SECURITY',s);
 EXECUTE format('ALTER TABLE %I.pending FORCE ROW LEVEL SECURITY',s);
 EXECUTE format('CREATE POLICY scoped ON %I.pending USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',s);
 EXECUTE format('GRANT SELECT ON %I.pending TO %I',s,r);
 EXECUTE format($fn$CREATE FUNCTION %I.track_pending() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $body$
 BEGIN
 IF TG_TABLE_NAME='queue' THEN INSERT INTO %I.pending(tenant,ns,id) VALUES(NEW.tenant,NEW.ns,NEW.id);
 ELSE DELETE FROM %I.pending WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id); END IF;
 RETURN NEW; END $body$ $fn$,s,s,s);
 EXECUTE format('REVOKE ALL ON FUNCTION %I.track_pending() FROM PUBLIC',s);
 EXECUTE format('CREATE TRIGGER mark_pending AFTER INSERT ON %I.queue FOR EACH ROW EXECUTE FUNCTION %I.track_pending()',s,s);
 EXECUTE format('CREATE TRIGGER clear_pending AFTER INSERT ON %I.acks FOR EACH ROW EXECUTE FUNCTION %I.track_pending()',s,s);
 END LOOP;
END $$;
SET LOCAL search_path=tessora_m2,pg_catalog;
-- SECURITY INVOKER with column grants and role assertions in WITH CHECK.
CREATE TABLE extension_audit(tenant token,ns token,id digest,source_role name NOT NULL,login_role name NOT NULL,
 actor token NOT NULL,action token NOT NULL,outcome token NOT NULL,target digest NOT NULL,evidence digest NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,id));
ALTER TABLE extension_audit ENABLE ROW LEVEL SECURITY;
ALTER TABLE extension_audit FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON extension_audit USING(tenant=current_setting('m2.tenant',true) AND ns=current_setting('m2.ns',true))
 WITH CHECK(tenant=current_setting('m2.tenant',true) AND ns=current_setting('m2.ns',true) AND source_role=current_user AND login_role=session_user);
CREATE FUNCTION append_audit(event_id digest,actor_id token,verb token,result token,object_id digest,proof digest)
 RETURNS void LANGUAGE sql SECURITY INVOKER SET search_path=pg_catalog,tessora_m2 AS $$
 INSERT INTO extension_audit(tenant,ns,id,source_role,login_role,actor,action,outcome,target,evidence)
 VALUES(current_setting('m2.tenant'),current_setting('m2.ns'),event_id,current_user,session_user,actor_id,verb,result,object_id,proof)
 $$;
REVOKE ALL ON FUNCTION append_audit(digest,token,token,token,digest,digest) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION append_audit(digest,token,token,token,digest,digest) TO m2_catalog,m2_planner,m2_scheduler;
GRANT INSERT(tenant,ns,id,source_role,login_role,actor,action,outcome,target,evidence) ON extension_audit TO m2_catalog,m2_planner,m2_scheduler;
GRANT SELECT ON extension_audit TO m2_audit;
GRANT SELECT(tenant,ns,id,category,content) ON tessora_registry.records,tessora_dynamic.records TO m2_audit;
GRANT SELECT(tenant,ns,bundle,entry,body) ON tessora_registry.members TO m2_audit;
GRANT SELECT ON tessora_registry.dependencies TO m2_audit;
GRANT SELECT(tenant,ns,id,hash,parent,version) ON tessora_dynamic.plans TO m2_audit;
GRANT SELECT(tenant,ns,id,case_id,plan,admission,parent,root_id,delegation) ON tessora_dynamic.runs TO m2_audit;
GRANT SELECT(tenant,ns,run,parent,activation,delegation) ON tessora_dynamic.allocations TO m2_audit;
GRANT SELECT ON tessora_dynamic.operation_links TO m2_audit;
CREATE VIEW investigation WITH(security_invoker=true) AS
 SELECT r.tenant,r.ns,r.id,r.case_id,r.plan,r.admission,r.parent,r.root_id,r.delegation,o.op,o.node,o.activation
 FROM tessora_dynamic.runs r LEFT JOIN tessora_dynamic.operation_links o ON (o.tenant,o.ns,o.run)=(r.tenant,r.ns,r.id);
GRANT SELECT ON investigation TO m2_audit;
-- Restrict lineage resolution to exact metadata used at the accounting fence.
GRANT SELECT(tenant,ns,run,parent,activation,delegation,child,child_plan) ON tessora_dynamic.allocations TO m2_metering;
GRANT SELECT(tenant,ns,stream,seq,generation,state) ON tessora_dynamic.history TO m2_metering;
GRANT SELECT(tenant,ns,op,run,node,leaf,attribution,activation,ordinal) ON tessora_dynamic.operation_links TO m2_planner;
CREATE INDEX attributed_run ON tessora_dynamic.operation_links(tenant,ns,run,op);
CREATE INDEX lineage_root ON tessora_dynamic.runs(tenant,ns,root_id,id);
CREATE INDEX scope_ticks ON tessora_dynamic.ticks(tenant,ns,due,id);
CREATE INDEX extension_time ON tessora_m2.extension_audit(tenant,ns,recorded_at,id);
GRANT SELECT,INSERT ON tessora_m2.receipts TO m2_scheduler,m2_metering;
-- Scheduler and metering never receive DML rights on cases, journal or policy heads.
