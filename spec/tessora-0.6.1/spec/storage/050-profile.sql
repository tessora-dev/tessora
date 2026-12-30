-- Separate greenfield store. No privileges on the kernel schema.
-- Provision m2_registry, m2_case, m2_agent, m2_audit, m2_funding, m2_metering, m2_directory and m2_head as distinct
-- NOLOGIN NOBYPASSRLS groups. Caller supplies BEGIN and COMMIT.
CREATE SCHEMA tessora_m2;
SET LOCAL search_path=tessora_m2,pg_catalog;
REVOKE ALL ON SCHEMA tessora_m2 FROM PUBLIC;
GRANT USAGE ON SCHEMA tessora_m2 TO m2_registry,m2_case,m2_agent,m2_audit;
CREATE DOMAIN token AS text CHECK(VALUE ~ '^[a-z][a-z0-9_-]{0,62}$');
CREATE DOMAIN digest AS text CHECK(VALUE ~ '^sha256:[0-9a-f]{64}$');
CREATE TABLE releases(tenant token,ns token,id digest,name text NOT NULL,author token NOT NULL,publisher token NOT NULL,
 signed_lock jsonb NOT NULL,state text NOT NULL CHECK(state IN ('PUBLISHED','DEPRECATED','RETIRED','REVOKED')),
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,name),CHECK(author<>publisher));
CREATE TABLE deployments(tenant token,ns token,environment token,generation bigint CHECK(generation>0),release digest NOT NULL,
 actor token NOT NULL,action text NOT NULL CHECK(action IN ('activate','quarantine','retire')),
 PRIMARY KEY(tenant,ns,environment,generation),FOREIGN KEY(tenant,ns,release) REFERENCES releases);
CREATE TABLE policy_heads(tenant token,ns token,policy digest,version bigint CHECK(version>0),enabled boolean NOT NULL,actor token NOT NULL,reason token NOT NULL,
 PRIMARY KEY(tenant,ns,policy,version));
CREATE TABLE cases(tenant token,ns token,id token,business_key text COLLATE "C" NOT NULL CHECK(business_key ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$'),
 external_ref text CHECK(external_ref ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$'),requester token NOT NULL,release digest NOT NULL,
 revision bigint NOT NULL CHECK(revision>0),version bigint NOT NULL CHECK(version>0),state text NOT NULL CHECK(state IN
 ('OPEN','WAITING','BLOCKED','SUSPENDED','CANCEL_PENDING','CANCELLED','COMPLETED','REJECTED')),
 last_seq bigint NOT NULL CHECK(last_seq>=0),last_hash digest,body jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,business_key),FOREIGN KEY(tenant,ns,release) REFERENCES releases,
 CHECK((last_seq=0)=(last_hash IS NULL)));
CREATE TABLE journal(tenant token,ns token,case_id token,seq bigint CHECK(seq>0),kind text NOT NULL,at_time timestamptz NOT NULL,
 actor token NOT NULL,subject token NOT NULL,body jsonb NOT NULL,previous digest,hash digest NOT NULL,
 PRIMARY KEY(tenant,ns,case_id,seq),UNIQUE(tenant,ns,case_id,hash),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,
 CHECK((seq=1)=(previous IS NULL)));
CREATE TABLE tasks(tenant token,ns token,id token,case_id token NOT NULL,node token NOT NULL,revision bigint NOT NULL CHECK(revision>0),
 generation bigint NOT NULL CHECK(generation>0),version bigint NOT NULL CHECK(version>0),target digest NOT NULL,policy digest NOT NULL,
 state text NOT NULL CHECK(state IN ('OPEN','CLAIMED','APPROVED','REJECTED','RETURNED','SUPERSEDED','CANCELLED','BLOCKED')),
 seats jsonb NOT NULL,due timestamptz NOT NULL,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,
 UNIQUE(tenant,ns,case_id,node,revision,generation));
CREATE INDEX inbox_due ON tasks(tenant,ns,due,id) WHERE state IN ('OPEN','CLAIMED');
CREATE TABLE votes(tenant token,ns token,task token,seat token,actor token NOT NULL,principal token NOT NULL,
 target digest NOT NULL,receipt jsonb NOT NULL,PRIMARY KEY(tenant,ns,task,seat),UNIQUE(tenant,ns,task,actor),
 UNIQUE(tenant,ns,task,principal),FOREIGN KEY(tenant,ns,task) REFERENCES tasks);
CREATE TABLE timers(tenant token,ns token,case_id token,node token,generation bigint CHECK(generation>0),kind token,due timestamptz NOT NULL,
 fired timestamptz,PRIMARY KEY(tenant,ns,case_id,node,generation,kind),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,CHECK(fired>=due));
CREATE TABLE inputs(tenant token,ns token,case_id token NOT NULL,node token NOT NULL,generation bigint NOT NULL CHECK(generation>0),
 source token,nonce token,kind text NOT NULL CHECK(kind IN ('signal','assertion')),name token NOT NULL,correlation token NOT NULL,
 content digest NOT NULL,expires timestamptz NOT NULL,received timestamptz NOT NULL,consumed timestamptz,
 PRIMARY KEY(tenant,ns,source,nonce),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,
 CHECK(expires>received), CHECK(consumed IS NULL OR (consumed>=received AND consumed<expires)));
CREATE UNIQUE INDEX one_consumption ON inputs(tenant,ns,case_id,node,generation) WHERE consumed IS NOT NULL;
CREATE TABLE evaluations(tenant token,ns token,case_id token,node token,generation bigint CHECK(generation>0),table_hash digest NOT NULL,
 input_hash digest NOT NULL,result jsonb NOT NULL,PRIMARY KEY(tenant,ns,case_id,node,generation),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases);
CREATE TABLE case_links(tenant token,ns token,case_id token,service token NOT NULL,core_case token NOT NULL,
 create_key digest NOT NULL,receipt digest NOT NULL,PRIMARY KEY(tenant,ns,case_id),
 UNIQUE(tenant,ns,core_case),UNIQUE(tenant,ns,create_key),FOREIGN KEY(tenant,ns,case_id) REFERENCES cases);
CREATE TABLE bridges(tenant token,ns token,case_id token,node token,generation bigint CHECK(generation>0),item token,
 command_key digest NOT NULL,core_run token,request digest NOT NULL,confirmation digest,PRIMARY KEY(tenant,ns,case_id,node,generation,item),
 UNIQUE(tenant,ns,command_key),UNIQUE(tenant,ns,core_run),FOREIGN KEY(tenant,ns,case_id) REFERENCES case_links);
CREATE TABLE budgets(tenant token,ns token,id token,parent token,version bigint NOT NULL CHECK(version>0),
 cap_tokens bigint NOT NULL,cap_cost bigint NOT NULL,cap_calls bigint NOT NULL,
 held_tokens bigint NOT NULL,held_cost bigint NOT NULL,held_calls bigint NOT NULL,
 used_tokens bigint NOT NULL,used_cost bigint NOT NULL,used_calls bigint NOT NULL,
 PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,parent) REFERENCES budgets,CHECK(parent<>id),
 CHECK(least(cap_tokens,cap_cost,cap_calls)>0 AND greatest(cap_tokens,cap_cost,cap_calls)<=9007199254740991),
 CHECK(least(held_tokens,held_cost,held_calls,used_tokens,used_cost,used_calls)>=0),
 CHECK(held_tokens+used_tokens<=cap_tokens AND held_cost+used_cost<=cap_cost AND held_calls+used_calls<=cap_calls));
