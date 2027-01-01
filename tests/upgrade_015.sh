#!/bin/sh
# Disposable 0.10 -> 0.31 database. All connections stay inside the container.
set -eu
cid=$(docker run -d --rm --network none --tmpfs=/var/lib/postgresql/data:rw,size=512m -e POSTGRES_PASSWORD="$(openssl rand -hex 24)" postgres:16-alpine)
trap 'docker stop -t 3 "$cid" >/dev/null' EXIT
for i in $(seq 1 60); do
  if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
sql() { docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U postgres; }
for f in design/kernel.sql migrations/00*.sql; do sql <"$f"; done
sql <<'SQL'
CREATE ROLE migration NOLOGIN NOSUPERUSER NOBYPASSRLS;
SQL
sql < tests/staging/migration-grants.sql
apply_as_migration() {
  { echo "SET ROLE migration;"; cat "$1"; } | sql
}
for f in migrations/01[0-4]*.sql; do apply_as_migration "$f"; done
sql <<'SQL'
INSERT INTO wf.releases VALUES ('a','lab','r','digest','{}','{}');
INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot)
 SELECT 'a','lab',v,'r',v,'{}','WAITING','{}' FROM unnest(ARRAY['parent','old','new']) v;
INSERT INTO wf.visits VALUES ('a','lab','parent','v','root','first',1,'WAITING','{}');
INSERT INTO wf.children VALUES ('a','lab','parent','v',0,'old');
INSERT INTO wf.timers(tenant,ns,id,run_id,visit_id,kind,generation,due_at)
 VALUES ('a','lab','timer','parent','v','children',1,'2030-01-01 00:00:00+00');
SQL
apply_as_migration migrations/015_reliability.sql
apply_as_migration migrations/016_sweep_cleanup.sql
# A database already at 016 keeps its index and live retry. The next
# migration is also safe if the early combined policy already exists.
sql <<'SQL'
INSERT INTO wf.sweep_retry VALUES('a','lab','timer','timer',1,1,now()-interval '2 days');
INSERT INTO wf.sweep_retry VALUES('a','lab','timer','missing',1,1,now()-interval '2 days');
SQL
apply_as_migration migrations/017_retry_policy.sql
apply_as_migration migrations/017_retry_policy.sql
apply_as_migration migrations/018_incident_review.sql
apply_as_migration migrations/019_effect_series.sql
apply_as_migration migrations/020_effect_approval.sql
apply_as_migration migrations/020_effect_approval.sql
apply_as_migration migrations/021_pack_permit.sql
permit() {
 docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U postgres -v tenant="$1" -v ns=lab \
  -v action="$2" -v digest="$(printf '%064d' 7)" -v publisher="$(printf '%064d' 8)" <deploy/pack-permit.sql
}
if permit a approve >/dev/null 2>&1;then exit 1; fi
permit pure approve
if permit other revoke >/dev/null 2>&1;then exit 1; fi
permit pure revoke
if permit pure revoke >/dev/null 2>&1 || permit pure approve >/dev/null 2>&1;then exit 1;fi
echo "PASS scoped operator approval, permanent revoke and populated namespace rejection"
permit grandfather approve
apply_as_migration migrations/022_pack_publisher.sql
apply_as_migration migrations/023_triggers.sql
sql <<'SQL'
BEGIN;
SET LOCAL ROLE tessora_runtime;
SET LOCAL wf.tenant='a';
SET LOCAL wf.ns='lab';
INSERT INTO wf.trigger_cursor(tenant,ns,id,definition) VALUES ('a','lab','hook','v1');
DO $$
BEGIN
 IF has_column_privilege('wf.trigger_cursor','enabled','UPDATE')
 OR has_table_privilege('wf.trigger_cursor','DELETE,TRUNCATE')
 OR has_table_privilege('wf.trigger_firing','UPDATE,DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'mutable trigger authority'; END IF;
END $$;
SET LOCAL wf.tenant='b';
DO $$ BEGIN
 IF EXISTS(SELECT FROM wf.trigger_cursor) THEN RAISE EXCEPTION 'cross-tenant cursor'; END IF;
END $$;
ROLLBACK;
SQL
echo "PASS migration 023, trigger RLS and grants"
sql <<'SQL'
INSERT INTO wf.trigger_cursor(tenant,ns,id,definition) VALUES ('a','lab','prior','pin');
INSERT INTO wf.trigger_firing(tenant,ns,trigger_id,event_id,digest,run_id,receipt)
 VALUES('a','lab','prior','event','digest','parent','{}');
SQL
apply_as_migration migrations/024_trigger_events.sql
sql <<'SQL'
BEGIN;
SET LOCAL ROLE tessora_runtime;
SET LOCAL wf.tenant='a';
SET LOCAL wf.ns='lab';
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM wf.trigger_firing WHERE trigger_id='prior' AND ancestry IS NULL AND digest='digest')
 OR has_any_column_privilege('wf.trigger_firing','UPDATE')
 OR has_any_column_privilege('wf.trigger_version','UPDATE')
 THEN RAISE EXCEPTION 'trigger ledger drift'; END IF;
