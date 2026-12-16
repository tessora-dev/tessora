BEGIN;
SET LOCAL search_path=wf,pg_catalog;
CREATE TABLE budgets(
 tenant text,ns text,id text,token_limit bigint NOT NULL,micro_limit bigint NOT NULL,
 held bigint NOT NULL DEFAULT 0,spent bigint NOT NULL DEFAULT 0,
 micro_held bigint NOT NULL DEFAULT 0,micro_spent bigint NOT NULL DEFAULT 0,
 PRIMARY KEY(tenant,ns,id),CHECK(held>=0 AND spent>=0 AND held+spent<=token_limit),
 CHECK(micro_held>=0 AND micro_spent>=0 AND micro_held+micro_spent<=micro_limit)
);
CREATE TABLE reservations(
 tenant text,ns text,budget_id text,provider_call_id text,amount bigint NOT NULL CHECK(amount>0),
 unit text NOT NULL,rate_version text NOT NULL,state text NOT NULL,
 PRIMARY KEY(tenant,ns,budget_id,provider_call_id),FOREIGN KEY(tenant,ns,budget_id) REFERENCES budgets
);
CREATE TABLE usage(
 tenant text,ns text,provider text,charge_id text,call_id text NOT NULL,quantity bigint NOT NULL CHECK(quantity>=0),
 unit text NOT NULL,rate_version text NOT NULL,cost_micro_usd bigint NOT NULL,estimated boolean NOT NULL DEFAULT false,
 PRIMARY KEY(tenant,ns,provider,charge_id), UNIQUE(tenant,ns,call_id)
);
CREATE TABLE agent_turn(
 tenant text,ns text,id text,case_id text NOT NULL,version bigint NOT NULL,session_id text NOT NULL,
 turn_index integer NOT NULL,capability text NOT NULL,manifest text NOT NULL,
 prompt_digest text NOT NULL,projection_ref text NOT NULL,projection jsonb NOT NULL,
 model text NOT NULL,prompt_revision text NOT NULL,budget_root text NOT NULL,provider_call_id text NOT NULL,
 state text NOT NULL,child_id text,response jsonb,worker text,lease text,expiry timestamptz,
 deadline timestamptz NOT NULL,assigned_buyer text,
 PRIMARY KEY(tenant,ns,id),UNIQUE(tenant,ns,session_id,turn_index),UNIQUE(tenant,ns,child_id),
 UNIQUE(tenant,ns,case_id,version,capability),UNIQUE(tenant,ns,provider_call_id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES case_record
);
CREATE TABLE agent_report(
 tenant text,ns text,turn_id text,child_id text NOT NULL,worker text NOT NULL,digest text NOT NULL,body jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,turn_id),UNIQUE(tenant,ns,child_id),
 FOREIGN KEY(tenant,ns,turn_id) REFERENCES agent_turn
);
CREATE TABLE assessment(
 tenant text,ns text,turn_id text,actor text NOT NULL,auth_ref text NOT NULL,digest text NOT NULL,notes text NOT NULL,at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,turn_id),FOREIGN KEY(tenant,ns,turn_id) REFERENCES agent_turn,
 FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['budgets','reservations','usage','agent_turn','agent_report','assessment'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $rls$;
GRANT UPDATE(held,spent,micro_held,micro_spent) ON budgets TO tessora_runtime;
GRANT UPDATE(state) ON reservations TO tessora_runtime;
GRANT UPDATE(state,worker,lease,expiry,response,child_id) ON agent_turn TO tessora_runtime;
COMMIT;
