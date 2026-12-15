#!/bin/sh
# Run from the repository root. Only this invocation's project is removed.
set -eu
export COMPOSE_PROJECT_NAME="tessora-m1-$(openssl rand -hex 6)"
export M1_FAILURES=1
trap 'docker compose down -v --timeout 3' EXIT
docker compose up -d --build
verify() {
  docker compose exec -T scheduler /demo
  docker compose exec -T postgres psql -U postgres -v ON_ERROR_STOP=1 <<'SQL'
DO $check$
BEGIN
 IF (SELECT count(*) FROM wf.runs) <> 1
 OR (SELECT count(*) FROM wf.outputs) <> 2
 OR (SELECT count(*) FROM wf.attempts) <> 3
 OR EXISTS (SELECT 1 FROM wf.attempts WHERE disposition IS NULL)
 OR (SELECT count(*) FROM wf.tasks) <> 2
 OR EXISTS (SELECT 1 FROM wf.tasks WHERE state <> 'SUCCEEDED')
 OR (SELECT count(*) FROM wf.history WHERE event_type='RUN_COMPLETED') <> 1
 THEN RAISE EXCEPTION 'M1 persistence mismatch';
 END IF;
END $check$;
SELECT sequence,event_type,id FROM wf.history ORDER BY sequence;
SQL
}
sleep 3
verify
docker compose logs scheduler scheduler2 | grep 'result redelivery handled'
for round in 1 2; do
  docker compose stop -t 3 scheduler scheduler2 echo length
  docker compose restart -t 5 postgres broker
  docker compose start scheduler scheduler2 echo length
  sleep 3
  verify
done
