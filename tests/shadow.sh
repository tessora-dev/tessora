#!/bin/sh
# Dedicated disposable cluster. No production DSN, credentials or external SQL input.
set -eu
: "${TESSORA_VERIFY_ROOT:?set to read-only spec directory}"
# No concrete business application may enter either reducer's dependency graph.
deps=$(go list -deps ./internal/kernel ./internal/shadow ./internal/native ./internal/m2 ./internal/dataflow ./internal/floweditor ./internal/interaction ./sdk/go/native)
if printf '%s\n' "$deps" | grep -E '^example.com/tessora/examples(/|$)'; then
  echo "application package in reducer dependencies" >&2
  exit 1
fi
pw=$(openssl rand -hex 24)
cid=$(docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$pw" postgres:16-alpine -c max_connections=140)
trap 'docker stop -t 2 "$cid" >/dev/null' EXIT
for i in $(seq 1 60); do
  if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
owner=$(openssl rand -hex 24)
kernel=$(openssl rand -hex 24)
directory=$(openssl rand -hex 24)
issuer=$(openssl rand -hex 24)
effect=$(openssl rand -hex 24)
reconcile=$(openssl rand -hex 24)
retention=$(openssl rand -hex 24)
controller=$(openssl rand -hex 24)
docker exec -i "$cid" psql -q -v ON_ERROR_STOP=1 -U postgres -v owner="$owner" -v kernel="$kernel" -v controller="$controller" \
  -v directory="$directory" \
  -v issuer="$issuer" \
  -v effect="$effect" \
  -v reconcile="$reconcile" \
  -v retention="$retention" <<'SQL'
CREATE ROLE tessora_controller;
CREATE ROLE tessora_kernel;
CREATE ROLE tessora_directory;
CREATE ROLE tessora_retention;
CREATE ROLE tessora_effect;
CREATE ROLE tessora_reconcile;
CREATE ROLE tessora_issuer;
CREATE ROLE installer LOGIN NOBYPASSRLS PASSWORD :'owner';
CREATE ROLE simulation LOGIN NOBYPASSRLS PASSWORD :'kernel' IN ROLE tessora_kernel;
CREATE ROLE publisher LOGIN NOBYPASSRLS PASSWORD :'controller' IN ROLE tessora_controller;
CREATE ROLE shadow_directory LOGIN NOBYPASSRLS PASSWORD :'directory' IN ROLE tessora_directory;
CREATE ROLE shadow_issuer LOGIN NOBYPASSRLS PASSWORD :'issuer' IN ROLE tessora_issuer;
CREATE ROLE shadow_effect LOGIN NOBYPASSRLS PASSWORD :'effect' IN ROLE tessora_effect;
CREATE ROLE shadow_reconcile LOGIN NOBYPASSRLS PASSWORD :'reconcile' IN ROLE tessora_reconcile;
CREATE ROLE shadow_retention LOGIN NOBYPASSRLS PASSWORD :'retention' IN ROLE tessora_retention;
CREATE DATABASE forward OWNER installer;
CREATE DATABASE reversed OWNER installer;
CREATE DATABASE bridge OWNER installer;
CREATE DATABASE drain OWNER installer;
CREATE DATABASE life OWNER installer;
CREATE DATABASE lost OWNER installer;
CREATE DATABASE refused OWNER installer;
CREATE DATABASE execution OWNER installer;
CREATE DATABASE recovered OWNER installer;
CREATE DATABASE uncertain OWNER installer;
CREATE DATABASE unverified OWNER installer;
CREATE DATABASE altered OWNER installer;
CREATE DATABASE scheduling OWNER installer;
SQL
addr=$(docker port "$cid" 5432)
export SHADOW_OWNER="postgres://installer:$owner@$addr"
export SHADOW_KERNEL="postgres://simulation:$kernel@$addr"
export SHADOW_PUBLISHER="postgres://publisher:$controller@$addr"
export SHADOW_DIRECTORY="postgres://shadow_directory:$directory@$addr"
export SHADOW_ISSUER="postgres://shadow_issuer:$issuer@$addr"
export SHADOW_EFFECT="postgres://shadow_effect:$effect@$addr"
export SHADOW_RECONCILE="postgres://shadow_reconcile:$reconcile@$addr"
export SHADOW_RETENTION="postgres://shadow_retention:$retention@$addr"
go test -race -count=1 -v ./internal/shadow "$@"
