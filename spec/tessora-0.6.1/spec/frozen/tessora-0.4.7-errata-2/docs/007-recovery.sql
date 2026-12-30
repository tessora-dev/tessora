-- Empty installation only. Apply after 006, before the same COMMIT.
SET LOCAL search_path=tessora,pg_catalog;
ALTER TABLE retention_holds
 ADD COLUMN anchor_revision bigint,
 ADD CHECK ((target_type='artifact')=(anchor_revision IS NOT NULL) AND anchor_revision>0),
 ADD COLUMN case_anchor token GENERATED ALWAYS AS (CASE WHEN target_type='case' THEN target_id END) STORED,
 ADD COLUMN run_anchor token GENERATED ALWAYS AS (CASE WHEN target_type='run' THEN target_id END) STORED,
 ADD COLUMN task_anchor token GENERATED ALWAYS AS (CASE WHEN target_type='task' THEN target_id END) STORED,
 ADD COLUMN effect_anchor token GENERATED ALWAYS AS (CASE WHEN target_type='effect' THEN target_id END) STORED,
 ADD COLUMN artifact_anchor token GENERATED ALWAYS AS (CASE WHEN target_type='artifact' THEN target_id END) STORED,
 ADD FOREIGN KEY(tenant,ns,case_anchor) REFERENCES cases,
 ADD FOREIGN KEY(tenant,ns,run_anchor) REFERENCES runs,
 ADD FOREIGN KEY(tenant,ns,task_anchor) REFERENCES tasks,
 ADD FOREIGN KEY(tenant,ns,effect_anchor) REFERENCES effects(tenant,ns,id),
 ADD FOREIGN KEY(tenant,ns,artifact_anchor,anchor_revision) REFERENCES artifacts;
CREATE FUNCTION hold_classes_once() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF cardinality(NEW.classes)<>(SELECT count(DISTINCT c) FROM unnest(NEW.classes) c) THEN
 RAISE EXCEPTION 'duplicate hold class' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER unique_classes BEFORE INSERT ON retention_holds FOR EACH ROW EXECUTE FUNCTION hold_classes_once();
-- Immutable policy snapshot and durable bounded lookup reservations.
CREATE TABLE recovery_profiles(
 tenant token,ns token,run token,policy_hash digest NOT NULL,auto_confirm boolean NOT NULL,
 max_calls int NOT NULL CHECK(max_calls BETWEEN 1 AND 8),
 window_s int NOT NULL CHECK(window_s BETWEEN 1 AND 300),
 PRIMARY KEY(tenant,ns,run),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE lookup_slots(
 tenant token,ns token,effect_id token,ordinal int CHECK(ordinal BETWEEN 1 AND 8),
 run token NOT NULL,opened_at timestamptz NOT NULL,reserved_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,effect_id,ordinal),FOREIGN KEY(tenant,ns,run) REFERENCES recovery_profiles,
 FOREIGN KEY(tenant,ns,effect_id) REFERENCES effects(tenant,ns,id),CHECK(reserved_at>=opened_at));
