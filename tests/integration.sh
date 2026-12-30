#!/bin/sh
# Run from the repository root with Docker, openssl and nats-server on PATH.
set -eu
command -v nats-server >/dev/null
admin=$(openssl rand -hex 24)
runtime=$(openssl rand -hex 24)
pgmount=
s3mount=
if [ "${TESSORA_TEST_TMPFS:-}" = 1 ]; then
  # Ephemeral service regressions only. Keep the sustained benchmark on disk.
  test "${TESSORA_LOAD:-}" != full || exit 2
  pgmount=--tmpfs=/var/lib/postgresql/data:rw,size=1g
  s3mount=--tmpfs=/data:rw,size=512m
fi
# Pin only the opt-in capacity lab. Keep ordinary integration unchanged.
if [ "${TESSORA_CAPACITY:-}" = 1 ]; then
  pgmount="--cpus=2 --memory=1536m $pgmount"
fi
cid=$(docker run --rm -d $pgmount -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$admin" postgres:16-alpine -c max_wal_size=192MB -c wal_compression=on)
s3dir=$(mktemp -d)
s3cid=
cleanup_tessora_integration() {
  if [ -n "$s3cid" ]; then docker stop -t 3 "$s3cid" >/dev/null; fi
  docker stop -t 3 "$cid" >/dev/null
  rm -f "$s3dir/s3.json"
  rmdir "$s3dir"
}
trap cleanup_tessora_integration EXIT
# The standalone pure-task load harness has no object dependencies.
if [ -z "${TESSORA_LOAD:-}" ] || [ "${TESSORA_LOAD:-}" = fair045 ] || [ "${TESSORA_LOAD:-}" = pilot044 ] || [ "${TESSORA_LOAD:-}" = checkpoint ] || [ "${TESSORA_LOAD:-}" = segments ] || [ "${TESSORA_TEST_CORE:-}" = 1 ]; then
  export TESSORA_TEST_S3_SECRET=$(openssl rand -hex 24)
  printf '{"identities":[{"name":"broker","credentials":[{"accessKey":"tessora","secretKey":"%s"}],"actions":["Admin","Read","Write","List"]}]}' "$TESSORA_TEST_S3_SECRET" > "$s3dir/s3.json"
  s3cid=$(docker run --rm -d $s3mount --entrypoint weed -p 127.0.0.1::8333 -v "$s3dir:/config:ro" chrislusf/seaweedfs:3.96 server -s3 -s3.config=/config/s3.json -dir=/data -volume.max=3 -ip=127.0.0.1 -ip.bind=127.0.0.1 -s3.ip.bind=0.0.0.0)
  export TESSORA_TEST_S3=$(docker port "$s3cid" 8333)
fi
for i in $(seq 1 60); do
  if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
if [ "${TESSORA_TEST_CORE:-}" = 1 ]; then
  docker exec "$cid" mkdir -p /tmp/setup/design /tmp/setup/deploy
  docker cp design/kernel.sql "$cid:/tmp/setup/design/"
  docker cp migrations "$cid:/tmp/setup/"
  docker cp deploy/core "$cid:/tmp/setup/deploy/"
  docker exec "$cid" psql -X -v ON_ERROR_STOP=1 -U postgres -f /tmp/setup/deploy/core/install.psql
else
  for file in design/kernel.sql migrations/*.sql; do
    docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres < "$file"
  done
fi
docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres --set=secret="$runtime" <<'SQL'
CREATE ROLE scheduler LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD :'secret' IN ROLE tessora_runtime;
SQL
case "${TESSORA_LOAD:-}" in
  "")
    docker exec "$cid" psql -v ON_ERROR_STOP=1 -U postgres -c "CREATE DATABASE scheduler_cell TEMPLATE postgres"
    cell_sql() { docker exec -i "$cid" psql -X -q -v ON_ERROR_STOP=1 -U postgres -d scheduler_cell; }
    cell_sql <<'SQL'
CREATE ROLE cell_owner NOLOGIN NOSUPERUSER NOBYPASSRLS;
GRANT CREATE ON DATABASE scheduler_cell TO cell_owner;
ALTER SCHEMA wf OWNER TO cell_owner;
DO $$
DECLARE r record;
BEGIN
 FOR r IN SELECT tablename FROM pg_tables WHERE schemaname='wf' LOOP
  EXECUTE format('ALTER TABLE wf.%I OWNER TO cell_owner',r.tablename);
 END LOOP;
END $$;
SQL
    install_scope() {
      { echo 'SET ROLE cell_owner;'; cat deploy/tenant-isolation.sql; } | cell_sql
    }
    install_scope
    cell_sql <<'SQL'
SET ROLE cell_owner;
INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'acme','lab');
CREATE TABLE wf.future(tenant text,ns text);
ALTER TABLE wf.future ENABLE ROW LEVEL SECURITY;
ALTER TABLE wf.future FORCE ROW LEVEL SECURITY;
SQL
    install_scope
    cell_sql <<'SQL'
SET ROLE cell_owner;
DO $$
BEGIN
 IF NOT EXISTS (SELECT FROM pg_policy WHERE polrelid='wf.future'::regclass AND polname='login_scope')
 OR NOT EXISTS (SELECT FROM wf_security.binding WHERE login='scheduler') THEN
  RAISE EXCEPTION 'policy refresh or binding retention failed';
 END IF;
END $$;
DROP TABLE wf.future;
DELETE FROM wf_security.binding WHERE login='scheduler';
SQL
    docker exec "$cid" psql -v ON_ERROR_STOP=1 -U postgres -c "CREATE DATABASE reservation_cell TEMPLATE scheduler_cell"
    echo "PASS non-superuser binding installation, refresh and new table"

    ;;
  checkpoint)
    secret=$(openssl rand -hex 24)
    docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres < deploy/tenant-isolation.sql
    docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres --set=secret="$secret" <<'SQL'
CREATE ROLE recovery LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD :'secret' IN ROLE tessora_runtime;
INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'handoff','lab'), ('recovery','recovery'::regrole,'handoff','lab');
SQL
    docker exec "$cid" psql -v ON_ERROR_STOP=1 -U postgres -c "CREATE DATABASE pending_ingress TEMPLATE postgres"
    docker exec "$cid" createdb -U postgres -T template0 tessora_witness
    docker exec -i "$cid" psql -X -U postgres -d tessora_witness -v tenant=handoff -v ns=lab < deploy/recovery-witness.sql
    docker exec "$cid" psql -v ON_ERROR_STOP=1 -U postgres -c "CREATE DATABASE handoff_empty TEMPLATE postgres"
    export TESSORA_TEST_RECOVERY="postgres://recovery:$secret@$(docker port "$cid" 5432)/postgres?sslmode=disable"
    ;;
  pilot044|fair045)
    docker exec -i "$cid" psql -X -v ON_ERROR_STOP=1 -U postgres < deploy/tenant-isolation.sql
    acme=$(openssl rand -hex 24)
    beta=$(openssl rand -hex 24)
    docker exec -i "$cid" psql -X -v ON_ERROR_STOP=1 -U postgres -v acme="$acme" -v beta="$beta" <<'SQL'
CREATE ROLE pilot_acme LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD :'acme' IN ROLE tessora_runtime;
CREATE ROLE pilot_beta LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD :'beta' IN ROLE tessora_runtime;
INSERT INTO wf_security.binding VALUES
 ('pilot_acme','pilot_acme'::regrole,'acme','lab'),
 ('pilot_beta','pilot_beta'::regrole,'beta','lab');
SQL
    port=$(docker port "$cid" 5432)
    export TESSORA_PILOT_ACME="postgres://pilot_acme:$acme@$port/postgres?sslmode=disable"
    export TESSORA_PILOT_BETA="postgres://pilot_beta:$beta@$port/postgres?sslmode=disable"
    ;;
  full|smoke)
    docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres < deploy/tenant-isolation.sql
    docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres <<'SQL'
INSERT INTO wf_security.binding VALUES ('scheduler','scheduler'::regrole,'t35','lab');
SQL
    export TESSORA_T35_BOUND=1
    ;;
esac
addr=$(docker port "$cid" 5432)
export TESSORA_TEST_PG_CONTAINER="$cid"
export TESSORA_TEST_ADMIN="postgres://postgres:$admin@$addr/postgres?sslmode=disable"
export TESSORA_TEST_DATABASE="postgres://scheduler:$runtime@$addr/postgres?sslmode=disable"
if [ -n "${TESSORA_LOAD:-}" ]; then
  if [ "${TESSORA_TEST_PREBUILT:-}" = t35 ] && [ "$TESSORA_LOAD" = full ]; then
    ./transport.test -test.count=1 -test.timeout=40m -test.v -test.run '^TestT35$'
  else
    if [ "${TESSORA_TEST_CORE:-}" = 1 ]; then
      docker exec "$cid" psql -v ON_ERROR_STOP=1 -U postgres -c "CREATE DATABASE pack_cell TEMPLATE postgres"
      docker exec -i "$cid" psql -X -v ON_ERROR_STOP=1 -U postgres -d pack_cell < deploy/tenant-isolation.sql
      TESSORA_TEST_ADMIN="postgres://postgres:$admin@$addr/pack_cell?sslmode=disable" \
      TESSORA_TEST_DATABASE="postgres://scheduler:$runtime@$addr/pack_cell?sslmode=disable" \
      go test -count=1 "$@" ./internal/transport
      docker exec -i "$cid" psql -v ON_ERROR_STOP=1 -U postgres < examples/procurement/install.sql
      go test -count=1 -race -v -run '^Test(DomainPackRoutes|PackNativeEffect|T30|UnknownOrderNoResend|EffectCommitLoss)$' ./internal/transport
    else
      go test -count=1 "$@" ./internal/transport
      if [ "$TESSORA_LOAD" = pilot044 ]; then
        for tenant in acme beta; do
          docker exec -i "$cid" psql -XqAt -v ON_ERROR_STOP=1 -U "pilot_$tenant" -d postgres -v tenant="$tenant" \
            < tests/pilot044/audit.sql > "${TESSORA_PILOT_REPORT:?}.$tenant.json"
        done
      fi
    fi
  fi
else
  # shellcheck disable=SC2086 # A space-separated package list.
  go test -race -count=1 "$@" ${TESSORA_TEST_PACKAGES:-./...}
fi
