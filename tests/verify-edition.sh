#!/bin/sh
# Seven reports with explicit local opt-in. Use an empty evidence folder.
set -eu
: "${TESSORA_VERIFY_ROOT:?authenticated extracted spec directory}"
: "${TESSORA_BASELINE:?independent frozen directory}"
: "${TESSORA_PARENT:?authenticated v0.5.5 ZIP}"
: "${TESSORA_ARCHIVE:?authenticated consolidated ZIP}"
out=${1:?new report directory}
mkdir "$out"
dir=$(mktemp -d)
trap 'rm -f "$dir/tessora"; rmdir "$dir"' EXIT
go build -o "$dir/tessora" ./cmd/tessora
overall=0
for suite in contracts schemas signatures histories database authority integration;do
 set --
 case "$suite" in
  contracts) set -- --baseline "$TESSORA_BASELINE" --parent "$TESSORA_PARENT" --archive "$TESSORA_ARCHIVE" ;;
  signatures)
    if [ -n "${TESSORA_TRUST:-}" ];then
      set -- --trust "$TESSORA_TRUST" --trust-sha256 "${TESSORA_TRUST_SHA256:?independent key pin}"
    fi ;;
  database|authority) set -- --database docker-local ;;
  histories|integration) set -- --sandbox docker-local ;;
 esac
 code=0
 "$dir/tessora" verify "$suite" --root "$TESSORA_VERIFY_ROOT" --report "$out/$suite.json" "$@" || code=$?
 case "$code" in
  0) ;;
  2) if [ "$overall" = 0 ]; then overall=2; fi ;;
  1) if [ "$overall" != 3 ]; then overall=1; fi ;;
  *) overall=3 ;;
 esac
done
exit "$overall"