CREATE TABLE sessions(tenant token,ns token,id token,case_id token NOT NULL,node token NOT NULL,generation bigint NOT NULL CHECK(generation>0),
 agent digest NOT NULL,budget token NOT NULL,epoch bigint NOT NULL CHECK(epoch>0),version bigint NOT NULL CHECK(version>0),
 next_turn int NOT NULL CHECK(next_turn BETWEEN 1 AND 257),checkpoint digest,state text NOT NULL
 CHECK(state IN ('READY','RUNNING','WAITING','BLOCKED','COMPLETED','CANCELLED')),
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,case_id,node,generation),FOREIGN KEY(tenant,ns,budget) REFERENCES budgets,
 FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,CHECK((next_turn=1)=(checkpoint IS NULL)));
CREATE TABLE turns(tenant token,ns token,session_id token,ordinal int CHECK(ordinal BETWEEN 1 AND 256),
 stable_key digest NOT NULL,epoch bigint NOT NULL CHECK(epoch>0),reservation jsonb NOT NULL,
 state text NOT NULL CHECK(state IN ('HELD','SENT','UNKNOWN','OBSERVED','RELEASED')),model_receipt digest,tool_receipt digest,
 observation digest,PRIMARY KEY(tenant,ns,session_id,ordinal),UNIQUE(tenant,ns,stable_key),FOREIGN KEY(tenant,ns,session_id) REFERENCES sessions,
 CHECK((state='OBSERVED')=(observation IS NOT NULL)));
CREATE UNIQUE INDEX one_pending ON turns(tenant,ns,session_id) WHERE state IN ('HELD','SENT','UNKNOWN');
CREATE TABLE checkpoints(tenant token,ns token,session_id token,ordinal int,hash digest NOT NULL,body jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,session_id,ordinal),UNIQUE(tenant,ns,session_id,hash),FOREIGN KEY(tenant,ns,session_id,ordinal) REFERENCES turns);
CREATE TABLE receipts(tenant token,ns token,actor token,operation token,target text,key text,command digest NOT NULL,response jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,actor,operation,target,key),CHECK(key ~ '^[a-zA-Z0-9_-]{1,128}$'));
CREATE TABLE outbox(tenant token,ns token,id digest,case_id token NOT NULL,seq bigint NOT NULL,topic token NOT NULL,body jsonb NOT NULL,
 sent_at timestamptz,PRIMARY KEY(tenant,ns,id),FOREIGN KEY(tenant,ns,case_id,seq) REFERENCES journal);
