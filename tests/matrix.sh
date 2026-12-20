#!/bin/sh
set -eu
: "${TESSORA_VERIFY_ROOT:?authenticated spec directory}"
export MATRIX_MODE=${1:-full}
case "$MATRIX_MODE" in full|smoke|restart|database|broker) ;; *) exit 2;; esac
pw=$(openssl rand -hex 24)
dir=$(mktemp -d)
cid=$(docker run --rm -d -p 127.0.0.1::5432 -e POSTGRES_DB=matrix -e POSTGRES_PASSWORD="$pw" postgres:16-alpine -c max_wal_size=192MB -c wal_compression=on)
nats-server -a 127.0.0.1 -p -1 -js -sd "$dir" >"$dir/server.log" 2>&1 &
pid=$!
supervisor=
cleanup_matrix(){
 if [ -n "$supervisor" ]; then
   if [ -f "$dir/newpid" ]; then kill "$(cat "$dir/newpid")" || true; else kill "$supervisor" || true; fi
 fi
 if [ ! -f "$dir/newpid" ]; then kill "$pid" 2>/dev/null || true; fi
 wait "$pid" || true
 docker stop -t 3 "$cid" >/dev/null
 # Only the private broker directory created above.
 rm -rf -- "$dir"
}
trap cleanup_matrix EXIT
for i in $(seq 1 60); do
 if docker exec "$cid" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
 sleep 1
done
addr=$(docker port "$cid" 5432)
export MATRIX_DSN="postgres://postgres:$pw@$addr/matrix?sslmode=disable"
port=$(sed -n 's/.*Listening for client connections on 127.0.0.1:\([0-9]*\).*/\1/p' "$dir/server.log")
test -n "$port"
export MATRIX_NATS="nats://127.0.0.1:$port"
if [ "$MATRIX_MODE" = broker ]; then
 export MATRIX_CUT="$dir/cut"
 (
   trap - EXIT
   while [ ! -f "$MATRIX_CUT" ]; do sleep 0.1; done
   kill -TERM "$pid"
   sleep 1
   nats-server -a 127.0.0.1 -p "$port" -js -sd "$dir" >"$dir/restarted.log" 2>&1 &
   echo $! > "$dir/newpid"
   wait
 ) &
 supervisor=$!
fi
git rev-parse HEAD
shasum -a 256 tests/matrix.sh tests/matrix/*.go
go version
nats-server -v
docker inspect --format '{{.Image}}' "$cid"
docker info --format 'Docker {{.ServerVersion}} CPUs={{.NCPU}} memory={{.MemTotal}}'
go test -count=1 -timeout 45m -parallel 12 -v ./tests/matrix
