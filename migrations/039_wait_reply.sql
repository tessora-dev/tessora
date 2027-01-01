BEGIN;
SET LOCAL search_path=wf,pg_catalog;
-- The answer of an outside system to a wait that a flow declared with `reply`
-- (ADR 008, section 8). One row for each visit: a second answer to the same
-- visit cannot be written. A continuation rebuilds the wait's output from
-- this row, as it does from a signal's receipt. The row is written in the
-- transaction that closes its visit. It has no foreign key to visits, so that
-- the migration role needs no new privilege on that table.
CREATE TABLE wait_reply (
 tenant text, ns text, run_id text, visit_id text,
 outcome text NOT NULL CHECK (outcome<>'' AND outcome<>'timeout'),
 payload jsonb NOT NULL CHECK (jsonb_typeof(payload)='object' AND octet_length(payload::text)<=65536),
 digest text NOT NULL,
 actor text NOT NULL CHECK (actor<>''), role text NOT NULL CHECK (role<>''),
 received_at timestamptz NOT NULL,
 PRIMARY KEY(tenant,ns,run_id,visit_id)
);
ALTER TABLE wait_reply ENABLE ROW LEVEL SECURITY;
ALTER TABLE wait_reply FORCE ROW LEVEL SECURITY;
CREATE POLICY scoped ON wait_reply USING
 (tenant=current_setting('wf.tenant',true) AND ns=current_setting('wf.ns',true));
-- An answer is written once and never changed or removed.
GRANT SELECT,INSERT ON wait_reply TO tessora_runtime;
INSERT INTO wf_meta.migration(version,name) VALUES (39,'wait_reply');
COMMIT;