END $$;
ROLLBACK;
SQL
echo "PASS migration 024, 023 receipt retained and immutable"
apply_as_migration migrations/025_trigger_governance.sql
apply_as_migration migrations/026_distributed.sql
apply_as_migration migrations/027_handoff.sql
apply_as_migration migrations/028_dataflow.sql
sql <<'SQL'
INSERT INTO wf.runs(tenant,ns,id,release_id,business_key,input,state,snapshot)
 VALUES ('a','lab','svc','r','service','{}','WAITING','{"Service":"sample"}'),('a','lab','g0','r','chain','{}','CONTINUED','{}'),('a','lab','g1','r','chain','{}','WAITING','{}');
INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload) VALUES
 ('a','lab','svc',1,'svc-start','RUN_STARTED','owner','{"service":"sample"}'),
 ('a','lab','g0',1,'start','RUN_STARTED','owner','{}'),
 ('a','lab','g0',2,'close','SEGMENT_CLOSED','owner','{"next":"g1"}'),
 ('a','lab','g1',1,'resume','SEGMENT_STARTED','owner','{"previous":"g0","generation":1}');
SQL
apply_as_migration migrations/029_chain.sql
apply_as_migration migrations/030_dense.sql
apply_as_migration migrations/031_live.sql
apply_as_migration migrations/032_closed.sql
apply_as_migration migrations/033_upgrade.sql
apply_as_migration migrations/034_auto_upgrade.sql
if apply_as_migration migrations/036_ledger.sql 2>/dev/null; then echo "ledger accepted before 035" >&2; exit 1; fi
apply_as_migration migrations/035_traffic.sql
apply_as_migration migrations/036_ledger.sql
sql <<'SQL'
DO $$ BEGIN
 IF (SELECT array_agg(version ORDER BY version) FROM wf_meta.migration)<>(SELECT array_agg(v) FROM generate_series(1,36) v)
 OR (SELECT count(*) FROM wf_meta.migration WHERE NOT adopted)<>1
 OR has_schema_privilege('tessora_runtime','wf_meta','USAGE')
 OR has_table_privilege('tessora_runtime','wf_meta.migration','SELECT,INSERT,UPDATE,DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'bad migration ledger'; END IF;
END $$;
SQL
echo "PASS migration 036, ledger adopts 001 to 035, closed to the runtime role"
apply_as_migration migrations/037_runtime_sessions.sql
sql <<'SQL'
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM wf_meta.migration WHERE version=37 AND name='runtime_sessions' AND NOT adopted)
 OR has_table_privilege('tessora_runtime','wf.runtime_change','UPDATE,DELETE,TRUNCATE')
 OR has_table_privilege('tessora_runtime','wf.runtime_hold','UPDATE,DELETE,TRUNCATE')
 OR has_table_privilege('tessora_runtime','wf.runtime_session','DELETE,TRUNCATE')
 OR has_table_privilege('tessora_runtime','wf.runtime_desired','DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'bad 037 upgrade'; END IF;
END $$;
SQL
echo "PASS migration 037 records itself, session history closed to deletion"
apply_as_migration migrations/038_runtime_takeover.sql
sql <<'SQL'
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM wf_meta.migration WHERE version=38 AND name='runtime_takeover' AND NOT adopted)
 OR NOT has_column_privilege('tessora_runtime','wf.runtime_hold','session','UPDATE')
 OR has_column_privilege('tessora_runtime','wf.runtime_hold','task_id','UPDATE')
 OR has_column_privilege('tessora_runtime','wf.runtime_hold','epoch','UPDATE')
 OR has_table_privilege('tessora_runtime','wf.runtime_hold','UPDATE,DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'bad 038 upgrade'; END IF;
END $$;
SQL
echo "PASS migration 038 lets the runtime role move a hold to another session and nothing else"
apply_as_migration migrations/039_wait_reply.sql
sql <<'SQL'
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM wf_meta.migration WHERE version=39 AND name='wait_reply' AND NOT adopted)
 OR NOT has_table_privilege('tessora_runtime','wf.wait_reply','SELECT')
 OR NOT has_table_privilege('tessora_runtime','wf.wait_reply','INSERT')
 OR has_table_privilege('tessora_runtime','wf.wait_reply','UPDATE,DELETE,TRUNCATE')
 OR NOT (SELECT relrowsecurity AND relforcerowsecurity FROM pg_class WHERE oid='wf.wait_reply'::regclass)
 THEN RAISE EXCEPTION 'bad 039 upgrade'; END IF;
