DO $down$
BEGIN
LOCK TABLE tessora_m2.budget_liabilities, tessora_m2.liability_events,
  tessora_m2.postings IN ACCESS EXCLUSIVE MODE;
IF (SELECT datallowconn FROM pg_catalog.pg_database WHERE datname=current_database())
   OR EXISTS (SELECT FROM pg_catalog.pg_stat_activity
              WHERE datname=current_database() AND pid<>pg_backend_pid())
   OR EXISTS (SELECT FROM pg_catalog.pg_prepared_xacts WHERE database=current_database())
   OR current_user <> session_user OR NOT EXISTS (
  SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_roles r ON r.oid=p.proowner
  WHERE p.oid='tessora_m2.f7_liability_duties()'::regprocedure
    AND obj_description(p.oid,'pg_proc')='M2/060+001'
    AND r.rolname=current_user AND NOT r.rolsuper AND NOT r.rolbypassrls
) THEN
  RAISE EXCEPTION 'drained database and known F7 version and owner required' USING ERRCODE='42501';
END IF;
DROP TRIGGER f7_liability_settlement ON tessora_m2.postings;
DROP FUNCTION tessora_m2.f7_liability_settlement() RESTRICT;
DROP TRIGGER f7_liability_duties ON tessora_m2.postings;
DROP TRIGGER f7_liability_duties ON tessora_m2.liability_events;
DROP FUNCTION tessora_m2.f7_liability_duties() RESTRICT;
END;
$down$ LANGUAGE plpgsql;
