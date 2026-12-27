-- Trusted compatibility overlay for a fresh core-only installation. Stop hosts first.
BEGIN;
SET LOCAL search_path=wf,pg_catalog;
CREATE TABLE authority (
 tenant text, ns text, id text, principal text NOT NULL, action text NOT NULL,
 unit text NOT NULL, limit_minor bigint NOT NULL CHECK(limit_minor>=0), currency text NOT NULL,
 start_at timestamptz NOT NULL, end_at timestamptz NOT NULL, issuer text NOT NULL,
 revision bigint NOT NULL CHECK(revision>0), lock_marker boolean,
 PRIMARY KEY(tenant,ns,id), CHECK(start_at<end_at AND principal<>issuer),
 FOREIGN KEY(tenant,ns,principal) REFERENCES member
);
CREATE TABLE delegation (
 tenant text, ns text, id text, represented text NOT NULL, delegate text NOT NULL,
 action text NOT NULL, unit text NOT NULL, limit_minor bigint NOT NULL CHECK(limit_minor>=0),
 currency text NOT NULL, start_at timestamptz NOT NULL, end_at timestamptz NOT NULL,
 revision bigint NOT NULL CHECK(revision>0), lock_marker boolean,
 PRIMARY KEY(tenant,ns,id), CHECK(start_at<end_at AND represented<>delegate),
 FOREIGN KEY(tenant,ns,represented) REFERENCES member,
 FOREIGN KEY(tenant,ns,delegate) REFERENCES member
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
DROP TRIGGER refresh_assignments ON member;
DROP FUNCTION wf.refresh_assignments();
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
   status=CASE WHEN job.eligible IS NOT TRUE THEN 'INCIDENT'
               WHEN job.assignment_reason='buyer' THEN 'PENDING'
               WHEN job.assignment_reason<>'manager' OR job.manager IS NULL THEN 'INCIDENT' ELSE 'CLAIMED' END
  WHERE tenant=NEW.tenant AND ns=NEW.ns AND id=job.id;
 END LOOP;
 RETURN NEW;
END $$;
CREATE TRIGGER refresh_assignments AFTER UPDATE OF active,role,manager,unit,issuer,subject,revision
 ON wf.member FOR EACH ROW EXECUTE FUNCTION wf.refresh_assignments();

CREATE TABLE purchase (
 tenant text,ns text,case_id text,revision bigint NOT NULL CHECK(revision>0),
 snapshot jsonb NOT NULL,PRIMARY KEY(tenant,ns,case_id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES case_record
);
CREATE TABLE purchase_event (
 tenant text,ns text,case_id text,revision bigint,id text NOT NULL,
 action text NOT NULL,actor text NOT NULL,auth_ref text,reason text NOT NULL,
 digest text NOT NULL,snapshot jsonb NOT NULL,at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,case_id,revision),UNIQUE(tenant,ns,id),
 FOREIGN KEY(tenant,ns,case_id) REFERENCES purchase,
 FOREIGN KEY(tenant,ns,auth_ref) REFERENCES auth_session
);
ALTER TABLE effects ADD UNIQUE(tenant,ns,case_id,kind);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['authority','delegation','invitation','bid_access','purchase','purchase_event'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT,INSERT,UPDATE(revision,snapshot) ON purchase TO tessora_runtime;
GRANT SELECT,INSERT ON purchase_event TO tessora_runtime;
GRANT SELECT,UPDATE(lock_marker) ON authority,delegation,invitation,bid_access TO tessora_runtime;
COMMIT;