CREATE TABLE audit(tenant token,ns token,id digest,at_time timestamptz NOT NULL,actor token NOT NULL,action token NOT NULL,
 target digest NOT NULL,outcome token NOT NULL,evidence digest NOT NULL,PRIMARY KEY(tenant,ns,id));
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['releases','deployments','policy_heads','cases','journal','tasks','votes','timers','inputs','evaluations','case_links','bridges','budgets','sessions','turns','checkpoints','receipts','outbox','audit'] LOOP
 EXECUTE format('ALTER TABLE tessora_m2.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora_m2.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora_m2.%I USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON releases,deployments,policy_heads TO m2_registry;
GRANT UPDATE(state) ON releases TO m2_registry;
GRANT SELECT ON releases,deployments,policy_heads TO m2_case,m2_agent;
GRANT SELECT,INSERT ON cases,tasks,votes,timers,inputs,evaluations,case_links,bridges TO m2_case;
GRANT UPDATE(version,seats,state) ON tasks TO m2_case;
GRANT UPDATE(fired) ON timers TO m2_case;
GRANT UPDATE(consumed) ON inputs TO m2_case;
GRANT UPDATE(core_run,confirmation) ON bridges TO m2_case;
GRANT SELECT ON budgets TO m2_agent;
GRANT SELECT,INSERT ON sessions,turns,checkpoints TO m2_agent;
GRANT UPDATE(epoch,version,next_turn,checkpoint,state) ON sessions TO m2_agent;
GRANT UPDATE(state,model_receipt,tool_receipt,observation,epoch) ON turns TO m2_agent;
GRANT SELECT ON cases TO m2_agent;
GRANT SELECT,INSERT ON journal,outbox TO m2_agent,m2_case;
GRANT UPDATE(sent_at) ON outbox TO m2_agent,m2_case;
GRANT SELECT,INSERT ON receipts TO m2_agent,m2_case,m2_registry;
GRANT INSERT ON audit TO m2_agent,m2_case,m2_registry;
GRANT SELECT ON audit,journal TO m2_audit;
-- v0.5.1. Add m2_funding and m2_metering NOLOGIN groups before installation.
GRANT USAGE ON SCHEMA tessora_m2 TO m2_funding,m2_metering;
ALTER TABLE budgets ADD COLUMN profile digest NOT NULL, ADD COLUMN parent_profile digest,
 ADD COLUMN scope_kind token NOT NULL CHECK(scope_kind IN ('tenant','namespace','case','session')),
 ADD COLUMN owner_id token NOT NULL, ADD COLUMN case_id token, ADD COLUMN period token NOT NULL,
 ADD COLUMN valid_from timestamptz NOT NULL, ADD COLUMN valid_to timestamptz NOT NULL,
 ADD CHECK(valid_from<valid_to AND (parent IS NULL)=(parent_profile IS NULL)),
 ADD CHECK((scope_kind IN ('case','session'))=(case_id IS NOT NULL)),
 ADD CHECK(scope_kind<>'case' OR owner_id=case_id),
 ADD FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,
 ADD UNIQUE(tenant,ns,profile,scope_kind,owner_id,period);
CREATE TABLE funding_entries(
 tenant token,ns token,budget token,ref token,actor token NOT NULL,approval digest NOT NULL,
 tokens bigint NOT NULL,cost bigint NOT NULL,calls bigint NOT NULL,
 PRIMARY KEY(tenant,ns,budget,ref),FOREIGN KEY(tenant,ns,budget) REFERENCES budgets,
 CHECK(least(tokens,cost,calls)>=0 AND greatest(tokens,cost,calls)>0));
CREATE TABLE postings(
 tenant token,ns token,budget token,op digest,phase text CHECK(phase IN ('reserve','settle','release')),
 version bigint NOT NULL CHECK(version>=2),tokens bigint NOT NULL,cost bigint NOT NULL,calls bigint NOT NULL,
 evidence digest NOT NULL,PRIMARY KEY(tenant,ns,budget,op,phase),UNIQUE(tenant,ns,budget,version),
 FOREIGN KEY(tenant,ns,budget) REFERENCES budgets,
 CHECK(least(tokens,cost,calls)>=0 AND ((phase='release' AND greatest(tokens,cost,calls)=0) OR (phase<>'release' AND calls=1))));
CREATE UNIQUE INDEX finish_once ON postings(tenant,ns,budget,op) WHERE phase<>'reserve';
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['postings','funding_entries'] LOOP
 EXECUTE format('ALTER TABLE tessora_m2.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora_m2.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora_m2.%I USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',n);
 END LOOP;
END $$;
GRANT SELECT ON budgets,postings,funding_entries TO m2_funding,m2_metering,m2_audit;
GRANT INSERT ON budgets,funding_entries TO m2_funding;
GRANT SELECT,INSERT ON receipts TO m2_funding;
GRANT INSERT ON audit TO m2_funding,m2_metering;
GRANT INSERT ON postings TO m2_metering;
GRANT UPDATE(version,held_tokens,held_cost,held_calls,used_tokens,used_cost,used_calls) ON budgets TO m2_metering;
CREATE FUNCTION guard_budget() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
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
 OR (b.scope_kind,NEW.scope_kind) NOT IN (('tenant','namespace'),('namespace','case'),('case','session'))
 OR (b.case_id IS NOT NULL AND b.case_id IS DISTINCT FROM NEW.case_id)
 OR NEW.cap_tokens>b.cap_tokens OR NEW.cap_cost>b.cap_cost OR NEW.cap_calls>b.cap_calls
 THEN RAISE EXCEPTION 'parent ceiling or scope' USING ERRCODE='23514'; END IF;
 END IF;
 ELSIF pg_trigger_depth()<>2 OR NEW.version<>OLD.version+1 OR NEW.used_tokens<OLD.used_tokens OR NEW.used_cost<OLD.used_cost OR NEW.used_calls<OLD.used_calls
 THEN RAISE EXCEPTION 'ledger only' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER budget_check BEFORE INSERT OR UPDATE ON budgets FOR EACH ROW EXECUTE FUNCTION guard_budget();
CREATE FUNCTION apply_post() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE b budgets%ROWTYPE; r postings%ROWTYPE; dt bigint; dc bigint; dn bigint; u bigint:=0; c bigint:=0; a bigint:=0;
BEGIN
 SELECT * INTO STRICT b FROM budgets WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.budget) FOR UPDATE;
 IF NEW.version<>b.version+1 THEN RAISE EXCEPTION 'stale meter' USING ERRCODE='23514'; END IF;
 IF NEW.phase='reserve' THEN
 IF NOT (clock_timestamp()>=b.valid_from AND clock_timestamp()<b.valid_to) THEN RAISE EXCEPTION 'closed period' USING ERRCODE='23514'; END IF;
 IF b.scope_kind IN ('tenant','namespace') AND EXISTS(SELECT FROM funding_entries WHERE (tenant,ns,budget)=(NEW.tenant,NEW.ns,NEW.budget)
 HAVING coalesce(sum(tokens),0)<b.used_tokens+b.held_tokens+NEW.tokens OR coalesce(sum(cost),0)<b.used_cost+b.held_cost+NEW.cost OR coalesce(sum(calls),0)<b.used_calls+b.held_calls+NEW.calls)
 THEN RAISE EXCEPTION 'insufficient funds' USING ERRCODE='23514'; END IF;
 dt:=NEW.tokens;dc:=NEW.cost;dn:=NEW.calls;
 ELSE
 SELECT * INTO r FROM postings WHERE (tenant,ns,budget,op,phase)=(NEW.tenant,NEW.ns,NEW.budget,NEW.op,'reserve');
 IF NOT FOUND OR NEW.tokens>r.tokens OR NEW.cost>r.cost THEN RAISE EXCEPTION 'invalid disposition' USING ERRCODE='23514'; END IF;
 dt:=-r.tokens;dc:=-r.cost;dn:=-r.calls;u:=NEW.tokens;c:=NEW.cost;a:=NEW.calls;
 END IF;
 UPDATE budgets SET version=NEW.version,held_tokens=held_tokens+dt,held_cost=held_cost+dc,held_calls=held_calls+dn,
 used_tokens=used_tokens+u,used_cost=used_cost+c,used_calls=used_calls+a WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.budget);
 RETURN NEW;
