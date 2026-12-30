ALTER TABLE wf.outbox OWNER TO migration;
ALTER TABLE wf.history OWNER TO migration;
GRANT USAGE,CREATE ON SCHEMA wf TO migration;
GRANT REFERENCES,SELECT ON wf.releases TO migration;
ALTER TABLE wf.runs OWNER TO migration;
-- 012 changes the timer schema. 013 references only a draft's scoped key.
ALTER TABLE wf.timers OWNER TO migration;
ALTER TABLE wf.children OWNER TO migration;
GRANT REFERENCES(tenant,ns,id) ON wf.draft TO migration;
GRANT REFERENCES(tenant,ns,actor) ON wf.member TO migration;
-- 036 creates the ledger schema.
DO $$ BEGIN EXECUTE format('GRANT CREATE ON DATABASE %I TO migration',current_database()); END $$;
