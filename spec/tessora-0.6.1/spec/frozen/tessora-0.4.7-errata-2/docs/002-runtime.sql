-- Apply after 001 inside a migration-owner transaction. Require an empty
-- operational store or a separately verified offline conversion.
SET LOCAL search_path=tessora,pg_catalog;
LOCK TABLE runs IN ACCESS EXCLUSIVE MODE;
ALTER TABLE runs NO FORCE ROW LEVEL SECURITY;
DO $$ BEGIN
 IF EXISTS (SELECT FROM runs) THEN RAISE EXCEPTION 'nonempty store requires verified conversion'; END IF;
END $$;
ALTER TABLE runs FORCE ROW LEVEL SECURITY;
ALTER TABLE history ADD COLUMN event_id token NOT NULL, ADD UNIQUE(tenant,ns,event_id);
ALTER TABLE tasks ADD COLUMN overall_at timestamptz, ADD COLUMN priority smallint NOT NULL DEFAULT 0 CHECK(priority BETWEEN 0 AND 7);
CREATE TABLE case_events(tenant token,ns token,case_id token,seq bigint CHECK(seq>0),kind token NOT NULL,body jsonb NOT NULL,PRIMARY KEY(tenant,ns,case_id,seq),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases);
CREATE TABLE run_values(tenant token,ns token,run token,name token,version bigint NOT NULL CHECK(version>0),content digest NOT NULL,PRIMARY KEY(tenant,ns,run,name),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE deployments(tenant token,ns token,implementation digest,revision bigint CHECK(revision>0),spec jsonb NOT NULL,PRIMARY KEY(tenant,ns,implementation,revision),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE worker_sessions(tenant token,ns token,id token,worker token NOT NULL,instance token NOT NULL,registration jsonb NOT NULL,available jsonb NOT NULL,seq bigint NOT NULL CHECK(seq>=0),state text NOT NULL CHECK(state IN ('ACTIVE','DRAINING','EXPIRED','CLOSED')),expires timestamptz NOT NULL,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE UNIQUE INDEX live_worker ON worker_sessions(tenant,ns,worker) WHERE state IN ('ACTIVE','DRAINING');
CREATE TABLE dispatches(tenant token,ns token,id token,task token NOT NULL,implementation digest NOT NULL,revision bigint NOT NULL,deadline timestamptz NOT NULL,state text NOT NULL CHECK(state IN ('QUEUED','CLAIMED','CLOSED')),PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,task,id),FOREIGN KEY(tenant,ns,task) REFERENCES tasks,FOREIGN KEY(tenant,ns,implementation,revision) REFERENCES deployments);
CREATE UNIQUE INDEX active_dispatch ON dispatches(tenant,ns,task) WHERE state<>'CLOSED';
CREATE TABLE attempts(tenant token,ns token,task token,epoch bigint CHECK(epoch>0),dispatch token NOT NULL,session_id token NOT NULL,lease_until timestamptz NOT NULL,deadline timestamptz NOT NULL,progress_at timestamptz NOT NULL,grant_hash digest NOT NULL,closed_at timestamptz,PRIMARY KEY(tenant,ns,task,epoch),UNIQUE(tenant,ns,dispatch),FOREIGN KEY(tenant,ns,task,dispatch) REFERENCES dispatches(tenant,ns,task,id),FOREIGN KEY(tenant,ns,session_id) REFERENCES worker_sessions,CHECK(lease_until<=deadline));
CREATE UNIQUE INDEX live_attempt ON attempts(tenant,ns,task) WHERE closed_at IS NULL;
CREATE INDEX lease_sweep ON attempts(tenant,ns,lease_until) WHERE closed_at IS NULL;
CREATE TABLE outbox(tenant token,ns token,id token,run token NOT NULL,seq bigint NOT NULL,subject text NOT NULL,body jsonb NOT NULL,due timestamptz NOT NULL,published timestamptz,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,run,seq) REFERENCES history);
CREATE INDEX relay_due ON outbox(tenant,ns,due,id) WHERE published IS NULL;
CREATE TABLE relay_cursors(tenant token,ns token,stream token,last_key text NOT NULL,updated_at timestamptz NOT NULL,PRIMARY KEY(tenant,ns,stream),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE inbox(tenant token,ns token,producer token,message token,task token NOT NULL,epoch bigint NOT NULL,body jsonb NOT NULL,content digest NOT NULL,received timestamptz NOT NULL,status text NOT NULL CHECK(status IN ('PENDING','APPLIED','STALE','REJECTED')),PRIMARY KEY(tenant,ns,producer,message),FOREIGN KEY(tenant,ns,task,epoch) REFERENCES attempts);
CREATE UNIQUE INDEX single_proposal ON inbox(tenant,ns,task,epoch) WHERE status IN ('PENDING','APPLIED');
CREATE INDEX unapplied ON inbox(tenant,ns,received) WHERE status='PENDING';
CREATE TABLE quarantine(tenant token,ns token,id token,reason text NOT NULL,content digest NOT NULL,evidence_ref token NOT NULL,observed timestamptz NOT NULL,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE timers(tenant token,ns token,run token,owner_id token,kind token,generation bigint CHECK(generation>0),due timestamptz NOT NULL,closed_at timestamptz,PRIMARY KEY(tenant,ns,run,owner_id,kind,generation),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE INDEX timer_sweep ON timers(tenant,ns,due) WHERE closed_at IS NULL;
CREATE TABLE artifacts(tenant token,ns token,id token,revision bigint CHECK(revision>0),
 origin text NOT NULL CHECK(origin IN ('worker','input','map','evidence')),
 origin_run token NOT NULL, task token,epoch bigint, map_node token,map_generation int,
 effect_id token,effect_version bigint,
 FOREIGN KEY(tenant,ns,origin_run) REFERENCES runs,
 FOREIGN KEY(tenant,ns,origin_run,task) REFERENCES tasks(tenant,ns,run,id),
 FOREIGN KEY(tenant,ns,origin_run,effect_id,effect_version) REFERENCES effect_history(tenant,ns,run,effect_id,version),
 CHECK((task IS NOT NULL)=(origin='worker') AND (epoch IS NOT NULL)=(origin='worker')
 AND (map_node IS NOT NULL)=(origin='map') AND (map_generation IS NOT NULL)=(origin='map')
 AND (effect_id IS NOT NULL)=(origin='evidence') AND (effect_version IS NOT NULL)=(origin='evidence')),
 CHECK(map_generation>0), CHECK(origin='worker' OR state IN ('PROMOTED','QUARANTINED')),
 descriptor jsonb NOT NULL,state text NOT NULL CHECK(state IN ('STAGED','VERIFIED','PROMOTED','QUARANTINED')),PRIMARY KEY(tenant,ns,id,revision),FOREIGN KEY(tenant,ns,task,epoch) REFERENCES attempts);
CREATE TABLE read_tickets(tenant token,ns token,id token,session_id token NOT NULL,task token NOT NULL,epoch bigint NOT NULL,artifact token NOT NULL,revision bigint NOT NULL,expires timestamptz NOT NULL,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,task,epoch) REFERENCES attempts,FOREIGN KEY(tenant,ns,session_id) REFERENCES worker_sessions,FOREIGN KEY(tenant,ns,artifact,revision) REFERENCES artifacts);
CREATE TABLE map_pages(tenant token,ns token,run token,node token,generation int CHECK(generation>0),direction text CHECK(direction IN ('input','output')),first_ordinal int CHECK(first_ordinal BETWEEN 0 AND 9999),manifest jsonb NOT NULL,PRIMARY KEY(tenant,ns,run,node,generation,direction,first_ordinal),FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE TABLE map_items(tenant token,ns token,run token,node token,generation int CHECK(generation>0),item_key token,ordinal int NOT NULL CHECK(ordinal BETWEEN 0 AND 9999),input_hash digest NOT NULL,child token,output_hash digest,PRIMARY KEY(tenant,ns,run,node,generation,item_key),UNIQUE(tenant,ns,run,node,generation,ordinal),UNIQUE(tenant,ns,child),FOREIGN KEY(tenant,ns,run) REFERENCES runs,FOREIGN KEY(tenant,ns,child) REFERENCES runs);
CREATE TABLE capacity(tenant token,ns token,bucket text,dimension token,ceiling bigint NOT NULL CHECK(ceiling>=0),used bigint NOT NULL CHECK(used BETWEEN 0 AND ceiling),PRIMARY KEY(tenant,ns,bucket,dimension),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE holds(tenant token,ns token,owner_id token,kind text CHECK(kind IN ('dispatch','execution','provider')),bucket text,dimension token,amount bigint NOT NULL CHECK(amount>0),acquired timestamptz NOT NULL,released timestamptz,expires_at timestamptz,
 CHECK ((kind='provider')=(expires_at IS NOT NULL)),
 CHECK (expires_at IS NULL OR expires_at=acquired+interval '60 seconds'),
 CHECK(released IS NULL OR released>=coalesce(expires_at,acquired)),
 PRIMARY KEY(tenant,ns,owner_id,kind,bucket,dimension),FOREIGN KEY(tenant,ns,bucket,dimension) REFERENCES capacity);
CREATE INDEX due_holds ON holds(tenant,ns,acquired) WHERE released IS NULL;
CREATE TABLE scheduling(tenant token,ns token,bucket text,weight int NOT NULL CHECK(weight>0),deficit bigint NOT NULL CHECK(deficit>=0),last_round bigint NOT NULL,PRIMARY KEY(tenant,ns,bucket),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE operation_profiles(tenant token,ns token,adapter digest,spec jsonb NOT NULL,PRIMARY KEY(tenant,ns,adapter),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE INDEX proof_lookup ON effects(tenant,authority,provider_ref) WHERE provider_ref IS NOT NULL;
DO $$
DECLARE n text;
BEGIN
 FOREACH n IN ARRAY ARRAY['case_events','run_values','deployments','worker_sessions','dispatches','attempts','outbox','relay_cursors','inbox','quarantine','timers','artifacts','read_tickets','map_pages','map_items','capacity','holds','scheduling','operation_profiles'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scope ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 EXECUTE format('GRANT SELECT ON tessora.%I TO tessora_kernel',n);
 END LOOP;
END $$;
GRANT INSERT ON case_events,quarantine,read_tickets,map_pages TO tessora_kernel;
GRANT INSERT ON holds TO tessora_kernel;
GRANT UPDATE(released) ON holds TO tessora_kernel;
GRANT INSERT,UPDATE ON run_values,worker_sessions,dispatches,attempts,outbox,relay_cursors,inbox,timers,artifacts,map_items TO tessora_kernel;
GRANT UPDATE(used) ON capacity TO tessora_kernel;
GRANT UPDATE(deficit,last_round) ON scheduling TO tessora_kernel;
GRANT SELECT ON operation_profiles TO tessora_effect;
ALTER TABLE dispatches ADD COLUMN admitted_round bigint NOT NULL CHECK(admitted_round>0),
 ADD COLUMN charge int NOT NULL CHECK(charge>0), ADD COLUMN ready_at timestamptz NOT NULL,
 ADD COLUMN tenant_deficit bigint NOT NULL CHECK(tenant_deficit>=0),
 ADD COLUMN round_order bigint NOT NULL CHECK(round_order>0);
ALTER TABLE tasks ADD COLUMN first_ready timestamptz;

-- Additional NOLOGIN NOBYPASSRLS groups tessora_controller and tessora_directory.
CREATE INDEX provider_expiry ON holds(tenant,ns,expires_at) WHERE kind='provider' AND released IS NULL;
CREATE INDEX dispatch_recovery ON dispatches(tenant,ns,admitted_round DESC,round_order DESC);
CREATE TABLE execution_inputs(tenant token,ns token,kind text CHECK(kind IN ('defaults','ceiling','class')),
 content digest,document jsonb NOT NULL,PRIMARY KEY(tenant,ns,kind,content),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE scope_directory(tenant token,ns token,reader name,revision bigint CHECK(revision>0),
 enabled boolean NOT NULL,PRIMARY KEY(tenant,ns,reader,revision),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE directory_audit(tenant token,ns token,reader name,revision bigint,scan token,
 observed timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,reader,revision,scan),
 FOREIGN KEY(tenant,ns,reader,revision) REFERENCES scope_directory);
DO $$
DECLARE n text;
BEGIN
 FOREACH n IN ARRAY ARRAY['scope_directory','execution_inputs','directory_audit'] LOOP
  EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
  EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
  EXECUTE format('CREATE POLICY scoped_admin ON tessora.%I TO tessora_controller,tessora_kernel USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 END LOOP;
END $$;
CREATE POLICY assigned ON scope_directory FOR SELECT TO tessora_directory USING(reader=session_user);
CREATE POLICY log_read ON directory_audit FOR INSERT TO tessora_directory WITH CHECK(reader=session_user);
GRANT USAGE ON SCHEMA tessora TO tessora_controller,tessora_directory;
GRANT SELECT ON scope_directory TO tessora_directory;
GRANT INSERT(tenant,ns,reader,revision,scan) ON directory_audit TO tessora_directory;
GRANT SELECT,INSERT ON scopes,releases,deployments,operation_profiles,execution_inputs,scope_directory TO tessora_controller;
GRANT SELECT ON capacity,scheduling,directory_audit TO tessora_controller;
GRANT INSERT(tenant,ns,bucket,dimension,ceiling),UPDATE(ceiling) ON capacity TO tessora_controller;
ALTER TABLE capacity ALTER COLUMN used SET DEFAULT 0;
ALTER TABLE scheduling ALTER COLUMN deficit SET DEFAULT 0;
ALTER TABLE scheduling ALTER COLUMN last_round SET DEFAULT 0;
GRANT INSERT(tenant,ns,bucket,weight),UPDATE(weight) ON scheduling TO tessora_controller;
GRANT SELECT ON execution_inputs TO tessora_kernel;
CREATE FUNCTION freeze_hold() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF OLD.released IS NOT NULL OR NEW.released IS NULL THEN RAISE EXCEPTION 'hold already released' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER freeze_hold BEFORE UPDATE ON holds FOR EACH ROW EXECUTE FUNCTION freeze_hold();
REVOKE UPDATE ON artifacts FROM tessora_kernel;
GRANT UPDATE(state) ON artifacts TO tessora_kernel;