END $$;
CREATE TRIGGER project_post AFTER INSERT ON postings FOR EACH ROW EXECUTE FUNCTION apply_post();
ALTER TABLE receipts ADD CHECK(length(target)>0);
ALTER TABLE journal ADD COLUMN writer text NOT NULL DEFAULT current_user;
GRANT UPDATE(revision,version,state,body) ON cases TO m2_case;
-- Dedicated non-login journal guard owns only head update rights.
GRANT USAGE ON SCHEMA tessora_m2 TO m2_head;
GRANT SELECT,UPDATE(last_seq,last_hash) ON cases TO m2_head;
CREATE FUNCTION check_writer() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
BEGIN
 IF NOT isfinite(NEW.at_time) OR abs(extract(epoch FROM clock_timestamp()-NEW.at_time))>5 OR EXISTS
 (SELECT FROM journal WHERE (tenant,ns,case_id,seq)=(NEW.tenant,NEW.ns,NEW.case_id,NEW.seq-1) AND at_time>NEW.at_time)
 THEN RAISE EXCEPTION 'journal clock' USING ERRCODE='23514'; END IF;
 NEW.writer:=current_user;
 IF (current_user='m2_agent' AND NEW.kind NOT IN ('ManualReserved','ManualUnknown','ManualSettled','SessionOpened','TurnReserved','ModelRecorded','ToolObserved','TurnCommitted','UsageUnknown','UsageSettled','EpochFenced','SessionCompleted','SessionBlocked','SessionCancelled','PolicyDenied','CancelPending'))
 OR (current_user='m2_case' AND NEW.kind NOT IN ('SessionRequested','ResultDiscarded','UsageReviewOpened','UsageReviewApproved','ReviewClosed','BudgetOpened','BudgetSettled','FundingRecorded','CaseStarted','CaseCompleted','AgentResult','TaskOpened','TaskClaimed','TaskDelegated','TaskReassigned','TaskEscalated','ReminderSent','VoteRecorded','TaskApproved','TaskRejected','QuorumOpened','SignalBuffered','SignalConsumed','AssertionConsumed','DecisionEvaluated','RouteSelected','TimerFired','MergeCommitted','AssessmentRecorded','BidRecorded','BidsFrozen','CaseBlocked','CaseClosed','ComparisonRecorded','DeliveryRecorded','HumanApproved','MatchAccepted','MatchDisputed','OrderConfirmed','RequestSubmitted','ReviewRecorded','RevisionOpened','RevisionReturned','SettlementConfirmed','SettlementUnknown','SourcingOpened'))
 OR current_user NOT IN ('m2_case','m2_agent') THEN RAISE EXCEPTION 'event writer denied' USING ERRCODE='42501'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER writer_check BEFORE INSERT ON journal FOR EACH ROW EXECUTE FUNCTION check_writer();
CREATE FUNCTION journal_head() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,tessora_m2 AS $$
BEGIN
 UPDATE cases SET last_seq=NEW.seq,last_hash=NEW.hash WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.case_id)
 AND last_seq+1=NEW.seq AND last_hash IS NOT DISTINCT FROM NEW.previous;
 IF NOT FOUND THEN RAISE EXCEPTION 'journal predecessor' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
