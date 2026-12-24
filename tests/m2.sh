#!/bin/sh
# Disposable database only. No installer or service credentials from outside.
set -eu
: "${TESSORA_VERIFY_ROOT:?use the extracted read-only spec directory}"
pw=$(openssl rand -hex 24)
cid=$(docker run --pull=never --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$pw" postgres:16-alpine)
trap 'docker stop -t 2 "$cid" >/dev/null' EXIT
for i in $(seq 1 60); do
  if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
addr=$(docker port "$cid" 5432)
export M2_TEST_ADMIN="postgres://postgres:$pw@$addr/postgres?sslmode=disable"
GOPROXY=off go test -race -count=1 -v ./internal/m2 "$@"
