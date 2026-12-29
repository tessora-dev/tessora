#!/bin/sh
# Use the integrated tree. Build both versions from git objects, never switch a shared checkout.
set -eu
umask 077
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off
here=$(CDPATH= cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
db=
cleanup() {
 if [ -n "$db" ]; then docker stop -t 3 "$db" >/dev/null; fi
 python3 -c 'import shutil,sys; shutil.rmtree(sys.argv[1])' "$work"
}
trap cleanup EXIT
old=7cf9a75d153b442e966b1527d56c63ed12d8ea64
new=f27ab8eb9309a81eafdf0d7176bfed83f18ce961
for rev in "$old" "$new"; do
 mkdir "$work/$rev"
 git archive "$rev" -o "$work/$rev.tar"
 tar -xf "$work/$rev.tar" -C "$work/$rev"
done
test -f "$work/$old/migrations/013_workflow_versions.sql"
test "$(cd "$work/$old" && ls migrations/[0-9]*.sql | tail -1)" = migrations/013_workflow_versions.sql
cmp "$work/$old/design/kernel.sql" "$work/$new/design/kernel.sql"
for file in "$work/$old"/migrations/*.sql; do
 cmp "$file" "$work/$new/migrations/${file##*/}"
done
echo "PASS old migrations end at 013, old schema and migration bytes unchanged"
sed -n '/^const graph = /,/^`$/p' "$work/$new/tests/handoff/main.go" | sed '1s/^const graph = `//;$d' > "$work/flow.yaml"
build_fixture() {
 (cd "$work/$1"; mkdir cmd/probe; cp "$here/testdata/$2.go" cmd/probe/main.go; go build -race -o "$work/$2" ./cmd/probe)
}
build_fixture "$old" legacy
build_fixture "$new" resume
cd "$work"
shasum -a 256 legacy resume flow.yaml
image=$(docker image inspect -f '{{.Id}}' postgres:16-alpine)
echo "$image"
db=$(docker run --rm -d --tmpfs=/var/lib/postgresql/data:rw,size=512m -p 127.0.0.1::5432 -e POSTGRES_PASSWORD="$(openssl rand -hex 24)" "$image")
for n in $(seq 1 60); do
 if docker exec "$db" pg_isready -U postgres -h 127.0.0.1 >/dev/null; then break; fi
 sleep 1
done
sql() { docker exec -i "$db" psql -X -Aqt -v ON_ERROR_STOP=1 -U postgres -d postgres; }
for file in "$old"/design/kernel.sql "$old"/migrations/*.sql; do sql < "$file" >/dev/null; done
addr=$(docker port "$db" 5432)
case "$addr" in 127.0.0.1:*) ;; *) exit 1;; esac
export PGHOST=127.0.0.1 PGPORT=${addr##*:} PGDATABASE=postgres PGSSLMODE=disable
p1=$(openssl rand -hex 24); p2=$(openssl rand -hex 24)
sql <<SQL
CREATE ROLE oldreader LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '$p1' IN ROLE tessora_runtime;
CREATE ROLE newreader LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '$p2' IN ROLE tessora_runtime;
INSERT INTO wf.member(tenant,ns,actor,issuer,subject,role,unit) VALUES ('acme','lab','pilot','https://fixture.invalid','pilot','admin','test');
SQL
PGUSER=oldreader PGPASSWORD="$p1" ./legacy flow.yaml
snapshot() { echo "select id,digest,graph,lockfile from wf.releases order by id" |sql; }
before=$(snapshot)
test -n "$before"
echo "ALTER ROLE oldreader NOLOGIN; REVOKE tessora_runtime FROM oldreader;" |sql
test "$(echo "select count(*) from pg_stat_activity where usename='oldreader'" |sql)" = 0
for file in "$new"/migrations/01[4-9]*.sql "$new"/migrations/02*.sql "$new"/migrations/03*.sql "$new"/deploy/tenant-isolation.sql; do sql < "$file" >/dev/null; done
echo "INSERT INTO wf_security.binding VALUES ('newreader','newreader'::regrole,'acme','lab');" |sql
if PGUSER=oldreader PGPASSWORD="$p1" ./legacy flow.yaml >old.log 2>&1; then exit 1; fi
grep -q 'not permitted to log in' old.log
echo 'PASS old binary cannot reconnect after drain'
PGUSER=newreader PGPASSWORD="$p2" ./resume flow.yaml
test "$(snapshot)" = "$before"
test "$(echo "select count(*) from wf.outputs" |sql)" = 1
test "$(echo "select count(*) from wf.attempts where disposition='success'" |sql)" = 1
test "$(echo "select count(*) from wf.runs where business_key='inflight' and state='COMPLETED'" |sql)" = 1
echo "PASS releases unchanged, one successful attempt and one output"

# Disposable copy, with intentionally incorrect sharing of the current role.
# This control must reproduce the risk. Never make this a rollback procedure.
echo "CREATE DATABASE mixed TEMPLATE postgres" |sql
PGDATABASE=mixed PGUSER=newreader PGPASSWORD="$p2" ./legacy flow.yaml probe
test "$(echo "select count(*) from wf.runs where business_key='misconfigured' and state='WAITING'" | docker exec -i "$db" psql -X -Aqt -v ON_ERROR_STOP=1 -U postgres -d mixed)" = 1
test "$(echo "select count(*) from wf.runs where business_key='misconfigured'" |sql)" = 0
echo "PASS shared-login risk reproduced only in the disposable clone"
