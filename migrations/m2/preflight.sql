-- Run once per explicitly enumerated scope under m2_audit with writers fenced.
-- Do not print identities or modify historical evidence.
DO $preflight$
BEGIN
  IF current_user <> 'm2_audit'
     OR nullif(current_setting('m2.tenant', true), '') IS NULL
     OR nullif(current_setting('m2.ns', true), '') IS NULL THEN
    RAISE EXCEPTION 'scoped audit session required' USING ERRCODE='42501';
  END IF;
  IF EXISTS (
    SELECT FROM tessora_m2.budget_liabilities l
    LEFT JOIN tessora_m2.liability_events e USING (tenant, ns, id)
    GROUP BY l.tenant, l.ns, l.id
    HAVING count(e.version)=0 OR min(e.version)<>1 OR max(e.version)<>count(e.version)
  ) OR EXISTS (
    SELECT FROM tessora_m2.budget_liabilities l
    JOIN tessora_m2.liability_events e USING (tenant, ns, id)
    GROUP BY l.tenant, l.ns, l.id, e.actor
    HAVING bool_or((e.state='QUARANTINED') IS DISTINCT FROM (e.actor=l.reported_by))
        OR (bool_or(e.state='UNDER_REVIEW') AND bool_or(e.state IN ('DISPUTED','ACCEPTED')))
        OR (bool_or(e.state='ACCEPTED') AND bool_or(e.state='SETTLED'))
  ) OR EXISTS (
    SELECT FROM tessora_m2.budget_liabilities l
    JOIN tessora_m2.postings p USING (tenant, ns, op)
    WHERE p.phase='settle' AND NOT EXISTS (
      SELECT FROM tessora_m2.liability_events AS e(tenant, ns, id, version, state, actor, evidence)
      WHERE (e.tenant,e.ns,e.id)=(l.tenant,l.ns,l.id)
        AND e.state='SETTLED' AND e.evidence=p.evidence
    )
  ) THEN
    RAISE EXCEPTION 'historical duty or settlement conflict'
      USING ERRCODE='23514', CONSTRAINT='f7_preflight';
  END IF;
END;
$preflight$ LANGUAGE plpgsql;
