#!/bin/sh
# Disposable local fixture only. No registry, external credentials or outbound network.
set -eu
export GOFLAGS=-p=4 GOWORK=off GOPROXY=off GONOPROXY=none GOTOOLCHAIN=local
dir=$(mktemp -d)
tag="tessora-pure-test-$(openssl rand -hex 12)"
cleanup_pack() {
  docker image rm "$tag" >/dev/null 2>&1 || :
  rm -f "$dir/task" "$dir/Dockerfile" "$dir/gateway"
  rmdir "$dir"
}
trap cleanup_pack EXIT
CGO_ENABLED=0 GOOS=linux go build -trimpath -o "$dir/task" ./examples/inspection/isolated
# The scratch image runs as 65534 even with a restrictive builder umask.
chmod 0555 "$dir/task"
cp examples/inspection/isolated/Dockerfile "$dir/"
docker build --network=none --pull=false -q -t "$tag" "$dir" -f "$dir/Dockerfile"
go build -o "$dir/gateway" ./cmd/pack-worker
export TESSORA_TEST_IMAGE=$(docker image inspect --format '{{.Id}}' "$tag")
export TESSORA_TEST_GATEWAY="$dir/gateway"
test -n "$TESSORA_TEST_IMAGE"
go test -count=1 -race -v ./internal/packrunner
TESSORA_TEST_CORE=1 TESSORA_TEST_TMPFS=1 TESSORA_LOAD=target sh tests/integration.sh -race -v -run '^TestSignedPack$'
