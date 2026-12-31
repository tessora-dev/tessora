BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- What the Controller asks of a pool, or of one Runtime instance of it. The
-- pool's own row has an empty instance. A missing row means ACTIVE.
CREATE TABLE runtime_desired (
 tenant text, ns text, pool text, instance text,
 state text NOT NULL CHECK (state IN ('ACTIVE','PAUSED','DRAINING','DISABLED')),
 slots int CHECK (slots>0),
 generation bigint NOT NULL CHECK (generation>0),
 actor text NOT NULL,
 at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,pool,instance),
 CHECK (instance='' OR slots IS NULL)
);
-- Every change of desired state. One generation counter for each pool.
CREATE TABLE runtime_change (
 tenant text, ns text, pool text, generation bigint CHECK (generation>0),
 instance text NOT NULL, state text NOT NULL, slots int,
 actor text NOT NULL, reason text NOT NULL,
 at timestamptz NOT NULL DEFAULT clock_timestamp(),
 PRIMARY KEY(tenant,ns,pool,generation)
);
-- One row for each registration of a Runtime. A closed session never reopens.
CREATE TABLE runtime_session (
 tenant text, ns text, id text, pool text NOT NULL, instance text NOT NULL,
 mode text NOT NULL CHECK (mode IN ('sidecar','embedded')),
 version text NOT NULL, slots int NOT NULL CHECK (slots>0),
 registered_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 seen_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 sequence bigint NOT NULL DEFAULT 0 CHECK (sequence>=0),
 report jsonb CHECK (report IS NULL OR jsonb_typeof(report)='object' AND octet_length(report::text)<=65536),
 drain_cutoff timestamptz, closed_at timestamptz, closed_reason text,
 PRIMARY KEY(tenant,ns,id),
 CHECK ((closed_at IS NULL)=(closed_reason IS NULL))
);
CREATE UNIQUE INDEX runtime_open ON runtime_session(tenant,ns,pool,instance) WHERE closed_at IS NULL;
-- The session that claimed an attempt. It counts a session's tasks in hand.
-- The lease itself stays in attempts and grants. The row is written in the
-- transaction that writes its attempt. It has no foreign key to attempts, so
-- that the migration role needs no new privilege on that table.
CREATE TABLE runtime_hold (
 tenant text, ns text, task_id text, epoch bigint, session text NOT NULL,
 PRIMARY KEY(tenant,ns,task_id,epoch),
 FOREIGN KEY(tenant,ns,session) REFERENCES runtime_session
);
CREATE INDEX runtime_held ON runtime_hold(tenant,ns,session);
ALTER TABLE runtime_desired ENABLE ROW LEVEL SECURITY;
ALTER TABLE runtime_desired FORCE ROW LEVEL SECURITY;
ALTER TABLE runtime_change ENABLE ROW LEVEL SECURITY;
ALTER TABLE runtime_change FORCE ROW LEVEL SECURITY;
ALTER TABLE runtime_session ENABLE ROW LEVEL SECURITY;
ALTER TABLE runtime_session FORCE ROW LEVEL SECURITY;
ALTER TABLE runtime_hold ENABLE ROW LEVEL SECURITY;
ALTER TABLE runtime_hold FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON runtime_desired USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON runtime_change USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON runtime_session USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
CREATE POLICY scoped ON runtime_hold USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
GRANT SELECT,INSERT,UPDATE ON runtime_desired,runtime_session TO tessora_runtime;
GRANT SELECT,INSERT ON runtime_change,runtime_hold TO tessora_runtime;
INSERT INTO wf_meta.migration(version,name) VALUES (37,'runtime_sessions');
COMMIT;
