#!/bin/sh
# Four fixed-rate measurement periods. Never treat smoke as sustained evidence.
set -eu
cd "$(dirname "$0")/.."
umask 077
case "${1:-smoke}" in
  sustained) export TESSORA_FAIR_SUSTAINED=1; timeout=135m ;;
  smoke) export TESSORA_FAIR_SUSTAINED=0; timeout=6m ;;
  *) echo "usage: sh tests/fair045.sh [smoke|sustained]" >&2; exit 2 ;;
esac
test "${TESSORA_TEST_CORE:-}" != 1
export TESSORA_LOAD=fair045
out=$(mktemp -d)
echo "Fairness evidence $out"
{
  git rev-parse HEAD
  go version
  nats-server --version
  date -u
} > "$out/run.txt"
if ! sh tests/integration.sh -parallel 2 -race -timeout "$timeout" -v -run '^TestFairLoad045$' > "$out/service.log" 2>&1; then
  tail -40 "$out/service.log"
  exit 1
fi
date -u >> "$out/run.txt"
grep -E 'phase=|binary=|published=|baseline_p99=' "$out/service.log"
# The package line lets tests/ci_gate.py attribute the result.
grep -E '^(ok  |--- PASS: TestFairLoad045 \()' "$out/service.log"
