-- Empty profile database only. Last file of the edition transaction.
SET LOCAL search_path=tessora_dynamic,tessora_m2,pg_catalog;
CREATE TABLE preparations(
 tenant token,ns token,budget token,case_id token NOT NULL,owner_id token NOT NULL,
 boundary digest NOT NULL,profile digest NOT NULL,upstream token NOT NULL,delegation digest,
 tokens bigint NOT NULL,cost bigint NOT NULL,calls bigint NOT NULL,
 proof digest NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,budget), UNIQUE(tenant,ns,case_id),
 UNIQUE(tenant,ns,budget,case_id,owner_id,boundary,profile),
 CHECK(least(tokens,cost,calls)>0));
CREATE TABLE outputs(tenant token,ns token,run token,generation bigint CHECK(generation>0),node token,
 artifact digest NOT NULL,shape digest NOT NULL,evidence digest NOT NULL,
 PRIMARY KEY(tenant,ns,run,generation,node), FOREIGN KEY(tenant,ns,run) REFERENCES runs);
DO $$ DECLARE t text; BEGIN
 FOREACH t IN ARRAY ARRAY['preparations','outputs'] LOOP
 EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY',t);
 EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY',t);
 EXECUTE format('CREATE POLICY scoped ON %I USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',t);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON preparations,outputs TO m2_planner;
GRANT SELECT ON preparations TO m2_metering;
ALTER TABLE runs ADD FOREIGN KEY(tenant,ns,budget,case_id,owner_id,boundary,profile)
 REFERENCES preparations(tenant,ns,budget,case_id,owner_id,boundary,profile);
ALTER TABLE plans ADD UNIQUE(tenant,ns,hash,owner_id);
ALTER TABLE schedules ADD FOREIGN KEY(tenant,ns,plan,owner_id) REFERENCES plans(tenant,ns,hash,owner_id), ADD CHECK(max_ticks<=1000000);
ALTER TABLE runs ADD UNIQUE(tenant,ns,id,admission), ADD UNIQUE(tenant,ns,budget);
ALTER TABLE allocations ADD FOREIGN KEY(tenant,ns,run,parent) REFERENCES runs(tenant,ns,id,admission),
 ADD UNIQUE(tenant,ns,parent,activation,delegation,child_plan);
ALTER TABLE accepted_edges ADD CHECK(ns=source_ns), ADD FOREIGN KEY(tenant,ns,parent,activation,delegation,child_plan)
 REFERENCES allocations(tenant,ns,parent,activation,delegation,child_plan);
CREATE FUNCTION check_origin() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,tessora_dynamic,tessora_m2 AS $$
DECLARE a preparations%ROWTYPE; p runs%ROWTYPE;
BEGIN
 SELECT * INTO STRICT a FROM preparations WHERE (tenant,ns,budget)=(NEW.tenant,NEW.ns,NEW.budget);
 IF a.created_at+interval '15 minutes'<=clock_timestamp() OR NEW.delegation IS DISTINCT FROM a.delegation OR
 NOT EXISTS(SELECT FROM budgets WHERE (tenant,ns,id,parent,cap_tokens,cap_cost,cap_calls,scope_kind,version)=(a.tenant,a.ns,a.budget,a.upstream,a.tokens,a.cost,a.calls,'case',1))
 THEN RAISE EXCEPTION 'invalid preparation' USING ERRCODE='23514'; END IF;
 IF NEW.parent IS NULL THEN
 IF NEW.root_gen<>1 OR NOT EXISTS(SELECT FROM budgets WHERE (tenant,ns,id,scope_kind)=(a.tenant,a.ns,a.upstream,'namespace'))
 THEN RAISE EXCEPTION 'root mismatch' USING ERRCODE='23514'; END IF;
 ELSE
 SELECT * INTO p FROM runs WHERE (tenant,ns,admission)=(NEW.tenant,NEW.ns,NEW.parent);
 IF NOT FOUND OR (p.root_id,p.root_gen,p.owner_id,p.budget)<>(NEW.root_id,NEW.root_gen,NEW.owner_id,a.upstream)
 OR NOT EXISTS(SELECT FROM allocations WHERE (tenant,ns,parent,activation,child)=(NEW.tenant,NEW.ns,NEW.parent,NEW.parent_activation,NEW.boundary))
 THEN RAISE EXCEPTION 'lineage mismatch' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER run_origin BEFORE INSERT ON runs FOR EACH ROW EXECUTE FUNCTION check_origin();
CREATE FUNCTION check_leaf() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,tessora_dynamic,tessora_m2 AS $$
BEGIN
 IF EXISTS(SELECT FROM budgets WHERE (tenant,ns,id,scope_kind)=(NEW.tenant,NEW.ns,NEW.parent,'case'))
 AND NEW.scope_kind='case' AND NOT EXISTS(
 SELECT FROM preparations a JOIN runs p ON (p.tenant,p.ns,p.budget)=(a.tenant,a.ns,a.upstream)
 JOIN allocations l ON (l.tenant,l.ns,l.parent,l.delegation,l.child)=(p.tenant,p.ns,p.admission,a.delegation,a.boundary)
 WHERE (a.tenant,a.ns,a.budget,a.upstream,a.case_id,a.profile,a.owner_id,a.tokens,a.cost,a.calls)=
 (NEW.tenant,NEW.ns,NEW.id,NEW.parent,NEW.case_id,NEW.profile,p.owner_id,NEW.cap_tokens,NEW.cap_cost,NEW.cap_calls))
 THEN RAISE EXCEPTION 'unallocated child' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funded_child BEFORE INSERT ON budgets FOR EACH ROW EXECUTE FUNCTION check_leaf();
