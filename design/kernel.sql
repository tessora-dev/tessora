-- PostgreSQL 16+. M1 kernel baseline. Apply once with a migration role.
-- Request transactions use SET LOCAL wf.tenant and wf.ns from authenticated bindings.
BEGIN;
CREATE SCHEMA wf;
SET LOCAL search_path = wf, pg_catalog;
CREATE TABLE releases (
  tenant text, ns text, id text, digest text NOT NULL, graph jsonb NOT NULL,
  lockfile jsonb NOT NULL, PRIMARY KEY (tenant, ns, id), UNIQUE (tenant, ns, digest)
);
CREATE TABLE runs (
  tenant text, ns text, id text, release_id text NOT NULL, business_key text NOT NULL,
  input jsonb NOT NULL, state text NOT NULL, revision bigint NOT NULL DEFAULT 1,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (tenant, ns, id),
  FOREIGN KEY (tenant, ns, release_id) REFERENCES releases
);
CREATE TABLE visits (
  tenant text, ns text, run_id text, id text, scope text NOT NULL,
  node text NOT NULL, ordinal bigint NOT NULL, state text NOT NULL, binding jsonb NOT NULL,
  PRIMARY KEY (tenant, ns, run_id, id),
  UNIQUE (tenant, ns, run_id, scope, node, ordinal),
  FOREIGN KEY (tenant, ns, run_id) REFERENCES runs
);
CREATE TABLE tokens (
  tenant text, ns text, run_id text, id text, source_visit text, edge text NOT NULL,
  target text NOT NULL, consumed_at timestamptz,
  PRIMARY KEY (tenant, ns, run_id, id),
  FOREIGN KEY (tenant, ns, run_id) REFERENCES runs,
  FOREIGN KEY (tenant, ns, run_id, source_visit) REFERENCES visits,
  UNIQUE NULLS NOT DISTINCT (tenant, ns, run_id, source_visit, edge)
);
-- The visit state records RELEASED. Expected branches are frozen in binding.
CREATE TABLE arrivals (
  tenant text, ns text, run_id text, fork_visit text, branch text,
  PRIMARY KEY (tenant, ns, run_id, fork_visit, branch),
  FOREIGN KEY (tenant, ns, run_id, fork_visit) REFERENCES visits
);
CREATE TABLE tasks (
  tenant text, ns text, id text, run_id text NOT NULL, visit_id text NOT NULL,
  state text NOT NULL, epoch bigint NOT NULL DEFAULT 0, dispatch_id text,
  pool text NOT NULL, due_at timestamptz, PRIMARY KEY (tenant, ns, id),
  UNIQUE (tenant, ns, run_id, visit_id), UNIQUE (tenant, ns, dispatch_id),
  FOREIGN KEY (tenant, ns, run_id, visit_id) REFERENCES visits
);
CREATE INDEX tasks_due ON tasks(tenant, ns, state, due_at);
CREATE TABLE attempts (
  tenant text, ns text, task_id text, epoch bigint CHECK(epoch>0),
  id text NOT NULL, worker_id text NOT NULL, grant_id text NOT NULL,
  expires_at timestamptz NOT NULL, disposition text,
  PRIMARY KEY (tenant, ns, task_id, epoch), UNIQUE (tenant, ns, id),
  FOREIGN KEY (tenant, ns, task_id) REFERENCES tasks
);
CREATE TABLE outputs (
  tenant text, ns text, task_id text, epoch bigint NOT NULL, digest text NOT NULL,
  payload jsonb NOT NULL, PRIMARY KEY (tenant, ns, task_id),
  FOREIGN KEY (tenant, ns, task_id, epoch) REFERENCES attempts
);
CREATE TABLE history (
  tenant text, ns text, run_id text, sequence bigint CHECK(sequence>0),
  id text NOT NULL, event_type text NOT NULL, actor text NOT NULL, payload jsonb NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY(tenant, ns, run_id, sequence), UNIQUE(tenant, ns, id),
  FOREIGN KEY(tenant, ns, run_id) REFERENCES runs
);
CREATE TABLE inbox (
  tenant text, ns text, source text, id text, digest text NOT NULL, disposition jsonb NOT NULL,
  received_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (tenant, ns, source, id)
);
CREATE TABLE outbox (
  tenant text, ns text, id text, subject text NOT NULL, envelope jsonb NOT NULL,
  due_at timestamptz NOT NULL DEFAULT now(), owner_id text, lease_until timestamptz,
  published_at timestamptz, PRIMARY KEY(tenant, ns, id)
);
CREATE INDEX pending_publish ON outbox(tenant, ns, due_at) WHERE published_at IS NULL;
CREATE TABLE effects (
  tenant text, ns text, operation_key text, task_id text NOT NULL, digest text NOT NULL,
  state text NOT NULL, provider text NOT NULL, receipt_id text,
  PRIMARY KEY(tenant, ns, operation_key), UNIQUE(tenant, ns, provider, receipt_id),
  FOREIGN KEY(tenant, ns, task_id) REFERENCES tasks
);
DO $policies$
DECLARE rel text;
BEGIN
  FOR rel IN SELECT tablename FROM pg_tables WHERE schemaname='wf' LOOP
    EXECUTE format('ALTER TABLE wf.%I ENABLE ROW LEVEL SECURITY', rel);
    EXECUTE format('ALTER TABLE wf.%I FORCE ROW LEVEL SECURITY', rel);
    EXECUTE format($sql$CREATE POLICY scoped ON wf.%I USING (
      tenant = current_setting('wf.tenant', true) AND ns = current_setting('wf.ns', true)
    )$sql$, rel);
  END LOOP;
END
$policies$;
-- Provision a restricted runtime role separately. No UPDATE/DELETE on releases, outputs or history.
COMMIT;
