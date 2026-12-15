#!/bin/sh
set -eu
psql -v ON_ERROR_STOP=1 --username postgres --set=secret="$(cat /dbinit/scheduler)" <<'SQL'
CREATE ROLE scheduler LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD :'secret' IN ROLE tessora_runtime;
SQL