GRANT CREATE ON SCHEMA tessora_m2 TO m2_head;
REVOKE ALL ON FUNCTION journal_head() FROM PUBLIC;
CREATE TRIGGER advance_journal AFTER INSERT ON journal FOR EACH ROW EXECUTE FUNCTION journal_head();
ALTER FUNCTION journal_head() OWNER TO m2_head;
REVOKE CREATE ON SCHEMA tessora_m2 FROM m2_head;
CREATE FUNCTION guard_funding() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE b budgets%ROWTYPE;
BEGIN
 PERFORM pg_advisory_xact_lock(hashtextextended(concat_ws('/',NEW.tenant,NEW.ns,NEW.budget),3));
 SELECT * INTO STRICT b FROM budgets WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.budget);
 IF b.scope_kind NOT IN ('tenant','namespace') OR clock_timestamp()>=b.valid_to OR
 EXISTS(SELECT FROM funding_entries WHERE (tenant,ns,budget)=(NEW.tenant,NEW.ns,NEW.budget)
 HAVING coalesce(sum(tokens),0)+NEW.tokens>b.cap_tokens OR coalesce(sum(cost),0)+NEW.cost>b.cap_cost OR coalesce(sum(calls),0)+NEW.calls>b.cap_calls)
 THEN RAISE EXCEPTION 'invalid funding' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER funding_check BEFORE INSERT ON funding_entries FOR EACH ROW EXECUTE FUNCTION guard_funding();