END $$;
SQL
echo "PASS migration 039 adds the answer table of a wait, written once and scoped by row"
apply_as_migration migrations/040_incident_close.sql
sql <<'SQL'
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM wf_meta.migration WHERE version=40 AND name='incident_close' AND NOT adopted)
 OR NOT EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.history'::regclass AND polname='reviewed_close' AND NOT polpermissive AND polcmd='a')
 OR NOT EXISTS(SELECT FROM pg_policy WHERE polrelid='wf.history'::regclass AND polname='reviewed_waiver' AND NOT polpermissive AND polcmd='a')
 THEN RAISE EXCEPTION 'bad 040 upgrade'; END IF;
END $$;
SQL
echo "PASS migration 040 keeps a close by one operator out of a scope that requires two people"
sql <<'SQL'
BEGIN;
INSERT INTO wf.releases VALUES ('a','lab','new-release','new-digest','{}','{}');

INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES ('a','lab','auto-ops','fixture','auto-ops','workflow-operator','lab');
SET LOCAL ROLE tessora_runtime;
SET LOCAL wf.tenant='a';
SET LOCAL wf.ns='lab';
DO $$ BEGIN
 INSERT INTO wf.upgrade_job(tenant,ns,id,anchor,source,destination,creator,reference,phase)
 VALUES ('a','lab','job','g1','r','new-release','operator','OPS-41','planned');
 INSERT INTO wf.upgrade_item(tenant,ns,job,run_id) VALUES ('a','lab','job','g1');
 INSERT INTO wf.upgrade_log(tenant,ns,job,id,actor,action,result) VALUES ('a','lab','job','entry','operator','planUpgrade','planned');
 INSERT INTO wf.upgrade_auto(tenant,ns,job,operator_id,member_revision) VALUES ('a','lab','job','auto-ops',1);
 INSERT INTO wf.upgrade_traffic(tenant,ns,job,revision,percent,actor,pairs) VALUES('a','lab','job',1,0,'operator','{}');
 INSERT INTO wf.traffic_start(tenant,ns,job,revision,run_id,bucket,destination) VALUES('a','lab','job',1,'g1',23,false);
 IF has_table_privilege('wf.upgrade_traffic','UPDATE,DELETE,TRUNCATE') OR has_table_privilege('wf.traffic_start','UPDATE,DELETE,TRUNCATE') THEN RAISE EXCEPTION 'mutable traffic history'; END IF;
 UPDATE wf.upgrade_job SET phase='paused' WHERE id='job';
 BEGIN
  INSERT INTO wf.upgrade_job(tenant,ns,id,anchor,source,destination,creator,reference,phase)
  VALUES ('a','lab','competing','g1','r','new-release','operator','OPS-42','draining');
  RAISE EXCEPTION 'competing drain allowed';
 EXCEPTION WHEN unique_violation THEN NULL;
 END;
 IF has_table_privilege('wf.upgrade_auto','DELETE,TRUNCATE')
 OR has_column_privilege('wf.upgrade_auto','operator_id','UPDATE')
 OR has_column_privilege('wf.upgrade_auto','member_revision','UPDATE')
 OR has_table_privilege('wf.upgrade_job','DELETE,TRUNCATE')
 OR has_table_privilege('wf.upgrade_item','DELETE,TRUNCATE')
 OR has_column_privilege('wf.upgrade_job','source','UPDATE')
 OR has_column_privilege('wf.upgrade_job','creator','UPDATE')
 OR has_column_privilege('wf.upgrade_job','reference','UPDATE')
 OR has_table_privilege('wf.upgrade_log','UPDATE,DELETE,TRUNCATE')
 OR has_column_privilege('wf.upgrade_job','destination','UPDATE')
 OR has_column_privilege('wf.upgrade_item','run_id','UPDATE') THEN RAISE EXCEPTION 'mutable upgrade evidence'; END IF;
 IF NOT (EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='freeze_closed' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.freeze_closed()')) AND EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.history'::regclass AND tgname='check_closed_append' AND tgenabled IN ('O','A') AND tgfoid=to_regprocedure('wf.check_closed_append()'))) OR to_regclass('wf.transition_events') IS NULL THEN RAISE EXCEPTION 'bad 032 upgrade'; END IF;
 IF EXISTS(SELECT FROM wf.runs WHERE live_epoch IS NOT NULL)
 OR NOT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='wf.runs'::regclass AND tgname='guard_live' AND tgenabled='O')
 THEN RAISE EXCEPTION 'bad 031 upgrade'; END IF;
 IF to_regclass('wf.chain_structural') IS NULL OR (SELECT count(DISTINCT event_stamp) FROM wf.runs)<3
 OR has_table_privilege('wf.history','UPDATE,DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'missing upgrade stamps or mutable history'; END IF;
 IF wf.chain_complete() THEN RAISE EXCEPTION 'unindexed chain'; END IF;
 PERFORM wf.index_chains();
 PERFORM wf.index_chains();
 IF NOT wf.chain_complete() OR EXISTS(SELECT FROM wf.chain_position WHERE run_id='svc') OR (SELECT count(*) FROM wf.chain_position WHERE root='g0')<>2
 OR NOT EXISTS(SELECT FROM wf.chain_position WHERE generation=1 AND previous='g0' AND run_id='g1')
 OR has_table_privilege('wf.chain_position','UPDATE,DELETE,TRUNCATE')
 OR has_table_privilege('wf.chain_batch','UPDATE,DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'index drift'; END IF;
END $$;
SET LOCAL wf.tenant='b';
DO $$ BEGIN
 IF EXISTS(SELECT FROM wf.upgrade_traffic) OR EXISTS(SELECT FROM wf.traffic_start) OR EXISTS(SELECT FROM wf.upgrade_auto) OR EXISTS(SELECT FROM wf.upgrade_job) OR EXISTS(SELECT FROM wf.upgrade_item) OR EXISTS(SELECT FROM wf.upgrade_log)
 THEN RAISE EXCEPTION 'cross-scope upgrade'; END IF;
 IF EXISTS(SELECT FROM wf.chain_position) THEN RAISE EXCEPTION 'cross-scope index'; END IF;
END $$;
COMMIT;
SQL
echo "PASS migration 033, scoped upgrade jobs and immutable audit"
echo "PASS migration 032, closure guards and transition index"
echo "PASS migration 031, existing snapshots retained"
echo "PASS migration 030, stamped existing runs and immutable history"
echo "PASS migration 029, old chain backfill twice, scoped immutable positions"
sql <<'SQL'
BEGIN;
SET LOCAL ROLE tessora_runtime;
SET LOCAL wf.tenant='a';
SET LOCAL wf.ns='lab';
DO $$ BEGIN
 IF has_any_column_privilege('wf.trigger_firing','UPDATE') OR has_table_privilege('wf.trigger_archive','DELETE,UPDATE,TRUNCATE')
 THEN RAISE EXCEPTION 'mutable history'; END IF;
 BEGIN
 INSERT INTO wf.trigger_archive(tenant,ns,trigger_id,event_id,receipt,actor,reference) VALUES('a','lab','prior','event','{}','test','ticket');
 RAISE EXCEPTION 'archived live run';
 EXCEPTION WHEN insufficient_privilege THEN NULL;
 END;
END $$;
RESET ROLE;
UPDATE wf.runs SET state='COMPLETED' WHERE tenant='a' AND ns='lab' AND id='parent';
SET LOCAL ROLE tessora_runtime;
INSERT INTO wf.trigger_archive(tenant,ns,trigger_id,event_id,receipt,actor,reference) VALUES('a','lab','prior','event','{}','test','ticket');
DO $$ BEGIN
 IF NOT EXISTS(SELECT FROM wf.trigger_firing WHERE trigger_id='prior' AND receipt IS NULL AND digest='digest' AND ancestry IS NULL)
 THEN RAISE EXCEPTION 'tombstone lost'; END IF;
END $$;
SET LOCAL wf.tenant='b';
DO $$ BEGIN IF EXISTS(SELECT FROM wf.trigger_archive) THEN RAISE EXCEPTION 'leak'; END IF; END $$;
ROLLBACK;
SQL
echo "PASS migration 025 legacy archive, active root refusal and isolation"
permit grandfather revoke
if permit fresh approve >/dev/null 2>&1;then exit 1; fi
registrar=postgres
developer() {
 docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U "$registrar" -d postgres -v tenant="$1" -v ns=lab \
  -v action="$2" -v developer=inspection -v reference=TEST-017 -v builder="$(printf '%064d' "$3")" \
  -v publisher="$(printf '%064d' 8)" -v source="$(printf '%064d' 4)" -v release="$(printf '%064d' 5)" \
  -v digest="$(printf '%064d' "$4")" <deploy/pack-publisher.sql
}
if developer pure enroll 9 6 >/dev/null 2>&1 || developer fresh enroll 8 6 >/dev/null 2>&1 || developer fresh approve 9 6 >/dev/null 2>&1; then exit 1; fi
developer fresh enroll 9 6
if developer fresh approve 7 6 >/dev/null 2>&1; then exit 1; fi
developer fresh approve 9 6
developer fresh retire 9 6
if developer fresh approve 9 3 >/dev/null 2>&1 || developer fresh enroll 9 6 >/dev/null 2>&1; then exit 1; fi
sql <<'SQL'
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM wf.pack_permit WHERE tenant='fresh' AND revoked_at IS NOT NULL AND revoked_by='postgres')
 OR has_any_column_privilege('tessora_runtime','wf.pack_publisher','INSERT,UPDATE')
 OR has_table_privilege('tessora_runtime','wf.pack_publisher','DELETE,TRUNCATE')
 THEN RAISE EXCEPTION 'registration authority'; END IF;
END $$;
SQL
echo "PASS migration 022, retained 021 revoke, scoped developer registration, proof approval and retirement"
sql <<'SQL'
INSERT INTO wf.incident_policy VALUES ('a','lab',repeat('1',64));
INSERT INTO wf.reconciliation_record VALUES ('a','lab','REC-1','parent',repeat('2',64));
BEGIN;
SET LOCAL ROLE tessora_runtime;
SET LOCAL wf.tenant='a';
SET LOCAL wf.ns='lab';
DO $$
BEGIN
 IF has_any_column_privilege(current_user,'wf.pack_permit','INSERT') OR has_column_privilege(current_user,'wf.pack_permit','revoked_at','UPDATE')
 OR has_table_privilege(current_user,'wf.pack_permit','DELETE,TRUNCATE') THEN RAISE EXCEPTION 'runtime pack self-approval'; END IF;
 IF has_any_column_privilege(current_user,'wf.effect_approval','INSERT')
 OR has_table_privilege(current_user,'wf.effect_approval','DELETE,TRUNCATE')
 OR has_column_privilege(current_user,'wf.effect_approval','expires_at','UPDATE')
 OR has_column_privilege(current_user,'wf.effect_approval','revoked_at','UPDATE')
 THEN RAISE EXCEPTION 'runtime can self-approve'; END IF;
 IF has_table_privilege(current_user,'wf.effect_event','UPDATE,DELETE')
 OR has_table_privilege(current_user,'wf.effect_series','UPDATE,DELETE')
 OR has_table_privilege(current_user,'wf.effect_attestation','UPDATE,DELETE')
 THEN RAISE EXCEPTION 'mutable provider ledger'; END IF;
 IF has_column_privilege(current_user,'wf.incident_policy','public_key','UPDATE')
 OR has_table_privilege(current_user,'wf.reconciliation_record','INSERT,DELETE')
 OR has_column_privilege(current_user,'wf.reconciliation_record','evidence_sha256','UPDATE')
 THEN RAISE EXCEPTION 'runtime can grant itself evidence'; END IF;
 BEGIN
  INSERT INTO wf.history(tenant,ns,run_id,sequence,id,event_type,actor,payload)
  VALUES('a','lab','parent',1,'old','COMPENSATION_WAIVED','legacy','{}');
  RAISE EXCEPTION 'pre-018 waiver accepted';
 EXCEPTION WHEN insufficient_privilege THEN NULL;
 END;
 IF NOT EXISTS(SELECT FROM wf.children WHERE child_id='old' AND generation=0)
 OR NOT EXISTS(SELECT FROM wf.timers WHERE id='timer' AND NOT restart_pending AND due_at='2030-01-01 00:00:00+00')
 OR has_table_privilege(current_user,'wf.children','UPDATE,DELETE')
 THEN RAISE EXCEPTION 'migration changed old evidence or child privileges'; END IF;
END $$;
INSERT INTO wf.children VALUES ('a','lab','parent','v',0,'new',1);
UPDATE wf.timers SET restart_pending=true WHERE id='timer';
DELETE FROM wf.sweep_retry;
DO $$
BEGIN
 IF NOT EXISTS(SELECT FROM wf.sweep_retry WHERE item='timer') OR EXISTS(SELECT FROM wf.sweep_retry WHERE item='missing')
 THEN RAISE EXCEPTION 'incorrect deletion policy'; END IF;
END $$;
INSERT INTO wf.effect_series VALUES ('a','lab','parent','p','one','two','release','plan','[]');
SET LOCAL wf.tenant='b';
DO $$
BEGIN
 IF EXISTS(SELECT FROM wf.effect_series) OR EXISTS(SELECT FROM wf.incident_policy) OR EXISTS(SELECT FROM wf.reconciliation_record) OR EXISTS(SELECT FROM wf.sweep_retry) OR EXISTS(SELECT FROM wf.children)
 THEN RAISE EXCEPTION 'foreign rows visible'; END IF;
 BEGIN
  INSERT INTO wf.sweep_retry VALUES('a','lab','timer','foreign',1,1,now());
  RAISE EXCEPTION 'foreign insert accepted';
 EXCEPTION WHEN insufficient_privilege THEN NULL;
 END;
END $$;
COMMIT;
SQL
sql <<'SQL'
CREATE ROLE scheduler LOGIN IN ROLE tessora_runtime;
CREATE ROLE api LOGIN IN ROLE tessora_runtime;
CREATE ROLE dispatcher LOGIN IN ROLE tessora_runtime;
SQL
sql < deploy/tenant-isolation.sql
sql < deploy/local/tenant-binding.sql
# Compare an archived 024 profile with a retained definition digest. The
# generator sees only a public digest and a non-sensitive synthetic rule.
sql <<'SQL'
INSERT INTO wf.trigger_cursor(tenant,ns,id,definition) VALUES('acme','lab','prior','pin'),('other','lab','prior','pin');
INSERT INTO wf.trigger_version(tenant,ns,trigger_id,version,definition,source_pin)
VALUES ('acme','lab','prior',1,'6a9bde9811475112ffb381bc0aca85c035a4eb555e236b97b23ee52fe8f9ee97','origin'),
       ('acme','lab','prior',2,'current','origin'),
       ('other','lab','prior',1,'6a9bde9811475112ffb381bc0aca85c035a4eb555e236b97b23ee52fe8f9ee97','origin'),
       ('other','lab','prior',2,'current','origin');
SQL
history_plan() {
  printf '{"tenant":"%s","namespace":"lab","reference":"OPS-25","fingerprint":"%s","rule":{"id":"prior","kind":"webhook","version":1,"limit":1,"release":"archived_private"}}\n' "$1" "$2" | go run ./deploy/trigger-history
}
history_apply() {
  printf '%s\n' "$1" | docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U scheduler -d postgres
}
public_digest=$(printf '%064d' 0 | tr 0 a)
wrong_plan=$(history_plan acme "$(printf '%064d' 0)")
foreign_plan=$(history_plan other "$public_digest")
right_plan=$(history_plan acme "$public_digest")
if history_apply "$wrong_plan" >/dev/null 2>&1 || history_apply "$foreign_plan" >/dev/null 2>&1; then exit 1; fi
test "$(history_apply "$right_plan" | tail -1)" = recorded
test "$(history_apply "$right_plan" | tail -1)" = 'already recorded'
sql <<'SQL'
DO $$ BEGIN
 IF (SELECT count(*) FROM wf.trigger_keys)<>1 OR NOT EXISTS(
 SELECT FROM wf.trigger_keys WHERE tenant='acme' AND ns='lab' AND trigger_id='prior'
 AND version=1 AND generation=0 AND anchor=repeat('a',64) AND actor='scheduler' AND reference='OPS-25')
 THEN RAISE EXCEPTION 'anchor attribution drift'; END IF;
END $$;
SQL
echo "PASS historical rule anchor, digest mismatch, scoped login and repeat"
sql <<'SQL'
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM wf_security.binding WHERE login='scheduler' AND tenant='acme' AND ns='lab')
 THEN RAISE EXCEPTION 'missing lab binding'; END IF;
