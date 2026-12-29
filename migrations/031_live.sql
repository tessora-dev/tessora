BEGIN;
SET LOCAL search_path=pg_catalog,wf;

-- A second nonce identifies a verified append-only family. A layout
-- nonce from 030 continues to rotate for every mutation. Invalidations
-- by invalidate_layout have no revision increment and break this family.
ALTER TABLE wf.runs ADD COLUMN live_epoch uuid;
-- Restore can retain the epoch and cursor key. Bind each newly consumed
-- position to its exact prefix even across two descendants of one backup.
ALTER TABLE wf.history ADD COLUMN live_prefix text CHECK(live_prefix IS NULL OR live_prefix ~ '^[0-9a-f]{64}$');
CREATE FUNCTION wf.guard_live() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER
 SET search_path=pg_catalog AS $$
BEGIN
 IF NOT (NEW.snapshot ? 'Live') THEN
   NEW.live_epoch := NULL;
 ELSIF TG_OP='INSERT' THEN
   -- Online inserts start a new epoch. A physical restore can retain one.
   NEW.live_epoch := gen_random_uuid();
 ELSIF NEW.live_epoch=OLD.event_stamp AND NEW.revision=OLD.revision+1
   AND (NEW.tenant,NEW.ns,NEW.id,NEW.release_id,NEW.business_key,NEW.input)
     IS NOT DISTINCT FROM (OLD.tenant,OLD.ns,OLD.id,OLD.release_id,OLD.business_key,OLD.input)
   AND NEW.snapshot->'Segment' IS NOT DISTINCT FROM OLD.snapshot->'Segment'
   AND NEW.snapshot->'Input'=OLD.snapshot->'Input'
   AND NEW.snapshot->'Digest'=OLD.snapshot->'Digest' THEN
   IF OLD.snapshot ? 'Live' THEN
     IF OLD.live_epoch IS NULL THEN RAISE EXCEPTION 'invalid active prefix'; END IF;
     NEW.live_epoch := OLD.live_epoch;
   ELSE
     NEW.live_epoch := gen_random_uuid();
   END IF;
 ELSE
   NEW.live_epoch := NULL;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER guard_live BEFORE INSERT OR UPDATE ON wf.runs
 FOR EACH ROW EXECUTE FUNCTION wf.guard_live();
COMMIT;
