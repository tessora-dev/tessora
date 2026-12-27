BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- One historical developer identity per dedicated namespace. All new
-- permits require a proof. Existing 021 approvals can drain unchanged.
CREATE TABLE pack_publisher (
 tenant text NOT NULL, ns text NOT NULL,
 developer text NOT NULL CHECK(developer ~ '^[a-z][a-z0-9_]{0,30}$'),
 publisher text NOT NULL CHECK(publisher ~ '^[a-f0-9]{64}$'),
 builder text NOT NULL CHECK(builder ~ '^[a-f0-9]{64}$' AND builder<>publisher),
 reference text NOT NULL CHECK(reference ~ '^[A-Za-z0-9_-]{1,96}$'),
 registered_by text NOT NULL, registered_at timestamptz NOT NULL,
 revoked_by text, revoked_at timestamptz,
 PRIMARY KEY(tenant,ns),
 CHECK ((revoked_at IS NULL)=(revoked_by IS NULL))
);
ALTER TABLE pack_publisher ENABLE ROW LEVEL SECURITY;
ALTER TABLE pack_publisher FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON pack_publisher USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT ON pack_publisher TO tessora_runtime;
ALTER TABLE pack_permit ADD COLUMN source_sha256 text CHECK(source_sha256 ~ '^[a-f0-9]{64}$'),
 ADD COLUMN release_sha256 text CHECK(release_sha256 ~ '^[a-f0-9]{64}$');

CREATE FUNCTION wf.guard_publisher() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' OR current_setting('transaction_isolation')<>'read committed' THEN
  RAISE EXCEPTION 'registration requires retained records and read committed';
 END IF;
 IF TG_OP='INSERT' THEN
  PERFORM pg_advisory_xact_lock(hashtextextended(NEW.tenant||'/'||NEW.ns||'/pack-reader',1));
  IF EXISTS(SELECT FROM wf.pack_permit WHERE tenant=NEW.tenant AND ns=NEW.ns)
   OR EXISTS(SELECT FROM wf.pack_event WHERE tenant=NEW.tenant AND ns=NEW.ns)
   OR EXISTS(SELECT FROM wf.releases WHERE tenant=NEW.tenant AND ns=NEW.ns)
   OR EXISTS(SELECT FROM wf.effects WHERE tenant=NEW.tenant AND ns=NEW.ns)
   OR EXISTS(SELECT FROM wf.effect_series WHERE tenant=NEW.tenant AND ns=NEW.ns)
   THEN RAISE EXCEPTION 'enrollment requires a fresh workflow namespace'; END IF;
  NEW.registered_by:=session_user;
  NEW.registered_at:=clock_timestamp();
  NEW.revoked_by:=NULL;
  NEW.revoked_at:=NULL;
 ELSE
  IF OLD.revoked_at IS NOT NULL OR NEW.revoked_at IS NULL OR
    (to_jsonb(NEW)-'revoked_at') IS DISTINCT FROM (to_jsonb(OLD)-'revoked_at') THEN
   RAISE EXCEPTION 'immutable registration';
  END IF;
  -- Approval takes FOR SHARE on this same registration. Either the new
  -- permit is revoked here or its INSERT observes a revoked registration.
  UPDATE wf.pack_permit SET revoked_at=clock_timestamp()
    WHERE tenant=OLD.tenant AND ns=OLD.ns AND revoked_at IS NULL;
  NEW.revoked_by:=session_user;
  NEW.revoked_at:=clock_timestamp();
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER guard_publisher BEFORE INSERT OR UPDATE OR DELETE ON pack_publisher
 FOR EACH ROW EXECUTE FUNCTION wf.guard_publisher();

CREATE FUNCTION wf.require_build() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' THEN
  IF (NEW.source_sha256,NEW.release_sha256) IS DISTINCT FROM (OLD.source_sha256,OLD.release_sha256)
   THEN RAISE EXCEPTION 'immutable proof'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.source_sha256 IS NULL OR NEW.release_sha256 IS NULL OR NEW.digest=NEW.release_sha256 THEN
  RAISE EXCEPTION 'build evidence required';
 END IF;
 PERFORM 1 FROM wf.pack_publisher WHERE tenant=NEW.tenant AND ns=NEW.ns
   AND publisher=NEW.publisher AND revoked_at IS NULL FOR SHARE;
 IF NOT FOUND THEN RAISE EXCEPTION 'active developer registration required'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER require_build BEFORE INSERT OR UPDATE ON pack_permit
 FOR EACH ROW EXECUTE FUNCTION wf.require_build();
COMMIT;
