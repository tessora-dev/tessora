-- Optional, same owner and transaction as empty-store 001 through 007.
SET LOCAL search_path=tessora,pg_catalog;
CREATE TABLE bridge_cases(
 tenant token,ns token,service token,source_case token,core_case token NOT NULL,
 origin_hash digest NOT NULL,PRIMARY KEY(tenant,ns,service,source_case),
 UNIQUE(tenant,ns,core_case),UNIQUE(tenant,ns,service,source_case,core_case),
 FOREIGN KEY(tenant,ns,core_case) REFERENCES cases);
CREATE TABLE bridge_runs(
 tenant token,ns token,service token,source_case token,node token,generation bigint CHECK(generation>0),item token,
 core_case token NOT NULL,run token NOT NULL,origin_hash digest NOT NULL,release digest NOT NULL,input_hash digest NOT NULL,
 PRIMARY KEY(tenant,ns,service,source_case,node,generation,item),UNIQUE(tenant,ns,run),
 FOREIGN KEY(tenant,ns,service,source_case,core_case) REFERENCES bridge_cases(tenant,ns,service,source_case,core_case),
 FOREIGN KEY(tenant,ns,run) REFERENCES runs);
CREATE FUNCTION verify_bridge_run() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog,tessora AS $$
BEGIN
 IF NOT EXISTS(SELECT FROM tessora.runs WHERE (tenant,ns,id,case_id,release)=(NEW.tenant,NEW.ns,NEW.run,NEW.core_case,NEW.release))
 THEN RAISE EXCEPTION 'run binding' USING ERRCODE='23514'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER verify_bridge_run BEFORE INSERT ON bridge_runs FOR EACH ROW EXECUTE FUNCTION verify_bridge_run();
CREATE TABLE bridge_commands(
 tenant token,ns token,service token,key_hash digest,operation token NOT NULL CHECK(operation IN ('create','start','suspend','resume','cancel')),
 source_case token NOT NULL,origin_hash digest NOT NULL,request_hash digest NOT NULL,result jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,service,key_hash),FOREIGN KEY(tenant,ns,service,source_case) REFERENCES bridge_cases);
CREATE TABLE bridge_nonces(
 tenant token,ns token,issuer token,nonce token,proof_hash digest NOT NULL,key_hash digest NOT NULL,expires timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,issuer,nonce),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE bridge_audit(
 tenant token,ns token,audit_id digest,service token NOT NULL,at_time timestamptz NOT NULL,operation token NOT NULL,
 key_hash digest NOT NULL,origin_hash digest NOT NULL,proof_hash digest NOT NULL,outcome token NOT NULL,
 PRIMARY KEY(tenant,ns,audit_id),FOREIGN KEY(tenant,ns) REFERENCES scopes);
DO $$ DECLARE n text; BEGIN
 FOREACH n IN ARRAY ARRAY['bridge_cases','bridge_runs','bridge_commands','bridge_nonces','bridge_audit'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 EXECUTE format('GRANT SELECT,INSERT ON tessora.%I TO tessora_kernel',n);
 END LOOP;
END $$;
