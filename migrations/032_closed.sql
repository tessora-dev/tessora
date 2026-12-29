BEGIN;
SET LOCAL search_path=pg_catalog,wf;

-- Bound the execution projection even if pauses dominate the ledger.
CREATE INDEX transition_events ON wf.history(tenant,ns,run_id,sequence)
 WHERE event_type IN ('WAIT_OPENED','TASK_SUCCEEDED','PINNED_READER_REQUIRED');

-- The closing transaction publishes its exact end sequence before inserting
-- the corresponding events. The primary key makes filling a committed
-- prefix twice impossible. Serialize a concurrent insert with closure.
CREATE FUNCTION wf.check_closed_append() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER
 SET search_path=pg_catalog AS $$
DECLARE last_seq bigint;
BEGIN
 SELECT (snapshot#>>'{Closed,Count}')::bigint INTO last_seq
 FROM wf.runs WHERE tenant=NEW.tenant AND ns=NEW.ns AND id=NEW.run_id FOR SHARE;
 IF NOT FOUND OR NEW.sequence>last_seq THEN
   RAISE EXCEPTION 'outside workflow history' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER check_closed_append BEFORE INSERT ON wf.history
 FOR EACH ROW EXECUTE FUNCTION wf.check_closed_append();

-- 030 routes ledger updates and deletes through a run invalidation.
-- Refuse those mutations too after a terminal receipt has been issued.
CREATE FUNCTION wf.freeze_closed() RETURNS trigger LANGUAGE plpgsql SECURITY INVOKER
 SET search_path=pg_catalog AS $$
BEGIN
 RAISE EXCEPTION 'closed workflow history' USING ERRCODE='23514';
END $$;
CREATE TRIGGER freeze_closed BEFORE UPDATE OR DELETE ON wf.runs
 FOR EACH ROW WHEN (OLD.snapshot ? 'Closed') EXECUTE FUNCTION wf.freeze_closed();
COMMIT;
