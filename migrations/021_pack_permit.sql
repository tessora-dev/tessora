BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- The operator approves a signed envelope for a single namespace. The
-- scheduler needs a lock privilege but no authority over any trust field.
CREATE TABLE pack_permit (
 tenant text NOT NULL, ns text NOT NULL,
 digest text NOT NULL CHECK(digest ~ '^[a-f0-9]{64}$'),
 publisher text NOT NULL CHECK(publisher ~ '^[a-f0-9]{64}$'),
 approved_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 approved_by text NOT NULL DEFAULT session_user,
 revoked_at timestamptz, revoked_by text, lock_marker boolean,
 PRIMARY KEY (tenant,ns,digest),
 CHECK((revoked_at IS NULL)=(revoked_by IS NULL))
);
ALTER TABLE pack_permit ENABLE ROW LEVEL SECURITY;
ALTER TABLE pack_permit FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON pack_permit USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,UPDATE(lock_marker) ON pack_permit TO tessora_runtime;
-- Revocation is terminal for one envelope. Renew by signing a new window.
CREATE UNIQUE INDEX one_pack_permit ON pack_permit(tenant,ns) WHERE revoked_at IS NULL;
CREATE FUNCTION wf.guard_permit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'retain pack permits'; END IF;
 IF TG_OP='INSERT' THEN
  IF current_setting('transaction_isolation')<>'read committed' THEN RAISE EXCEPTION 'READ COMMITTED required'; END IF;
  -- Serialize first enrollment with reader changes and active transactions.
  PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant||'/'||NEW.ns||'/pack-reader',1));
  IF EXISTS(SELECT FROM wf.pack_permit WHERE tenant=NEW.tenant AND ns=NEW.ns AND publisher<>NEW.publisher)
   THEN RAISE EXCEPTION 'publisher rotation requires a new namespace'; END IF;
  IF NOT EXISTS(SELECT FROM wf.pack_permit WHERE tenant=NEW.tenant AND ns=NEW.ns)
   AND (EXISTS(SELECT FROM wf.pack_event WHERE tenant=NEW.tenant AND ns=NEW.ns)
    OR EXISTS(SELECT FROM wf.releases WHERE tenant=NEW.tenant AND ns=NEW.ns)
    OR EXISTS(SELECT FROM wf.effects WHERE tenant=NEW.tenant AND ns=NEW.ns)
    OR EXISTS(SELECT FROM wf.effect_series WHERE tenant=NEW.tenant AND ns=NEW.ns))
   THEN RAISE EXCEPTION 'signed packs require a fresh workflow namespace'; END IF;
  NEW.approved_at:=clock_timestamp();
  NEW.approved_by:=session_user;
  NEW.revoked_at:=NULL;
  NEW.revoked_by:=NULL;
 ELSIF (NEW.tenant,NEW.ns,NEW.digest,NEW.publisher,NEW.approved_at,NEW.approved_by)
 IS DISTINCT FROM (OLD.tenant,OLD.ns,OLD.digest,OLD.publisher,OLD.approved_at,OLD.approved_by)
 OR OLD.revoked_at IS NOT NULL THEN
  RAISE EXCEPTION 'immutable pack permit';
 ELSIF NEW.revoked_at IS NOT NULL THEN
  NEW.revoked_at:=clock_timestamp();
  NEW.revoked_by:=session_user;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER guard_permit BEFORE INSERT OR UPDATE OR DELETE ON pack_permit
FOR EACH ROW EXECUTE FUNCTION wf.guard_permit();
COMMIT;
