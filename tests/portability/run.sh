#!/bin/sh
# Execute only the portability scenarios with disposable integration services.
set -eu
cd "$(dirname "$0")/../.."
umask 077
unset TESSORA_LOAD TESSORA_TEST_CORE PORTABILITY_CHILD
export TESSORA_TEST_TMPFS=1 GOWORK=off GOPROXY=off GOTOOLCHAIN=local
log=$(mktemp)
trap 'rm -f "$log"' EXIT
# With TESSORA_LOAD unset integration.sh runs go test -race -count=1.
if ! sh tests/integration.sh -v -timeout 5m -run '^TestPortability$' >"$log" 2>&1; then
    grep -E '(FAIL|panic:|portability.*\.go:|^# |^=== RUN.*Portability)' "$log" >&2 || true
    exit 1
fi
grep -E '(Portability|portability.*\.go:)' "$log"
if grep -q -- '--- SKIP: TestPortability' "$log"; then
    echo "Portability coverage incomplete" >&2
    exit 1
fi
for path in reserved written agent/held agent/done agent/tool agent/revoked agent/exhausted \
    promotion/artifact promotion/destination promotion/generation promotion/revoke promotion/rollback \
    promotion/intervening promotion/aba promotion/race; do
    test "$(grep -Fc -- "--- PASS: TestPortability/$path (" "$log")" = 1 || {
        echo "Missing or duplicate portability result for $path" >&2
        exit 1
    }
done
echo 'PASS 15 portability scenarios without skips'