CREATE FUNCTION guard_m2() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE bad boolean:=false; last_v bigint; s sessions%ROWTYPE;
BEGIN
 CASE TG_TABLE_NAME
 WHEN 'releases' THEN
 IF TG_OP='INSERT' THEN bad:=NEW.state<>'PUBLISHED';
 ELSE bad:=(OLD.state,NEW.state) NOT IN (('PUBLISHED','DEPRECATED'),('PUBLISHED','REVOKED'),('DEPRECATED','RETIRED'),('DEPRECATED','REVOKED')); END IF;
 WHEN 'deployments' THEN
 PERFORM pg_advisory_xact_lock(hashtextextended(concat_ws('/',NEW.tenant,NEW.ns,NEW.environment),1));
 SELECT coalesce(max(generation),0) INTO last_v FROM deployments WHERE (tenant,ns,environment)=(NEW.tenant,NEW.ns,NEW.environment);
 bad:=NEW.generation<>last_v+1;
 WHEN 'policy_heads' THEN
 PERFORM pg_advisory_xact_lock(hashtextextended(concat_ws('/',NEW.tenant,NEW.ns,NEW.policy),2));
 SELECT coalesce(max(version),0) INTO last_v FROM policy_heads WHERE (tenant,ns,policy)=(NEW.tenant,NEW.ns,NEW.policy);
 bad:=NEW.version<>last_v+1;
 WHEN 'cases' THEN
 IF TG_OP='INSERT' THEN bad:=NEW.version<>1 OR NEW.revision<>1 OR NEW.last_seq<>0 OR NEW.state<>'OPEN';
 ELSIF current_user='m2_head' THEN bad:=NEW.last_seq<>OLD.last_seq+1;
 ELSE bad:=OLD.state IN ('CANCELLED','COMPLETED','REJECTED') OR NEW.version<>OLD.version+1 OR NEW.revision NOT IN (OLD.revision,OLD.revision+1)
 OR (NEW.state<>OLD.state AND NOT (
 (OLD.state IN ('OPEN','WAITING') AND NEW.state IN ('OPEN','WAITING','SUSPENDED','BLOCKED','REJECTED','CANCEL_PENDING'))
 OR (OLD.state='OPEN' AND NEW.state='COMPLETED')
 OR (OLD.state IN ('SUSPENDED','BLOCKED') AND NEW.state IN ('OPEN','WAITING','BLOCKED','CANCEL_PENDING'))
 OR (OLD.state='CANCEL_PENDING' AND NEW.state='CANCELLED'))); END IF;
 WHEN 'tasks' THEN
 IF TG_OP='INSERT' THEN bad:=NEW.version<>1 OR NEW.state<>'OPEN';
 ELSE bad:=OLD.state IN ('APPROVED','REJECTED','RETURNED','CANCELLED','SUPERSEDED') OR NEW.version<>OLD.version+1
 OR (NEW.state IN ('APPROVED','REJECTED','RETURNED') AND OLD.state<>'CLAIMED'); END IF;
 WHEN 'votes' THEN
 PERFORM FROM tasks WHERE (tenant,ns,id,target)=(NEW.tenant,NEW.ns,NEW.task,NEW.target) AND state='CLAIMED' FOR UPDATE;
 bad:=NOT FOUND OR EXISTS(SELECT FROM votes WHERE (tenant,ns,task)=(NEW.tenant,NEW.ns,NEW.task)
 AND (actor IN (NEW.actor,NEW.principal) OR principal IN (NEW.actor,NEW.principal)));
 WHEN 'timers' THEN bad:=CASE WHEN TG_OP='INSERT' THEN NEW.fired IS NOT NULL ELSE OLD.fired IS NOT NULL OR NEW.fired IS NULL END;
 WHEN 'inputs' THEN bad:=CASE WHEN TG_OP='INSERT' THEN NEW.consumed IS NOT NULL ELSE OLD.consumed IS NOT NULL OR NEW.consumed IS NULL END;
 WHEN 'bridges' THEN
 IF TG_OP='INSERT' THEN bad:=NEW.core_run IS NOT NULL OR NEW.confirmation IS NOT NULL;
 ELSE bad:=(OLD.core_run IS NOT NULL AND OLD.core_run IS DISTINCT FROM NEW.core_run) OR OLD.confirmation IS NOT NULL OR NEW.core_run IS NULL; END IF;
 WHEN 'outbox' THEN bad:=CASE WHEN TG_OP='INSERT' THEN NEW.sent_at IS NOT NULL ELSE OLD.sent_at IS NOT NULL OR NEW.sent_at IS NULL END;
 WHEN 'sessions' THEN
 IF TG_OP='INSERT' THEN bad:=NEW.epoch<>1 OR NEW.version<>1 OR NEW.next_turn<>1 OR NEW.state<>'READY'
 OR NOT EXISTS(SELECT FROM budgets WHERE (tenant,ns,id,case_id)=(NEW.tenant,NEW.ns,NEW.budget,NEW.case_id) AND
 (scope_kind='case' OR (scope_kind='session' AND owner_id=NEW.id)));
 ELSE bad:=OLD.state IN ('COMPLETED','CANCELLED') OR NEW.epoch NOT IN (OLD.epoch,OLD.epoch+1) OR NEW.version<>OLD.version+1
 OR NEW.next_turn NOT IN (OLD.next_turn,OLD.next_turn+1)
 OR (NEW.next_turn=OLD.next_turn AND NEW.checkpoint IS DISTINCT FROM OLD.checkpoint)
 OR (NEW.next_turn>OLD.next_turn AND NOT EXISTS(SELECT FROM checkpoints WHERE (tenant,ns,session_id,ordinal,hash)=(NEW.tenant,NEW.ns,NEW.id,OLD.next_turn,NEW.checkpoint))); END IF;
 WHEN 'turns' THEN
 SELECT * INTO STRICT s FROM sessions WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.session_id) FOR UPDATE;
 bad:=s.next_turn<>NEW.ordinal OR NEW.epoch<>s.epoch OR s.state IN ('COMPLETED','CANCELLED');
 IF TG_OP='INSERT' THEN bad:=bad OR NEW.state<>'HELD' OR s.state<>'READY' OR NEW.model_receipt IS NOT NULL OR NEW.tool_receipt IS NOT NULL;
 ELSE bad:=bad OR OLD.epoch>NEW.epoch OR OLD.state IN ('OBSERVED','RELEASED')
 OR (OLD.model_receipt IS NOT NULL AND OLD.model_receipt IS DISTINCT FROM NEW.model_receipt)
 OR (OLD.tool_receipt IS NOT NULL AND OLD.tool_receipt IS DISTINCT FROM NEW.tool_receipt)
 OR (OLD.state,NEW.state) NOT IN (('HELD','SENT'),('HELD','RELEASED'),('SENT','SENT'),('SENT','UNKNOWN'),('SENT','OBSERVED'),('UNKNOWN','OBSERVED'),('UNKNOWN','RELEASED')); END IF;
 WHEN 'checkpoints' THEN
 bad:=NOT EXISTS(SELECT FROM turns t JOIN sessions s1 ON (t.tenant,t.ns,t.session_id)=(s1.tenant,s1.ns,s1.id)
 WHERE (t.tenant,t.ns,t.session_id,t.ordinal)=(NEW.tenant,NEW.ns,NEW.session_id,NEW.ordinal)
 AND t.state='OBSERVED' AND t.epoch=s1.epoch AND s1.next_turn=t.ordinal AND t.observation=NEW.body->>'observation'
 AND (NEW.body->>'previous') IS NOT DISTINCT FROM s1.checkpoint::text AND (NEW.body->>'through')::int=NEW.ordinal AND (NEW.body->>'next')::int=NEW.ordinal+1);
 END CASE;
 IF bad IS DISTINCT FROM false THEN RAISE EXCEPTION 'illegal % transition',TG_TABLE_NAME USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['releases','deployments','policy_heads','cases','tasks','votes','inputs','timers','bridges','sessions','turns','checkpoints','outbox'] LOOP
 EXECUTE format('CREATE TRIGGER guard_change BEFORE INSERT OR UPDATE ON tessora_m2.%I FOR EACH ROW EXECUTE FUNCTION guard_m2()',n);
 END LOOP;
END $$;
-- Coherent ancestor posting set. Recheck every leg before commit.
CREATE FUNCTION complete_path() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE parent_id token;
BEGIN
 SELECT parent INTO STRICT parent_id FROM budgets WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.budget);
 IF parent_id IS NOT NULL AND NOT EXISTS(SELECT FROM postings p
 WHERE (p.tenant,p.ns,p.budget,p.op,p.phase,p.tokens,p.cost,p.calls,p.evidence)=
 (NEW.tenant,NEW.ns,parent_id,NEW.op,NEW.phase,NEW.tokens,NEW.cost,NEW.calls,NEW.evidence))
 THEN RAISE EXCEPTION 'missing matching ancestor posting' USING ERRCODE='23514'; END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER ancestor_post AFTER INSERT ON postings DEFERRABLE INITIALLY DEFERRED
 FOR EACH ROW EXECUTE FUNCTION complete_path();
