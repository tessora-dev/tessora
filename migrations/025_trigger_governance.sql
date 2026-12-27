BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- 024 capacity stays in the original rule pin. Overrides are append only.
CREATE TABLE trigger_capacity (
 tenant text, ns text, generation bigint CHECK(generation>0),
 capacity integer NOT NULL CHECK(capacity BETWEEN 1 AND 4096),
 actor text NOT NULL, reference text NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,generation),
 FOREIGN KEY(tenant,ns) REFERENCES trigger_budget
);
CREATE TABLE trigger_keys (
 tenant text, ns text, trigger_id text, version integer, generation bigint CHECK(generation>=0),
 anchor text NOT NULL, current_hash text NOT NULL, previous_hash text NOT NULL,
 phase text NOT NULL CHECK(phase IN ('overlap','draining','single')),
 barrier bigint NOT NULL CHECK(barrier>=0),
 actor text NOT NULL, reference text NOT NULL,
 changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,version,generation),
 FOREIGN KEY(tenant,ns,trigger_id,version) REFERENCES trigger_version,
 CHECK((phase='single')=(previous_hash='')),
 CHECK(anchor ~ '^[0-9a-f]{64}$' AND current_hash ~ '^[0-9a-f]{64}$'),
 CHECK(previous_hash='' OR previous_hash ~ '^[0-9a-f]{64}$'),
 CHECK(generation>0 OR (phase='single' AND anchor=current_hash AND barrier=0))
);

-- Keep the unique key, digest, ancestry and original run permanently.
ALTER TABLE trigger_firing ALTER COLUMN receipt DROP NOT NULL;
CREATE POLICY hot_receipt ON trigger_firing AS RESTRICTIVE FOR INSERT WITH CHECK (receipt IS NOT NULL);
CREATE INDEX trigger_hot ON trigger_firing(tenant,ns,trigger_id,fired_at,event_id) WHERE receipt IS NOT NULL;
CREATE TABLE trigger_archive (
 tenant text, ns text, trigger_id text, event_id text, receipt jsonb NOT NULL,
 actor text NOT NULL, reference text NOT NULL,
 archived_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,trigger_id,event_id),
 FOREIGN KEY(tenant,ns,trigger_id,event_id) REFERENCES trigger_firing
);
DO $rls$
DECLARE rel text;
BEGIN
 FOREACH rel IN ARRAY ARRAY['trigger_capacity','trigger_keys','trigger_archive'] LOOP
  EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY',rel);
  EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY',rel);
  EXECUTE format('CREATE POLICY scoped ON wf.%I USING (tenant=current_setting(''wf.tenant'',true) AND ns=current_setting(''wf.ns'',true))',rel);
  EXECUTE format('GRANT SELECT,INSERT ON wf.%I TO tessora_runtime',rel);
 END LOOP;
END $rls$;

-- The caller must see both the exact firing and a closed root.
CREATE POLICY archive_closed ON trigger_archive AS RESTRICTIVE FOR INSERT WITH CHECK (
 EXISTS(SELECT FROM wf.trigger_firing f JOIN wf.runs r ON (r.tenant,r.ns,r.id)=(f.tenant,f.ns,f.run_id)
 WHERE (f.tenant,f.ns,f.trigger_id,f.event_id)=(trigger_archive.tenant,trigger_archive.ns,trigger_archive.trigger_id,trigger_archive.event_id)
 AND f.receipt=trigger_archive.receipt AND r.state IN ('COMPLETED','REJECTED','FAILED','CANCELLED'))
);
-- No runtime UPDATE or DELETE grant. Only clear the exact payload just
-- inserted in the same transaction. No dynamic SQL or caller search path.
CREATE FUNCTION wf.cold_receipt() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER
SET search_path=pg_catalog,pg_temp AS $$
BEGIN
 IF TG_RELID <> 'wf.trigger_archive'::regclass THEN RAISE EXCEPTION 'unexpected archive'; END IF;
 UPDATE wf.trigger_firing SET receipt=NULL
 WHERE (tenant,ns,trigger_id,event_id)=(NEW.tenant,NEW.ns,NEW.trigger_id,NEW.event_id)
 AND receipt=NEW.receipt;
 IF NOT FOUND THEN RAISE EXCEPTION 'receipt mismatch'; END IF;
 RETURN NULL;
END $$;
REVOKE ALL ON FUNCTION wf.cold_receipt() FROM PUBLIC;
CREATE TRIGGER archive_payload AFTER INSERT ON trigger_archive FOR EACH ROW EXECUTE FUNCTION wf.cold_receipt();
COMMIT;
