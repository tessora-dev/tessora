#!/bin/sh
# No network adapters, mapped ports, external data or persistent DB credentials.
set -eu
image=$(docker image inspect --format '{{.Id}}' postgres:16-alpine)
printf 'PostgreSQL image %s\n' "$image"
old=
candidate=
cleanup_restore(){
 for db in "$old" "$candidate"; do
   if [ -n "$db" ]; then docker stop -t 3 "$db" >/dev/null; fi
 done
}
trap cleanup_restore EXIT
new_store(){
 docker run --rm -d --network none -e POSTGRES_PASSWORD="$(openssl rand -hex 24)" "$image"
}
old=$(new_store)
candidate=$(new_store)
for db in "$old" "$candidate";do
 for i in $(seq 1 60);do
   if docker exec "$db" pg_isready -U postgres -h 127.0.0.1 >/dev/null; then break; fi
   sleep 1
 done
 test "$(docker inspect --format '{{.HostConfig.NetworkMode}}' "$db")" = none
 docker exec "$db" psql -U postgres -v ON_ERROR_STOP=1 -c 'create role pilot nosuperuser nobypassrls'
done
RESTORE_SOURCE="$old" RESTORE_CANDIDATE="$candidate" go test -v -count=1 -race ./internal/rollout