CREATE TABLE privacy_holds(
 tenant token,ns token,id token,case_id token NOT NULL,classes text[] NOT NULL,evidence digest NOT NULL,
 placed timestamptz NOT NULL,released timestamptz,PRIMARY KEY(tenant,ns,id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES cases,CHECK(released>=placed),
 CHECK(cardinality(classes)>0 AND array_position(classes,NULL) IS NULL AND classes <@ ARRAY['identity','artifact','usage','audit']));
ALTER TABLE privacy_holds ENABLE ROW LEVEL SECURITY;
ALTER TABLE privacy_holds FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON privacy_holds USING (tenant=current_setting('m2.tenant',true) AND ns=current_setting('m2.ns',true))
 WITH CHECK (tenant=current_setting('m2.tenant',true) AND ns=current_setting('m2.ns',true));
GRANT SELECT,INSERT,UPDATE(released) ON privacy_holds TO m2_registry;
GRANT SELECT ON privacy_holds TO m2_audit;
CREATE FUNCTION hold_once() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 IF (TG_OP='INSERT' AND NEW.released IS NOT NULL) OR (TG_OP='UPDATE' AND (OLD.released IS NOT NULL OR NEW.released IS NULL OR NEW.released>clock_timestamp()))
 THEN RAISE EXCEPTION 'hold transition' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER release_once BEFORE INSERT OR UPDATE ON privacy_holds FOR EACH ROW EXECUTE FUNCTION hold_once();

-- 0.5.2. Scope routing metadata is deliberately separate from scoped payloads.
GRANT USAGE ON SCHEMA tessora_m2 TO m2_directory;
CREATE TABLE scope_directory(tenant token,ns token,generation bigint CHECK(generation>0),
 state text NOT NULL CHECK(state IN ('ACTIVE','DRAINING','DISABLED')),shard int NOT NULL CHECK(shard BETWEEN 0 AND 255),
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(tenant,ns,generation));
ALTER TABLE scope_directory ENABLE ROW LEVEL SECURITY;
ALTER TABLE scope_directory FORCE ROW LEVEL SECURITY;
CREATE POLICY enumerate ON scope_directory FOR SELECT TO m2_directory USING(true);
CREATE POLICY own_scope ON scope_directory USING(tenant=current_setting('m2.tenant',true) AND ns=current_setting('m2.ns',true))
 WITH CHECK(tenant=current_setting('m2.tenant',true) AND ns=current_setting('m2.ns',true));
GRANT SELECT ON scope_directory TO m2_directory,m2_case,m2_agent,m2_funding,m2_metering,m2_registry,m2_audit;
GRANT INSERT ON scope_directory TO m2_registry;
CREATE VIEW scope_heads WITH(security_invoker=true) AS
 SELECT DISTINCT ON(tenant,ns) tenant,ns,generation,state,shard,changed_at FROM scope_directory ORDER BY tenant,ns,generation DESC;
GRANT SELECT ON scope_heads TO m2_directory,m2_case,m2_agent,m2_registry,m2_funding,m2_metering,m2_audit;
CREATE INDEX outbox_pending ON outbox(tenant,ns,case_id,seq,id) WHERE sent_at IS NULL;
CREATE INDEX timers_due ON timers(tenant,ns,due,case_id,node,generation) WHERE fired IS NULL;
CREATE INDEX case_states ON cases(tenant,ns,state,id);
CREATE INDEX case_releases ON cases(tenant,ns,release,id);
CREATE INDEX task_states ON tasks(tenant,ns,state,due,id);
CREATE INDEX task_order ON tasks(tenant,ns,due,id);
CREATE INDEX audit_order ON audit(tenant,ns,at_time,id);
CREATE TABLE watermarks(tenant token,ns token,case_id token,applied bigint CHECK(applied>0),
 PRIMARY KEY(tenant,ns,case_id,applied),FOREIGN KEY(tenant,ns,case_id,applied) REFERENCES journal);
CREATE TABLE delegations(tenant token,ns token,task token,seat token,version bigint CHECK(version>0),
 principal token NOT NULL,delegate token NOT NULL,valid_from timestamptz NOT NULL,valid_to timestamptz NOT NULL,evidence digest NOT NULL,
 CHECK(principal<>delegate AND valid_to>valid_from),PRIMARY KEY(tenant,ns,task,seat,version),FOREIGN KEY(tenant,ns,task) REFERENCES tasks);
CREATE TABLE budget_liabilities(tenant token,ns token,id digest,budget token NOT NULL,op digest NOT NULL,phase text NOT NULL DEFAULT 'reserve' CHECK(phase='reserve'),
 route token NOT NULL,actual_cost bigint NOT NULL,actual_tokens bigint NOT NULL,held_cost bigint NOT NULL,held_tokens bigint NOT NULL,
 evidence digest NOT NULL,reported_by token NOT NULL,PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,op),
 FOREIGN KEY(tenant,ns,budget,op,phase) REFERENCES postings,
 CHECK(least(actual_cost,actual_tokens,held_cost,held_tokens)>=0 AND (actual_cost>held_cost OR actual_tokens>held_tokens)));
CREATE TABLE liability_events(tenant token,ns token,id digest,version bigint CHECK(version>0),
 state text NOT NULL CHECK(state IN ('QUARANTINED','UNDER_REVIEW','DISPUTED','ACCEPTED','SETTLED')),
 actor token NOT NULL,evidence digest NOT NULL,at_time timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,id,version),FOREIGN KEY(tenant,ns,id) REFERENCES budget_liabilities);