END $$;
DELETE FROM wf_security.binding;
SQL
docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -v tenant=acme -v ns=staging -U postgres < deploy/staging-binding.sql
sql <<'SQL'
DO $$
BEGIN
 IF (SELECT count(*) FROM wf_security.binding WHERE tenant='acme' AND ns='staging')<>3
 THEN RAISE EXCEPTION 'missing staging bindings'; END IF;
END $$;
SQL
sql <<'SQL'
CREATE ROLE pack_admin LOGIN;
CREATE ROLE other_runtime LOGIN IN ROLE tessora_runtime;
SQL
bind_registrar() {
 docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U postgres -v registrar="$1" -v tenant=scoped -v ns=lab <deploy/pack-registrar.sql
}
if bind_registrar other_runtime >/dev/null 2>&1 || bind_registrar postgres >/dev/null 2>&1;then exit 1;fi
bind_registrar pack_admin
registrar=pack_admin
if developer other enroll 9 6 >/dev/null 2>&1;then exit 1;fi
(registrar=postgres; developer other enroll 9 6)
developer scoped enroll 9 6
if developer other approve 9 6 >/dev/null 2>&1;then exit 1;fi
(registrar=postgres; developer other approve 9 6)
developer scoped approve 9 6
if developer other retire 9 6 >/dev/null 2>&1;then exit 1;fi
developer scoped retire 9 6
sql <<'SQL'
DO $$
BEGIN
 IF NOT EXISTS(SELECT FROM wf.pack_publisher WHERE tenant='scoped' AND registered_by='pack_admin' AND revoked_by='pack_admin')
 OR NOT EXISTS(SELECT FROM wf.pack_permit WHERE tenant='scoped' AND approved_by='pack_admin' AND revoked_by='pack_admin')
 OR NOT EXISTS(SELECT FROM wf.pack_permit WHERE tenant='other' AND revoked_at IS NULL)
 OR has_column_privilege('pack_admin','wf.pack_publisher','builder','UPDATE')
 OR has_any_column_privilege('pack_admin','wf.runs','SELECT,INSERT,UPDATE')
 THEN RAISE EXCEPTION 'unexpected registrar permissions or attribution'; END IF;
