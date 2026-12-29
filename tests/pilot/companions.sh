#!/bin/sh
# Companion gates. Use the same local daemon as the disposable cell pilot.
set -eu
cd "$(dirname "$0")/../.."
umask 077
export GOPROXY=off GONOPROXY=none GOWORK=off GOTOOLCHAIN=local TESSORA_TEST_TMPFS=1
unset TESSORA_TEST_CORE TESSORA_LOAD TESSORA_TEST_PREBUILT TESSORA_TEST_KIT
test "$(docker info --format '{{.ID}}')" = "$(docker --host=unix:///var/run/docker.sock info --format '{{.ID}}')"
log=$(mktemp)
trap 'rm -f "$log"' EXIT
gate() {
    profile=$1
    shift
    names=$(IFS='|'; echo "$*")
    if ! TESSORA_LOAD="$profile" sh tests/integration.sh -race -v -timeout 8m -run "^Test($names)$" >"$log" 2>&1; then
        grep -E '^(--- FAIL|FAIL|panic:)' "$log" >&2 || true
        exit 1
    fi
    if grep -q -- '--- SKIP:' "$log"; then exit 1; fi
    for name do
        test "$(grep -Fc -- "--- PASS: Test$name (" "$log")" = 1 || exit 1
    done
    echo "PASS $profile ($# named tests)"
}
gate checkpoint PureHandoff HandoffWitness HandoffEvents HandoffIncomplete HandoffPolicies HandoffWorkflow HandoffIndependentPack
sh tests/portability/run.sh
gate segments InlineLedgerEquality InlineEmpty InlineCheckpointEvidence ChainBatchRestoreRetry ChainEmptySourceRestore ChainBatch ChainBatchContenders ChainRetention ChainScope WideProofFailure
python3 -B tests/pack_kit.py "$@"
echo 'PASS companion gates 0.22 and 0.34 through 0.36'
