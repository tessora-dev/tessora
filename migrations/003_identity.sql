BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- Organization and authority are provisioned by the trusted directory owner.
-- The runtime can lock these rows but cannot edit policy data.
CREATE TABLE member (
 tenant text, ns text, actor text, issuer text NOT NULL, subject text NOT NULL,
 role text NOT NULL, manager text, unit text NOT NULL, active boolean NOT NULL DEFAULT true,
 revision bigint NOT NULL DEFAULT 1 CHECK(revision>0), lock_marker boolean,
 PRIMARY KEY(tenant,ns,actor), UNIQUE(tenant,ns,issuer,subject)
);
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
CREATE TABLE login_state (
 tenant text, ns text, digest text, nonce text NOT NULL, verifier text NOT NULL,
 expires_at timestamptz NOT NULL, PRIMARY KEY(tenant,ns,digest)
);
CREATE TABLE auth_session (
 tenant text, ns text, digest text, actor text NOT NULL, issuer text NOT NULL, subject text NOT NULL,
 member_revision bigint NOT NULL CHECK(member_revision>0), csrf text NOT NULL, expiry timestamptz NOT NULL, revoked_at timestamptz,
 PRIMARY KEY(tenant,ns,digest), FOREIGN KEY(tenant,ns,actor) REFERENCES member
);
CREATE TABLE audit (
 tenant text, ns text, event_id text, actor text NOT NULL, action text NOT NULL,
 subject_ref text NOT NULL, digest text NOT NULL, outcome text NOT NULL,
 rule_id text NOT NULL, trace_id text NOT NULL, at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,event_id)
);
-- Prevent a suspended identity from later regaining an old session.
CREATE FUNCTION wf.bump_member_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 NEW.revision := greatest(OLD.revision+1,NEW.revision);
 RETURN NEW;
END $$;
CREATE TRIGGER member_revision BEFORE UPDATE OF active,role,manager,unit,issuer,subject,revision
 ON wf.member FOR EACH ROW EXECUTE FUNCTION wf.bump_member_revision();
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['member','authority','delegation','login_state','auth_session','audit'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
 END LOOP;
END $rls$;
GRANT SELECT,UPDATE(lock_marker) ON member,authority,delegation TO tessora_runtime;
GRANT SELECT,INSERT,DELETE ON login_state TO tessora_runtime;
GRANT SELECT,INSERT,UPDATE(revoked_at) ON auth_session TO tessora_runtime;
GRANT SELECT,INSERT ON audit TO tessora_runtime;
COMMIT;
