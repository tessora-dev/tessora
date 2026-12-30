-- Apply after 002 in the same empty-store transaction, under the migration owner.
SET LOCAL search_path=tessora,pg_catalog;
CREATE TABLE runtime_manifests(
 tenant token,ns token,worker token,content digest,signed_doc jsonb NOT NULL,
 PRIMARY KEY(tenant,ns,worker,content),FOREIGN KEY(tenant,ns) REFERENCES scopes);
CREATE TABLE runtime_generations(
 tenant token,ns token,worker token,generation bigint CHECK(generation>0),
 manifest digest NOT NULL,desired jsonb NOT NULL,actor token NOT NULL,issued timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,worker,generation),
 FOREIGN KEY(tenant,ns,worker,manifest) REFERENCES runtime_manifests);
ALTER TABLE worker_sessions ADD UNIQUE(tenant,ns,worker,id);
ALTER TABLE attempts ADD UNIQUE(tenant,ns,task,epoch,session_id);
CREATE TABLE adapter_calls(
 tenant token,ns token,task token,epoch bigint,session_id token NOT NULL,
 invocation token NOT NULL,profile text NOT NULL CHECK(profile IN
 ('http_v1','grpc_v1','conductor_v1','temporal_workflow_v1','temporal_standalone_preview')),
 request_hash digest NOT NULL,remote_ref text,remote_run text,version bigint NOT NULL CHECK(version>0),
 phase text NOT NULL CHECK(phase IN ('RESERVED','ACTIVE','UNCERTAIN','CANCEL_PENDING','CLOSED','FENCED')),
 disposition digest,PRIMARY KEY(tenant,ns,task,epoch),UNIQUE(tenant,ns,invocation),
 FOREIGN KEY(tenant,ns,task,epoch,session_id) REFERENCES attempts(tenant,ns,task,epoch,session_id));
CREATE INDEX published_runtime ON runtime_generations(tenant,ns,worker,generation DESC);
CREATE INDEX recover_calls ON adapter_calls(tenant,ns,phase) WHERE phase NOT IN ('CLOSED','FENCED');
DO $$
DECLARE n text;
BEGIN
 FOREACH n IN ARRAY ARRAY['runtime_manifests','runtime_generations','adapter_calls'] LOOP
 EXECUTE format('ALTER TABLE tessora.%I ENABLE ROW LEVEL SECURITY',n);
 EXECUTE format('ALTER TABLE tessora.%I FORCE ROW LEVEL SECURITY',n);
 EXECUTE format('CREATE POLICY scoped ON tessora.%I USING (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true)) WITH CHECK (tenant=current_setting(''app.tenant'',true) AND ns=current_setting(''app.ns'',true))',n);
 EXECUTE format('GRANT SELECT ON tessora.%I TO tessora_kernel',n);
 END LOOP;
END $$;
GRANT SELECT,INSERT ON runtime_manifests TO tessora_controller;
GRANT INSERT ON runtime_generations,adapter_calls TO tessora_kernel;
GRANT UPDATE(phase,version,remote_ref,remote_run,disposition) ON adapter_calls TO tessora_kernel;
CREATE TABLE adapter_certifications(
 tenant token,ns token,worker token,manifest digest,revision bigint CHECK(revision>0),
 environment token NOT NULL,approved boolean NOT NULL,preview boolean NOT NULL DEFAULT false,
 evidence digest NOT NULL,approver token NOT NULL,matrix jsonb NOT NULL,issued timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,worker,manifest,environment,revision),
 FOREIGN KEY(tenant,ns,worker,manifest) REFERENCES runtime_manifests);
ALTER TABLE adapter_certifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE adapter_certifications FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON adapter_certifications USING (tenant=current_setting('app.tenant',true) AND ns=current_setting('app.ns',true)) WITH CHECK (tenant=current_setting('app.tenant',true) AND ns=current_setting('app.ns',true));
GRANT SELECT,INSERT ON adapter_certifications TO tessora_controller;
GRANT SELECT ON adapter_certifications TO tessora_kernel;
