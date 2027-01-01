BEGIN;
SET LOCAL search_path=wf,pg_catalog;

-- One operator may close an incident as failed where no review by two
-- people is required. In a scope with a policy row only the review closes,
-- and its event carries the proposal. A replica that skips the check in
-- code cannot commit the event there: failing this insert also rolls back
-- the change of the snapshot.
CREATE POLICY reviewed_close ON history AS RESTRICTIVE FOR INSERT WITH CHECK (
 event_type <> 'INCIDENT_CLOSED_FAILED'
 OR coalesce(payload->>'proposal','') ~ '^[0-9a-f]{64}$'
 OR NOT EXISTS(SELECT FROM wf.incident_policy p WHERE p.tenant=history.tenant AND p.ns=history.ns)
);
INSERT INTO wf_meta.migration(version,name) VALUES (40,'incident_close');
COMMIT;