CREATE INDEX route_check ON budget_liabilities(tenant,ns,route,id);
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['watermarks','delegations','budget_liabilities','liability_events'] LOOP
 EXECUTE format('ALTER TABLE tessora_m2.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora_m2.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora_m2.%I USING (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true)) WITH CHECK (tenant=current_setting(''m2.tenant'',true) AND ns=current_setting(''m2.ns'',true))',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON watermarks,delegations TO m2_case;
GRANT SELECT,INSERT ON budget_liabilities,liability_events,receipts TO m2_metering;
GRANT SELECT ON budget_liabilities,liability_events TO m2_audit;
GRANT SELECT ON policy_heads,deployments,releases TO m2_metering;
CREATE FUNCTION operational_guard() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE v bigint; prior text; bad boolean; who token;
BEGIN
 CASE TG_TABLE_NAME
 WHEN 'scope_directory' THEN
 IF (NEW.tenant,NEW.ns) IS DISTINCT FROM (current_setting('m2.tenant',true),current_setting('m2.ns',true)) THEN RAISE EXCEPTION 'scope' USING ERRCODE='42501'; END IF;
 SELECT generation,state INTO v,prior FROM scope_heads WHERE (tenant,ns)=(NEW.tenant,NEW.ns);
 bad:=NEW.generation<>coalesce(v,0)+1 OR NOT CASE coalesce(prior,'INIT')
 WHEN 'INIT' THEN NEW.state='ACTIVE' WHEN 'ACTIVE' THEN NEW.state IN ('ACTIVE','DRAINING')
 WHEN 'DRAINING' THEN NEW.state IN ('ACTIVE','DISABLED','DRAINING') ELSE NEW.state='ACTIVE' END;
 WHEN 'watermarks' THEN
 SELECT max(applied) INTO v FROM watermarks WHERE (tenant,ns,case_id)=(NEW.tenant,NEW.ns,NEW.case_id);
 bad:=NEW.applied<>coalesce(v,0)+1;
 WHEN 'delegations' THEN
 SELECT version,state INTO v,prior FROM tasks WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.task) FOR UPDATE;
 bad:=v IS NULL OR v<>NEW.version OR prior NOT IN ('OPEN','CLAIMED');
 WHEN 'budget_liabilities' THEN
 SELECT NOT EXISTS(SELECT FROM postings WHERE (tenant,ns,budget,op,phase,cost,tokens)=(NEW.tenant,NEW.ns,NEW.budget,NEW.op,'reserve',NEW.held_cost,NEW.held_tokens))
 OR EXISTS(SELECT FROM postings WHERE (tenant,ns,budget,op)=(NEW.tenant,NEW.ns,NEW.budget,NEW.op) AND phase<>'reserve') INTO bad;
 WHEN 'liability_events' THEN
 SELECT reported_by INTO who FROM budget_liabilities WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id);
 SELECT version,state INTO v,prior FROM liability_events WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.id) ORDER BY version DESC LIMIT 1;
 bad:=NEW.version<>coalesce(v,0)+1 OR NOT CASE coalesce(prior,'INIT')
 WHEN 'INIT' THEN NEW.state='QUARANTINED' WHEN 'QUARANTINED' THEN NEW.state='UNDER_REVIEW'
 WHEN 'UNDER_REVIEW' THEN NEW.state IN ('DISPUTED','ACCEPTED') AND NEW.actor<>who
 WHEN 'DISPUTED' THEN NEW.state='UNDER_REVIEW' WHEN 'ACCEPTED' THEN NEW.state='SETTLED' AND NEW.actor<>who ELSE false END;
 IF NEW.state='SETTLED' AND NOT EXISTS(SELECT FROM budget_liabilities l JOIN postings p USING(tenant,ns,budget,op)
 WHERE (l.tenant,l.ns,l.id)=(NEW.tenant,NEW.ns,NEW.id) AND p.phase='settle') THEN bad:=true; END IF;
 END CASE;
 IF bad IS DISTINCT FROM false THEN RAISE EXCEPTION 'operational invariant' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['scope_directory','watermarks','delegations','budget_liabilities','liability_events'] LOOP
 EXECUTE format('CREATE TRIGGER enforce_operation BEFORE INSERT ON tessora_m2.%I FOR EACH ROW EXECUTE FUNCTION tessora_m2.operational_guard()',n);
 END LOOP;
END $$;
CREATE FUNCTION liability_fence() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora_m2 AS $$
DECLARE l budget_liabilities%ROWTYPE; stage text;
BEGIN
 SELECT * INTO l FROM budget_liabilities WHERE (tenant,ns,op)=(NEW.tenant,NEW.ns,NEW.op);
 IF FOUND THEN
 SELECT state INTO stage FROM liability_events WHERE (tenant,ns,id)=(l.tenant,l.ns,l.id) ORDER BY version DESC LIMIT 1;
 IF stage IS DISTINCT FROM 'ACCEPTED' OR NEW.phase<>'settle' OR NEW.cost<>least(l.actual_cost,l.held_cost)
 OR NEW.tokens<>least(l.actual_tokens,l.held_tokens) THEN RAISE EXCEPTION 'unresolved liability' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER enforce_liability BEFORE INSERT ON postings FOR EACH ROW EXECUTE FUNCTION liability_fence();
