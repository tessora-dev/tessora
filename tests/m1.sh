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
 OR EXISTS (SELECT 1 FROM wf.history WHERE event_type IN ('TASK_SUCCEEDED','JOIN_RELEASED') AND traceparent='')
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
if [ "${TESSORA_T34:-0}" = 1 ]; then
  for service in scheduler echo collector; do
    docker inspect --format '{{.Image}}' "$(docker compose ps -q "$service")"
  done
  docker compose exec -T scheduler /demo &
  demo=$!
  for i in $(seq 1 30); do
    if docker compose exec -T scheduler /server-bin metrics | grep -E 'delivered_total [1-9]' ; then break; fi
    sleep 1
  done
  docker compose exec -T scheduler /server-bin metrics | grep -E 'delivered_total [1-9]'
  docker compose exec -T postgres psql -U postgres -Atc "SELECT count(*) FROM wf.history WHERE event_type='RUN_COMPLETED'" | grep '^0$'
  docker compose stop -t 2 collector
  wait "$demo"
  sleep 2
  metrics=$(docker compose exec -T scheduler /server-bin metrics)
  echo "$metrics"
  echo "$metrics" | grep -E 'dropped_total [1-9]'
  echo "$metrics" | awk '/queue_depth/ {ok=($2<=256)} END {exit !ok}'
fi
verify
docker compose logs scheduler scheduler2 | grep 'result redelivery handled'
for round in 1 2; do
  docker compose stop -t 3 scheduler scheduler2 echo length
  docker compose restart -t 5 postgres broker
  docker compose start scheduler scheduler2 echo length
  sleep 3
  verify
done
