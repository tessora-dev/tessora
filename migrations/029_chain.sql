BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- Only the root has a cursor key. A position is immutable and cannot skip
-- a generation or point into another tenant, namespace or root.
CREATE TABLE chain_position (
 tenant text, ns text, root text, generation integer CHECK(generation>=0),
 run_id text NOT NULL, previous text,
 parent_gen integer GENERATED ALWAYS AS (generation-1) STORED,
 cursor_key uuid,
 PRIMARY KEY (tenant,ns,root,generation),
 UNIQUE (tenant,ns,run_id),
 UNIQUE (tenant,ns,root,generation,run_id),
 FOREIGN KEY (tenant,ns,run_id) REFERENCES runs,
 FOREIGN KEY (tenant,ns,root,parent_gen,previous)
   REFERENCES chain_position(tenant,ns,root,generation,run_id),
 CHECK ((generation=0 AND run_id=root AND previous IS NULL AND cursor_key IS NOT NULL)
     OR (generation>0 AND run_id<>root AND previous IS NOT NULL AND cursor_key IS NULL))
);
CREATE TABLE chain_batch (
 tenant text, ns text, root text, epoch bigint CHECK(epoch>0),
 phase text NOT NULL CHECK(phase IN ('check','apply','done','aborted')),
 next_gen integer NOT NULL CHECK(next_gen>=0),
 keep_count integer NOT NULL CHECK(keep_count>=0),
 ticket text NOT NULL, changed integer NOT NULL CHECK(changed>=0),
 PRIMARY KEY (tenant,ns,root,epoch),
 FOREIGN KEY (tenant,ns,root) REFERENCES chain_position(tenant,ns,run_id)
);
ALTER TABLE chain_position ENABLE ROW LEVEL SECURITY;
ALTER TABLE chain_position FORCE ROW LEVEL SECURITY;
ALTER TABLE chain_batch ENABLE ROW LEVEL SECURITY;
ALTER TABLE chain_batch FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON chain_position USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON chain_batch USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT ON chain_position,chain_batch TO tessora_runtime;

-- Stored columns permit indexed text equality under FORCE RLS. A JSONB
-- expression index alone leaves a non-leakproof filter on each candidate.
ALTER TABLE history
 ADD COLUMN chain_prev_id text GENERATED ALWAYS AS
   (CASE WHEN event_type='SEGMENT_STARTED' THEN payload->>'previous' END) STORED,
 ADD COLUMN chain_next_id text GENERATED ALWAYS AS
   (CASE WHEN event_type='SEGMENT_CLOSED' THEN payload->>'next' END) STORED;
CREATE INDEX chain_prev ON history(tenant,ns,chain_prev_id) WHERE event_type='SEGMENT_STARTED';
CREATE INDEX chain_next ON history(tenant,ns,chain_next_id) WHERE event_type='SEGMENT_CLOSED';
CREATE INDEX chain_close ON history(tenant,ns,run_id) WHERE event_type='SEGMENT_CLOSED';

-- Run once during recovery startup, never on the page hot path.
CREATE FUNCTION chain_complete() RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER
SET search_path=pg_catalog,wf AS $$
 SELECT NOT EXISTS(
 SELECT FROM wf.history h LEFT JOIN wf.chain_position p
 ON (p.tenant,p.ns,p.run_id)=(h.tenant,h.ns,h.run_id)
 WHERE h.tenant=current_setting('wf.tenant') AND h.ns=current_setting('wf.ns') AND (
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
REVOKE ALL ON FUNCTION chain_complete() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION chain_complete() TO tessora_runtime;

-- Offline upgrade, invoked once per scoped session after installing login_scope.
-- Neither a definer privilege nor a bypass of RLS is needed.
CREATE FUNCTION index_chains() RETURNS void LANGUAGE plpgsql SECURITY INVOKER
SET search_path=pg_catalog,wf AS $$
DECLARE t text:=current_setting('wf.tenant'); n text:=current_setting('wf.ns');
BEGIN
 WITH RECURSIVE path(root,g,id,prev) AS (
   SELECT h.run_id,0,h.run_id,NULL::text FROM wf.history h
   WHERE h.tenant=t AND h.ns=n AND h.sequence=1 AND h.event_type='RUN_STARTED' AND NOT h.payload ? 'service'
     AND NOT EXISTS(SELECT FROM wf.children c WHERE (c.tenant,c.ns,c.child_id)=(t,n,h.run_id))
   UNION ALL
   SELECT x.root,x.g+1,s.run_id,x.id FROM path x
   CROSS JOIN LATERAL (SELECT payload FROM wf.history WHERE tenant=t AND ns=n AND run_id=x.id AND event_type='SEGMENT_CLOSED' OFFSET 0) e
   CROSS JOIN LATERAL (SELECT run_id,payload,event_type FROM wf.history
     WHERE (tenant,ns,run_id,sequence)=(t,n,e.payload->>'next',1) OFFSET 0) s
   WHERE s.event_type='SEGMENT_STARTED' AND s.payload->>'previous'=x.id
     AND (s.payload->>'generation')::int=x.g+1
 )
 INSERT INTO wf.chain_position(tenant,ns,root,generation,run_id,previous,cursor_key)
 SELECT t,n,root,g,id,prev,CASE WHEN g=0 THEN gen_random_uuid() END FROM path
 ON CONFLICT (tenant,ns,run_id) DO NOTHING;
 IF NOT wf.chain_complete() THEN
   RAISE EXCEPTION 'incomplete workflow chain';
 END IF;
END $$;
REVOKE ALL ON FUNCTION index_chains() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION index_chains() TO tessora_runtime;
COMMIT;
