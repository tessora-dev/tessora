-- One atomic statement, also usable inside a rollback-only rehearsal.
DO $apply$
BEGIN
  LOCK TABLE tessora_m2.budget_liabilities, tessora_m2.liability_events,
    tessora_m2.postings IN ACCESS EXCLUSIVE MODE;
  IF current_user <> session_user OR NOT EXISTS (
    SELECT FROM pg_catalog.pg_database d JOIN pg_catalog.pg_roles r ON r.oid=d.datdba
    WHERE d.datname=current_database() AND r.rolname=current_user
      AND NOT r.rolsuper AND NOT r.rolbypassrls
  ) OR NOT (SELECT count(*)=55 AND bool_and(c.relrowsecurity AND c.relforcerowsecurity)
    FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace
    WHERE n.nspname IN ('tessora_m2','tessora_dynamic','tessora_registry') AND c.relkind='r')
  THEN
    RAISE EXCEPTION 'unsafe M2 profile or installer' USING ERRCODE='42501';
  END IF;

  CREATE FUNCTION tessora_m2.f7_liability_duties() RETURNS trigger
  LANGUAGE plpgsql SECURITY INVOKER
  SET search_path = pg_catalog, pg_temp
  SET row_security = on
  AS $guard$
  DECLARE
    reporter text;
    liability_id text;
    expected_version bigint;
    candidate_state text;
    candidate_actor text;
    conflict boolean;
  BEGIN
    IF current_user <> 'm2_metering'
       OR current_setting('m2.tenant', true) IS DISTINCT FROM NEW.tenant::text
       OR current_setting('m2.ns', true) IS DISTINCT FROM NEW.ns::text THEN
      RAISE EXCEPTION 'invalid liability scope' USING ERRCODE='42501';
    END IF;
    IF TG_TABLE_NAME = 'postings' THEN
      -- The liability is unique per scoped operation, including ancestor legs.
      SELECT id, reported_by INTO liability_id, reporter
      FROM tessora_m2.budget_liabilities
      WHERE (tenant, ns, op) = (NEW.tenant, NEW.ns, NEW.op);
      IF NOT FOUND THEN
        RETURN NEW;
      END IF;
      SELECT version INTO expected_version FROM tessora_m2.liability_events
      WHERE (tenant, ns, id) = (NEW.tenant, NEW.ns, liability_id)
      ORDER BY version DESC LIMIT 1;
    ELSE
      liability_id := NEW.id;
      expected_version := NEW.version;
      candidate_state := NEW.state;
      candidate_actor := NEW.actor;
      SELECT reported_by INTO reporter
      FROM tessora_m2.budget_liabilities
      WHERE (tenant, ns, id) = (NEW.tenant, NEW.ns, liability_id);
    END IF;

    -- enforce_operation still checks the transition, version and posting.
    -- Include the candidate so the same checks catch contaminated prefixes.
    WITH history AS (
      SELECT version, state, actor FROM tessora_m2.liability_events
      WHERE (tenant, ns, id) = (NEW.tenant, NEW.ns, liability_id)
      UNION ALL SELECT expected_version, candidate_state, candidate_actor
      WHERE candidate_state IS NOT NULL
    ), duties AS (
      SELECT actor,
        bool_or(state = 'UNDER_REVIEW') AS investigated,
        bool_or(state IN ('DISPUTED','ACCEPTED')) AS adjudicated,
        bool_or(state = 'ACCEPTED') AS accepted,
        bool_or(state = 'SETTLED') AS settled,
        bool_or((state = 'QUARANTINED') IS DISTINCT FROM (actor = reporter)) AS wrong_reporter
      FROM history GROUP BY actor
    )
    SELECT EXISTS (SELECT FROM duties
      WHERE wrong_reporter OR (investigated AND adjudicated) OR (accepted AND settled))
      OR (SELECT max(version) <> expected_version OR count(*) <> expected_version FROM history)
    INTO conflict;

    IF reporter IS NULL OR conflict IS DISTINCT FROM false THEN
      RAISE EXCEPTION 'liability duty conflict'
        USING ERRCODE = '23514', CONSTRAINT = 'f7_liability_duties';
    END IF;
    RETURN NEW;
  END;
  $guard$;

  COMMENT ON FUNCTION tessora_m2.f7_liability_duties() IS 'M2/060+001';
  REVOKE ALL ON FUNCTION tessora_m2.f7_liability_duties() FROM PUBLIC;
  CREATE TRIGGER f7_liability_duties BEFORE INSERT ON tessora_m2.liability_events
    FOR EACH ROW EXECUTE FUNCTION tessora_m2.f7_liability_duties();
  CREATE TRIGGER f7_liability_duties BEFORE INSERT ON tessora_m2.postings
    FOR EACH ROW WHEN (NEW.phase = 'settle')
    EXECUTE FUNCTION tessora_m2.f7_liability_duties();

  CREATE FUNCTION tessora_m2.f7_liability_settlement() RETURNS trigger
  LANGUAGE plpgsql SECURITY INVOKER
  SET search_path = pg_catalog, pg_temp
  SET row_security = on
  AS $settlement$
  BEGIN
    -- A changed RLS scope must not turn a hidden liability into a pass.
    IF current_user <> 'm2_metering'
       OR current_setting('m2.tenant', true) IS DISTINCT FROM NEW.tenant::text
       OR current_setting('m2.ns', true) IS DISTINCT FROM NEW.ns::text
       OR EXISTS (
         SELECT FROM tessora_m2.budget_liabilities l
         WHERE (l.tenant, l.ns, l.op) = (NEW.tenant, NEW.ns, NEW.op)
           AND NOT EXISTS (
             -- Mirror the frozen seven-value insert in transaction.liability.
             SELECT FROM tessora_m2.liability_events AS e(tenant, ns, id, version, state, actor, evidence)
             WHERE (e.tenant, e.ns, e.id) = (l.tenant, l.ns, l.id)
               AND e.state = 'SETTLED' AND e.evidence = NEW.evidence
           )
       ) THEN
      RAISE EXCEPTION 'missing matching liability settlement'
        USING ERRCODE = '23514', CONSTRAINT = 'f7_liability_settlement';
    END IF;
    RETURN NULL;
  END;
  $settlement$;

  REVOKE ALL ON FUNCTION tessora_m2.f7_liability_settlement() FROM PUBLIC;
  CREATE CONSTRAINT TRIGGER f7_liability_settlement
    AFTER INSERT ON tessora_m2.postings DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW WHEN (NEW.phase = 'settle')
    EXECUTE FUNCTION tessora_m2.f7_liability_settlement();
END;
$apply$ LANGUAGE plpgsql;
