#!/bin/sh
# One long run of the phase-end verification. Needs Docker and nats-server.
# Usage: sh tests/phase_end.sh throughput|mixed|traces|fairness
# The thresholds are in the tests. Each run prints its measurements.
set -eu
cd "$(dirname "$0")/.."
case "${1:?run name}" in
  throughput)
    # T35: 30 minutes, 50 tasks/s in every minute, ready-to-dispatch p95 under 2 s.
    sh tests/load.sh full ;;
  mixed)
    # 30 minutes of paced mixed work with two receiver kills.
    TESSORA_LOAD=mixed TESSORA_GOVERNANCE=1 TESSORA_DENSE_MIX=1 TESSORA_MIXED_DURATION=30m \
      sh tests/integration.sh -race -timeout 40m -v -run '^TestMixedSoak$' ;;
  traces)
    # One root of 100,000 events followed through 6,000 writes.
    TESSORA_LIVE_SCALE=1 TESSORA_LOAD=segments \
      sh tests/integration.sh -race -timeout 12m -v -run '^TestLiveFollow$' ;;
  fairness)
    # Four fixed-rate periods, about two hours.
    sh tests/fair045.sh sustained ;;
  *) echo "unknown run $1" >&2; exit 2 ;;
esac
