#!/bin/sh
# Run in a trusted, exclusive checkout with a local Docker daemon.
set -eu
umask 077
cd "$(dirname "$0")/../.."
export GOWORK=off GOPROXY=off GONOPROXY=none GOTOOLCHAIN=local
rev=$(git rev-parse HEAD)
check_source() {
    state=$(git status --porcelain --untracked-files=all)
    if [ -n "$state" ] || [ "$(git rev-parse HEAD)" != "$rev" ]; then
        echo "Run from a clean, stationary checkout" >&2
        exit 1
    fi
}
check_source
command -v nats-server >/dev/null
command -v openssl >/dev/null
docker image inspect --format '{{.Id}}' postgres:16-alpine chrislusf/seaweedfs:3.96
python3 -B tests/pilot/run.py
check_source
sh tests/pilot/companions.sh "$@"
check_source
echo "PASS 0.37.0 pilot $rev"
