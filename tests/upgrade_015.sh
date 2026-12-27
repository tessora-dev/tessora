#!/bin/sh
# Disposable 0.10 -> 0.11 database. All connections stay inside the container.
set -eu
cid=$(docker run -d --rm --network none -e POSTGRES_PASSWORD="$(openssl rand -hex 24)" postgres:16-alpine)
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
sql <<'SQL'
BEGIN;
SET LOCAL ROLE tessora_runtime;
SET LOCAL wf.tenant='a';
SET LOCAL wf.ns='lab';
DO $$
BEGIN
 IF NOT EXISTS(SELECT FROM wf.children WHERE child_id='old' AND generation=0)
 OR NOT EXISTS(SELECT FROM wf.timers WHERE id='timer' AND NOT restart_pending AND due_at='2030-01-01 00:00:00+00')
 OR has_table_privilege(current_user,'wf.children','UPDATE,DELETE')
 THEN RAISE EXCEPTION 'migration changed old evidence or child privileges'; END IF;
END $$;
INSERT INTO wf.children VALUES ('a','lab','parent','v',0,'new',1);
UPDATE wf.timers SET restart_pending=true WHERE id='timer';
INSERT INTO wf.sweep_retry VALUES('a','lab','timer','timer',1,1,now());
SET LOCAL wf.tenant='b';
DO $$
BEGIN
 IF EXISTS(SELECT FROM wf.sweep_retry) OR EXISTS(SELECT FROM wf.children)
 THEN RAISE EXCEPTION 'foreign rows visible'; END IF;
 BEGIN
  INSERT INTO wf.sweep_retry VALUES('a','lab','timer','foreign',1,1,now());
  RAISE EXCEPTION 'foreign insert accepted';
 EXCEPTION WHEN insufficient_privilege THEN NULL;
 END;
END $$;
COMMIT;
SQL
echo "PASS migration 015, legacy children, original deadline, runtime grants and tenant isolation"
