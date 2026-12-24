BEGIN;
DROP TRIGGER f7_liability_settlement ON tessora_m2.postings;
DROP FUNCTION tessora_m2.f7_liability_settlement() RESTRICT;
DROP TRIGGER f7_liability_duties ON tessora_m2.postings;
DROP TRIGGER f7_liability_duties ON tessora_m2.liability_events;
DROP FUNCTION tessora_m2.f7_liability_duties() RESTRICT;
COMMIT;