END $$;
SQL
echo "PASS mapped non-superuser registration, approval, retirement and cross-tenant denial"
sql <<'SQL'
CREATE ROLE custodian LOGIN;
INSERT INTO wf.effect_event(tenant,ns,run_id,revision,actor,happened_at,operation_key,provider,outcome,position,reverse_step,state)
VALUES('a','lab','parent',3,'ops',now(),repeat('3',64),'test@1.0.0','REFERRED',0,false,'ESCALATED');
SQL
{ echo '\set tenant a'; echo '\set ns lab'; echo '\set custodian custodian'; cat deploy/effect-custodian.sql; } | sql
custody() {
 docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U custodian -d postgres \
  -v action="$1" -v tenant="$2" -v ns=lab -v run=parent -v reference=REC-2 -v revision="$3" \
  -v operation="$(printf '%064d' 0 | tr 0 3)" -v digest="$(printf '%064d' 0 | tr 0 4)" <deploy/effect-evidence.sql
}
if custody register b 3 2>/dev/null || custody register a 2 2>/dev/null; then exit 1; fi
custody register a 3
custody revoke a 3
sql <<'SQL'
SET SESSION AUTHORIZATION custodian;
SET wf.tenant='a';
SET wf.ns='lab';
UPDATE wf.reconciliation_record SET revoked_at=NULL WHERE reference='REC-2';
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM wf.reconciliation_record WHERE reference='REC-2' AND revoked_at IS NOT NULL)
 OR has_table_privilege(current_user,'wf.effect_event','INSERT') THEN RAISE EXCEPTION 'custody boundary'; END IF;
