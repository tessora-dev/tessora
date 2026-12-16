BEGIN;
SET LOCAL search_path=wf,pg_catalog;
CREATE TABLE human_task (
 tenant text, ns text, id text, run_id text NOT NULL, visit_id text NOT NULL,
 assignee text, candidate_group text, assignment_reason text NOT NULL,
 revision bigint NOT NULL CHECK(revision>0), digest text NOT NULL, due_at timestamptz NOT NULL,
 status text NOT NULL CHECK(status IN ('PENDING','CLAIMED','DECIDED','INCIDENT')),
 evidence jsonb NOT NULL, source_revision bigint NOT NULL CHECK(source_revision>0),
 PRIMARY KEY(tenant,ns,id), UNIQUE(tenant,ns,run_id,visit_id),
 FOREIGN KEY(tenant,ns,assignee) REFERENCES member
);
CREATE INDEX human_inbox ON human_task(tenant,ns,assignee,status);
CREATE TABLE decision (
 tenant text, ns text, id text, task_id text NOT NULL, revision bigint NOT NULL CHECK(revision>0),
 actor text NOT NULL, represented text NOT NULL, delegation_id text, digest text NOT NULL,
 action text NOT NULL, policy_revision bigint NOT NULL, mandate_id text, reason text NOT NULL,
 at timestamptz NOT NULL, auth_ref text NOT NULL, fields jsonb NOT NULL,
 mandate_revision bigint, delegation_revision bigint,
 PRIMARY KEY(tenant,ns,id), UNIQUE(tenant,ns,task_id,revision),
 FOREIGN KEY(tenant,ns,task_id) REFERENCES human_task,
 FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session,
 CHECK((actor=represented)=(delegation_id IS NULL))
);
CREATE TABLE action_session (
 tenant text, ns text, id text, auth_ref text NOT NULL, task_id text NOT NULL,
 revision bigint NOT NULL, action text NOT NULL, digest text NOT NULL, expires_at timestamptz NOT NULL, policy_digest text NOT NULL,
 PRIMARY KEY(tenant,ns,id), FOREIGN KEY(tenant,ns,task_id) REFERENCES human_task,
 FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session
);
CREATE TABLE invitation (
 tenant text, ns text, rfq text, actor text, vendor text NOT NULL, closes_at timestamptz NOT NULL,
 revision bigint NOT NULL CHECK(revision>0), lock_marker boolean,
 PRIMARY KEY(tenant,ns,rfq,actor), UNIQUE(tenant,ns,rfq,vendor),
 FOREIGN KEY(tenant,ns,actor) REFERENCES member
);
CREATE TABLE bid_access (
 tenant text, ns text, id text, rfq text NOT NULL, vendor text NOT NULL,
 artifact text NOT NULL, projection jsonb NOT NULL, lock_marker boolean,
 PRIMARY KEY(tenant,ns,id), UNIQUE(tenant,ns,artifact),
 FOREIGN KEY(tenant,ns,rfq,vendor) REFERENCES invitation
);
CREATE TABLE grants (
 tenant text, ns text, id text, audience text NOT NULL, resource text NOT NULL, action text NOT NULL,
 attempt text, epoch bigint, expiry timestamptz NOT NULL, policy_revision bigint NOT NULL,
 revoked_at timestamptz, auth_ref text, invitation_revision bigint,
 PRIMARY KEY(tenant,ns,id), FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session,
 CHECK((action='dispatch' AND attempt IS NOT NULL AND epoch IS NOT NULL AND epoch>0 AND auth_ref IS NULL)
 OR (action='read' AND auth_ref IS NOT NULL AND attempt IS NULL AND epoch IS NULL AND invitation_revision IS NOT NULL))
);
-- The directory writer re-resolves unfinished assignments atomically.
-- Historical decisions never follow a later organization change.
CREATE FUNCTION wf.refresh_assignments() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE job record;
BEGIN
 FOR job IN
  SELECT h.id,h.assignment_reason,m.revision,m.active AND m.unit=h.evidence->>'Unit' AS eligible,
         CASE WHEN boss.active AND boss.role='manager' AND boss.actor<>m.actor THEN boss.actor END AS manager
  FROM wf.human_task h JOIN wf.member m
   ON (m.tenant,m.ns,m.actor)=(h.tenant,h.ns,h.evidence->>'Requester')
  LEFT JOIN wf.member boss ON (boss.tenant,boss.ns,boss.actor)=(m.tenant,m.ns,m.manager)
  WHERE h.tenant=NEW.tenant AND h.ns=NEW.ns AND h.status<>'DECIDED'
    AND (m.actor=NEW.actor OR (h.assignment_reason='manager' AND m.manager=NEW.actor)
         OR (h.assignment_reason='buyer' AND h.assignee=NEW.actor))
  ORDER BY h.id FOR UPDATE OF h
 LOOP
  UPDATE wf.human_task SET revision=revision+1, source_revision=job.revision,
   assignee=CASE WHEN job.eligible AND job.assignment_reason='manager' THEN job.manager END,
   status=CASE WHEN NOT job.eligible THEN 'INCIDENT'
               WHEN job.assignment_reason='buyer' THEN 'PENDING'
               WHEN job.manager IS NULL THEN 'INCIDENT' ELSE 'CLAIMED' END
  WHERE tenant=NEW.tenant AND ns=NEW.ns AND id=job.id;
 END LOOP;
 RETURN NEW;
END $$;
CREATE TRIGGER refresh_assignments AFTER UPDATE OF active,role,manager,unit,issuer,subject,revision
 ON wf.member FOR EACH ROW EXECUTE FUNCTION wf.refresh_assignments();

CREATE UNIQUE INDEX attempt_grant ON grants(tenant,ns,attempt) WHERE attempt IS NOT NULL;
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['human_task','decision','action_session','invitation','bid_access','grants'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT,UPDATE(lock_marker) ON invitation,bid_access TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(status,revision,assignee) ON human_task TO tessora_runtime;
GRANT SELECT,INSERT ON decision,action_session TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(expiry,revoked_at) ON grants TO tessora_runtime;
COMMIT;
