#!/bin/sh
# One CI suite. Its output is the log that tests/ci_gate.py reads.
# Usage: sh tests/ci_suite.sh NAME. Needs Docker, nats-server and, for services,
# TESSORA_TEST_CHROME. The deployed suite also needs Linux and root or sudo.
set -eu
cd "$(dirname "$0")/.."
transport=example.com/tessora/internal/transport
lab() {
  sh tests/integration.sh -v "$@"
}
case "${1:?suite name}" in
  services)
    TESSORA_TEST_PACKAGES=$(go list ./... | grep -vx "$transport" | tr '\n' ' ')
    export TESSORA_TEST_PACKAGES
    archive=$(mktemp -d)
    trap 'rm -rf -- "$archive"' EXIT
    python3 -B tests/spec_archive.py "$archive/v0.6.1.zip"
    TESSORA_ARCHIVE="$archive/v0.6.1.zip" lab -timeout 20m ;;
  transport-*)
    # transport-I-N
    part=${1#transport-}
    export TESSORA_TEST_PACKAGES=./internal/transport
    pattern=$(python3 -B tests/ci_gate.py shard "${part%-*}" "${part#*-}" internal/transport)
    lab -timeout 20m -run "$pattern" ;;
  packs)
    python3 -B tests/core_profile.py
    TESSORA_TEST_CORE=1 TESSORA_LOAD=target lab -run '^TestIndependentPack$'
    sh tests/upgrade_015.sh
    sh tests/signed-pack.sh ;;
  pilots)
    sh tests/pilot044/run.sh
    TESSORA_PILOT_FAIR=1 sh tests/pilot044/run.sh
    sh tests/fair045.sh smoke ;;
  kits)
    python3 -B tests/pack_kit.py
    python3 -B tests/developer047/preview.py sample ;;
  recovery)
    python3 -B tests/recovery046/handoff.py run
    TESSORA_LOAD=checkpoint lab -race -timeout 8m -run '^Test(PureHandoff|Handoff.*)$'
    TESSORA_LOAD=segments lab -race -timeout 8m -run '^TestLiveFork$'
    sh tests/restore.sh ;;
  matrix-*)
    sh tests/matrix.sh "${1#matrix-}" ;;
  load)
    sh tests/load.sh smoke
    TESSORA_LOAD=mixed TESSORA_MIXED_DURATION=60s lab -race -timeout 4m -run '^TestMixedSoak$'
    TESSORA_TRIGGER_SOAK=1 TESSORA_LOAD=target lab -race -timeout 4m -run '^TestTriggerSoak$'
    TESSORA_DISTRIBUTED=1 TESSORA_LOAD=target lab -race -timeout 6m -run '^TestDistributedLoad$'
    TESSORA_TRAFFIC_SCALE=1 TESSORA_LOAD=segments lab -race -timeout 12m -run '^TestTraffic043Scale$' ;;
  scale)
    TESSORA_LIVE_LARGE=1 TESSORA_LOAD=segments lab -timeout 6m -run '^Test(LiveLargeCancel|WideHistory)$'
    TESSORA_DENSE_SCALE=1 TESSORA_CHAIN_SCALE=1 TESSORA_LOAD=segments lab -race -timeout 20m -run '^Test(Dense|Chain)Scale$'
    TESSORA_UPGRADE_SCALE=1 TESSORA_LOAD=segments lab -timeout 22m -run '^TestUpgrade04[12]Capacity$' ;;
  deployed)
    # deploy/kubernetes as an operator would configure it, on one real cluster.
    go test -v -count=1 ./cmd/control ./internal/workload ./internal/domainpack
    # The build of the core alone, which the cell below starts on.
    go test -v -count=1 -tags core ./cmd/control
    python3 -B tests/staging/deployed.py ;;
  *) echo "unknown suite $1" >&2; exit 2 ;;
esac