END $$;
SQL
echo "PASS scoped evidence registration and permanent revocation"
echo "PASS migrations 015 to 035, legacy waiver denied, legacy children, original deadline, runtime grants, lab and staging bindings"
sql <<'SQL'
INSERT INTO wf.flow_object
SELECT tenant,'lab',id,'owner','text/plain','x',encode(sha256('x'::bytea),'hex'),now()-age
FROM (VALUES ('a','pinned',interval '2 days'),('a','expired',interval '2 days'),
             ('a','fresh',interval '1 hour'),('b','other',interval '2 days')) v(tenant,id,age);
INSERT INTO wf.flow_pin VALUES('a','lab','parent','file','pinned');
SQL
docker exec -i "$cid" psql -X -q -U postgres -v tenant=a -v ns=lab < deploy/flow-object-gc.sql
sql <<'SQL'
DO $$
BEGIN
 IF (SELECT array_agg(id ORDER BY id) FROM wf.flow_object) IS DISTINCT FROM ARRAY['fresh','other','pinned']
 OR has_table_privilege('tessora_runtime','wf.flow_object','DELETE,UPDATE,TRUNCATE')
 THEN RAISE EXCEPTION 'unsafe staging expiry'; END IF;
END $$;
SQL
echo "PASS scoped staging expiry preserves fresh, pinned and other tenant objects"
