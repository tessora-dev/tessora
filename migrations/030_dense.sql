BEGIN;
SET LOCAL search_path=pg_catalog,wf;

-- Index only the structural records checked at startup, never the payload
-- of ordinary application events. Keep both directions of the 029 check.
CREATE INDEX chain_structural ON wf.history(tenant,ns,run_id,sequence)
 WHERE event_type IN ('RUN_STARTED','SEGMENT_STARTED','SEGMENT_CLOSED');

-- A nonce identifies one verified layout, never an identity or a license
-- to append. Reusing a revision after restore must not reuse the nonce.
ALTER TABLE wf.runs
 ADD COLUMN event_stamp uuid NOT NULL DEFAULT gen_random_uuid(),
 ADD COLUMN service_run boolean GENERATED ALWAYS AS
   (coalesce(snapshot->>'Service','')<>'') STORED;
CREATE FUNCTION wf.stamp_layout() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER
 SET search_path=pg_catalog AS $$
BEGIN
 NEW.event_stamp := gen_random_uuid();
 RETURN NEW;
END $$;
CREATE TRIGGER stamp_layout BEFORE INSERT OR UPDATE ON wf.runs
 FOR EACH ROW EXECUTE FUNCTION wf.stamp_layout();

-- Runtime is append-only. An administrative edit to an earlier row
-- invalidates even a cursor which is currently in a different page.
CREATE FUNCTION wf.invalidate_layout() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER
 SET search_path=pg_catalog AS $$
BEGIN
 UPDATE wf.runs SET event_stamp=DEFAULT
 WHERE (tenant,ns,id)=(OLD.tenant,OLD.ns,OLD.run_id);
 IF NOT FOUND THEN RAISE EXCEPTION 'cannot invalidate prior event view'; END IF;
 IF TG_OP='UPDATE' AND (OLD.tenant,OLD.ns,OLD.run_id) IS DISTINCT FROM
                       (NEW.tenant,NEW.ns,NEW.run_id) THEN
   UPDATE wf.runs SET event_stamp=DEFAULT
   WHERE (tenant,ns,id)=(NEW.tenant,NEW.ns,NEW.run_id);
   IF NOT FOUND THEN RAISE EXCEPTION 'cannot invalidate next event view'; END IF;
 END IF;
 RETURN NULL;
END $$;
CREATE TRIGGER invalidate_layout AFTER UPDATE OR DELETE ON wf.history
 FOR EACH ROW EXECUTE FUNCTION wf.invalidate_layout();

-- Statement-level replacement bypasses row mutation triggers.
CREATE FUNCTION wf.protect_ledger() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER
 SET search_path=pg_catalog AS $$
BEGIN
 RAISE EXCEPTION 'history replacement forbidden';
END $$;
CREATE TRIGGER protect_ledger BEFORE TRUNCATE ON wf.history
 FOR EACH STATEMENT EXECUTE FUNCTION wf.protect_ledger();

CREATE OR REPLACE FUNCTION wf.chain_complete() RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER
SET search_path=pg_catalog,wf AS $$
 SELECT NOT EXISTS(
 SELECT FROM wf.history h LEFT JOIN wf.chain_position p
 ON (p.tenant,p.ns,p.run_id)=(h.tenant,h.ns,h.run_id)
 WHERE h.tenant=current_setting('wf.tenant') AND h.ns=current_setting('wf.ns')
 AND h.event_type IN ('RUN_STARTED','SEGMENT_STARTED','SEGMENT_CLOSED') AND (
  (h.event_type='RUN_STARTED' AND h.sequence=1 AND NOT h.payload ? 'service' AND p.generation IS DISTINCT FROM 0
   AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(h.tenant,h.ns,h.run_id)))
  OR (h.event_type='SEGMENT_STARTED' AND (h.sequence<>1 OR p.generation IS NULL
   OR p.previous IS DISTINCT FROM h.chain_prev_id OR p.generation::text IS DISTINCT FROM h.payload->>'generation'
   OR NOT EXISTS(SELECT FROM wf.history e WHERE (e.tenant,e.ns,e.run_id)=(h.tenant,h.ns,h.chain_prev_id)
    AND e.event_type='SEGMENT_CLOSED' AND e.chain_next_id=h.run_id)))
  OR (h.event_type='SEGMENT_CLOSED' AND NOT EXISTS(SELECT FROM wf.chain_position s
    WHERE (s.tenant,s.ns,s.root,s.generation,s.run_id,s.previous)=(h.tenant,h.ns,p.root,p.generation+1,h.chain_next_id,h.run_id)))))
 AND NOT EXISTS(SELECT FROM wf.chain_position p LEFT JOIN wf.history h
  ON (h.tenant,h.ns,h.run_id,h.sequence)=(p.tenant,p.ns,p.run_id,1)
  WHERE p.tenant=current_setting('wf.tenant') AND p.ns=current_setting('wf.ns')
  AND h.event_type IS DISTINCT FROM CASE WHEN p.generation=0 THEN 'RUN_STARTED' ELSE 'SEGMENT_STARTED' END);
$$;
COMMIT;