CREATE TABLE recovery_decisions(
 tenant token,ns token,incident token,run token NOT NULL,task token NOT NULL,epoch bigint NOT NULL,
 effect_id token NOT NULL,confirmed_version bigint NOT NULL,actor token NOT NULL,
 mode text NOT NULL CHECK(mode IN ('automatic','adopt')),evidence digest NOT NULL,
 output_hash digest NOT NULL,seq bigint NOT NULL,
 PRIMARY KEY(tenant,ns,incident),UNIQUE(tenant,ns,run,seq),UNIQUE(tenant,ns,task,epoch,mode),
 CHECK((actor='system_reconciler')=(mode='automatic')),
 FOREIGN KEY(tenant,ns,incident) REFERENCES incidents,
 FOREIGN KEY(tenant,ns,run) REFERENCES recovery_profiles,
 FOREIGN KEY(tenant,ns,run,task) REFERENCES tasks(tenant,ns,run,id),
 FOREIGN KEY(tenant,ns,task,epoch) REFERENCES attempts,
 FOREIGN KEY(tenant,ns,effect_id,confirmed_version) REFERENCES confirmations,
 FOREIGN KEY(tenant,ns,effect_id,confirmed_version) REFERENCES effect_imports,
 FOREIGN KEY(tenant,ns,run,seq) REFERENCES history);
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['recovery_profiles','lookup_slots','recovery_decisions'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 EXECUTE format('GRANT SELECT ON tessora.%I TO tessora_kernel',n);
 END LOOP;
END $$;
GRANT INSERT ON recovery_profiles,recovery_decisions TO tessora_kernel;
GRANT SELECT ON recovery_profiles,lookup_slots TO tessora_reconcile;
GRANT SELECT ON recovery_profiles,lookup_slots TO tessora_effect;
GRANT INSERT ON lookup_slots TO tessora_effect;

-- Errata 1. Same seven-file empty-store profile. Check the committed ledger
-- lineage under the effect lock. The first insert follows RECONCILING in
-- the same transaction. A supplied timestamp cannot backdate a reservation.
CREATE FUNCTION guard_lookup_slot() RETURNS trigger LANGUAGE plpgsql
 SECURITY INVOKER SET search_path=pg_catalog,tessora AS $$
DECLARE
 e tessora.effects%ROWTYPE;
 p tessora.recovery_profiles%ROWTYPE;
 u timestamptz;
 n integer;
 t timestamptz;
BEGIN
 SELECT * INTO e FROM tessora.effects
 WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.effect_id) FOR UPDATE;
 IF NOT FOUND THEN RAISE EXCEPTION 'missing effect' USING ERRCODE='23503'; END IF;
 SELECT * INTO p FROM tessora.recovery_profiles
 WHERE (tenant,ns,run)=(NEW.tenant,NEW.ns,NEW.run);
 IF NOT FOUND THEN RAISE EXCEPTION 'missing profile' USING ERRCODE='23503'; END IF;
 SELECT recorded_at INTO u FROM tessora.effect_history
 WHERE (tenant,ns,effect_id,state)=(NEW.tenant,NEW.ns,NEW.effect_id,'UNKNOWN')
 ORDER BY version LIMIT 1;
 IF e.state<>'RECONCILING' OR u IS NULL OR NEW.opened_at IS DISTINCT FROM u
 OR NOT EXISTS (SELECT 1 FROM tessora.effect_history h
 WHERE (h.tenant,h.ns,h.effect_id,h.version,h.run,h.task,h.epoch,h.state)=
 (e.tenant,e.ns,e.id,e.version,NEW.run,e.task,e.epoch,'RECONCILING'))
 THEN RAISE EXCEPTION 'invalid lookup lineage' USING ERRCODE='23514'; END IF;
 SELECT coalesce(max(ordinal),0) INTO n FROM tessora.lookup_slots
 WHERE (tenant,ns,effect_id)=(NEW.tenant,NEW.ns,NEW.effect_id);
 IF NEW.ordinal BETWEEN 1 AND n THEN
 RAISE EXCEPTION 'slot already reserved' USING ERRCODE='23505'; END IF;
 IF NEW.ordinal IS NULL OR NEW.ordinal<>n+1 OR NEW.ordinal>p.max_calls THEN
 RAISE EXCEPTION 'lookup sequence or budget' USING ERRCODE='23514'; END IF;
 t:=clock_timestamp();
 IF t<u+make_interval(secs=>((1 << NEW.ordinal)-1)) OR t>=u+make_interval(secs=>p.window_s)
 THEN RAISE EXCEPTION 'outside lookup window' USING ERRCODE='23514'; END IF;
 NEW.reserved_at:=t;
 RETURN NEW;
END $$;
CREATE TRIGGER check_lookup_slot BEFORE INSERT ON lookup_slots
 FOR EACH ROW EXECUTE FUNCTION guard_lookup_slot();
