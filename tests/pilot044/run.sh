#!/bin/sh
# Disposable PostgreSQL and SeaweedFS, two loopback NATS servers, no live accounts.
set -eu
cd "$(dirname "$0")/../.."
umask 077
command -v nats-server >/dev/null
python3 -B -m unittest discover -s tests/pilot044
report_dir=$(mktemp -d)
echo "Pilot evidence directory $report_dir"
export TESSORA_LOAD=pilot044 TESSORA_PILOT_REPORT="$report_dir/roots.json"
export TESSORA_PILOT_BATCH="${TESSORA_PILOT_BATCH:-4}"
export TESSORA_PILOT_ROUNDS="${TESSORA_PILOT_ROUNDS:-2}"
{
  git rev-parse HEAD
  go version
  nats-server --version
  echo "pilot044 batch=$TESSORA_PILOT_BATCH rounds=$TESSORA_PILOT_ROUNDS"
  date -u '+start %Y-%m-%dT%H:%M:%SZ'
} > "$report_dir/run.txt"
sh tests/integration.sh -race -parallel 2 -v -timeout 6m -run '^TestPilot044$' > "$report_dir/service.log" 2>&1 || {
  tail -40 "$report_dir/service.log"
  exit 1
}
# The package line lets tests/ci_gate.py attribute the result.
grep -E '^(ok  |--- PASS: TestPilot044 \()' "$report_dir/service.log"
python3 -B tests/pilot044/audit044.py "$TESSORA_PILOT_REPORT" "$TESSORA_PILOT_BATCH" "$TESSORA_PILOT_ROUNDS" > "$report_dir/summary.json"
date -u '+finish %Y-%m-%dT%H:%M:%SZ' >> "$report_dir/run.txt"
cat "$report_dir/summary.json"