CREATE FUNCTION require_link() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_dynamic,tessora_m2 AS $$
BEGIN
 IF EXISTS(SELECT FROM preparations WHERE (tenant,ns,budget)=(NEW.tenant,NEW.ns,NEW.budget)) AND NOT EXISTS(
 WITH RECURSIVE path(id) AS (
 SELECT leaf FROM operation_links WHERE (tenant,ns,op)=(NEW.tenant,NEW.ns,NEW.op)
 UNION SELECT b.parent FROM budgets b JOIN path ON b.id=path.id WHERE (b.tenant,b.ns)=(NEW.tenant,NEW.ns))
 SELECT FROM path WHERE id=NEW.budget)
 THEN RAISE EXCEPTION 'missing operation link' USING ERRCODE='23514'; END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER linked_post AFTER INSERT ON postings DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION require_link();
CREATE FUNCTION candidate_only() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_registry AS $$
BEGIN
 IF NOT EXISTS(SELECT FROM records WHERE (tenant,ns,id,category)=(NEW.tenant,NEW.ns,NEW.candidate,'candidate'))
 THEN RAISE EXCEPTION 'candidate required' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER candidate_guard BEFORE INSERT ON tessora_registry.triage FOR EACH ROW EXECUTE FUNCTION candidate_only();
REVOKE ALL ON FUNCTION check_origin(),check_leaf(),require_link(),candidate_only() FROM PUBLIC;
CREATE OR REPLACE FUNCTION tessora_m2. guard_budget() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE b budgets%ROWTYPE;
BEGIN
 IF TG_OP='INSERT' THEN
 IF NEW.version<>1 OR greatest(NEW.used_tokens,NEW.used_cost,NEW.used_calls,NEW.held_tokens,NEW.held_cost,NEW.held_calls)<>0
 THEN RAISE EXCEPTION 'budget origin' USING ERRCODE='23514'; END IF;
 IF NEW.parent IS NULL THEN
 IF NEW.scope_kind NOT IN ('tenant','namespace') THEN RAISE EXCEPTION 'missing envelope' USING ERRCODE='23514'; END IF;
 ELSE
 SELECT * INTO b FROM budgets WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.parent);
 IF NOT FOUND OR NEW.parent_profile<>b.profile OR NEW.period<>b.period OR NEW.valid_from<b.valid_from OR NEW.valid_to>b.valid_to
 OR (b.scope_kind,NEW.scope_kind) NOT IN (('tenant','namespace'),('namespace','case'),('case','session'),('case','case'))
 OR (b.case_id IS NOT NULL AND NEW.scope_kind<>'case' AND b.case_id IS DISTINCT FROM NEW.case_id)
 OR NEW.cap_tokens>b.cap_tokens OR NEW.cap_cost>b.cap_cost OR NEW.cap_calls>b.cap_calls
 THEN RAISE EXCEPTION 'parent ceiling or scope' USING ERRCODE='23514'; END IF;
 END IF;
 ELSIF pg_trigger_depth()<>2 OR NEW.version<>OLD.version+1 OR NEW.used_tokens<OLD.used_tokens OR NEW.used_cost<OLD.used_cost OR NEW.used_calls<OLD.used_calls
 THEN RAISE EXCEPTION 'ledger only' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE OR REPLACE FUNCTION schedule_guard() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_dynamic AS $$
DECLARE v bigint; s text; a schedules%ROWTYPE; elapsed numeric;
BEGIN
 SELECT generation,state INTO v,s FROM schedule_events WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id) ORDER BY generation DESC LIMIT 1;
 IF TG_TABLE_NAME='schedule_events' THEN
 IF NEW.generation<>coalesce(v,0)+1 OR (v IS NULL AND NEW.state<>'ACTIVE') OR s='ENDED' OR s=NEW.state OR (s='SUSPENDED' AND NEW.state='PAUSED')
 THEN RAISE EXCEPTION 'schedule transition' USING ERRCODE='23514'; END IF;
 ELSE
 SELECT * INTO STRICT a FROM schedules WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id);
 elapsed:=extract(epoch FROM NEW.due-a.starts);
 IF s IS DISTINCT FROM 'ACTIVE' OR v<>NEW.generation OR elapsed<0 OR mod(elapsed,a.period_seconds)<>0 OR NEW.due>=a.ends
 OR elapsed/a.period_seconds>=a.max_ticks OR NEW.due>statement_timestamp() OR NEW.due+a.period_seconds*interval '1 second'<=statement_timestamp() OR a.ends<=statement_timestamp()
 THEN RAISE EXCEPTION 'ineligible tick' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
