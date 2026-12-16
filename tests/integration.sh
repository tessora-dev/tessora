#!/bin/sh
# Run from the repository root with Docker, openssl and nats-server on PATH.
set -eu
command -v nats-server >/dev/null
admin=$(openssl rand -hex 24)
runtime=$(openssl rand -hex 24)
cid=$(docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$admin" postgres:16-alpine)
trap 'docker stop -t 3 "$cid" >/dev/null' EXIT
for i in $(seq 1 60); do
  if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
for file in design/kernel.sql migrations/*.sql; do
  docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres < "$file"
done
docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres --set=secret="$runtime" <<'SQL'
CREATE ROLE scheduler LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD :'secret' IN ROLE tessora_runtime;
SQL
addr=$(docker port "$cid" 5432)
export TESSORA_TEST_ADMIN="postgres://postgres:$admin@$addr/postgres?sslmode=disable"
export TESSORA_TEST_DATABASE="postgres://scheduler:$runtime@$addr/postgres?sslmode=disable"
go test -race -count=1 "$@" ./...
