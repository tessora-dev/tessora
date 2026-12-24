#!/bin/sh
# Seven reports with explicit local opt-in. Use an empty evidence folder.
set -eu
umask 077
: "${TESSORA_VERIFY_ROOT:?authenticated extracted spec directory}"
overall=0
if [ "${1:-}" = --diagnose ]; then
 shift
 # Missing inputs belong to their individual suites. Diagnostics alone
 # cannot authorize release, even if all prerequisites happen to exist.
 overall=2
 echo "Diagnostic run only. Release remains blocked." >&2
else
 : "${TESSORA_BASELINE:?independent frozen directory}"
 : "${TESSORA_PARENT:?authenticated v0.5.5 ZIP}"
 : "${TESSORA_ARCHIVE:?authenticated consolidated ZIP}"
fi
if [ "$#" -ne 1 ] || [ -z "$1" ]; then
 echo "usage: tests/verify-edition.sh [--diagnose] NEW_DIRECTORY" >&2
 exit 3
fi
out=$1
mkdir -- "$out" || exit 3
dir=$(mktemp -d) || exit 3
trap 'rm -f "$dir/tessora"; rmdir "$dir"' EXIT
go build -o "$dir/tessora" ./cmd/tessora || exit 3
for suite in contracts schemas signatures histories database authority integration;do
 set --
 case "$suite" in
  contracts) set -- --baseline "${TESSORA_BASELINE:-}" --parent "${TESSORA_PARENT:-}" --archive "${TESSORA_ARCHIVE:-}" ;;
  signatures)
    set -- --parent "${TESSORA_PARENT:-}"
    if [ -n "${TESSORA_TRUST:-}${TESSORA_TRUST_SHA256:-}" ];then
      set -- "$@" --trust "${TESSORA_TRUST:-}" --trust-sha256 "${TESSORA_TRUST_SHA256:-}"
    fi ;;
  database|authority) set -- --database docker-local ;;
  histories|integration)
    set -- --sandbox docker-local
    if [ "$suite" = histories ] && [ -n "${TESSORA_SCHEDULE_CORRECTION:-}" ];then
      set -- "$@" --schedule-correction "$TESSORA_SCHEDULE_CORRECTION"
    fi ;;
 esac
 code=0
 "$dir/tessora" verify "$suite" --root "$TESSORA_VERIFY_ROOT" --report "$out/$suite.json" "$@" || code=$?
 # A corrected comparison must retain the strict failure. Treat a
 # successful process exit in this mode as an inconsistent verifier.
 if [ "$suite" = histories ] && [ -n "${TESSORA_SCHEDULE_CORRECTION:-}" ] && [ "$code" = 0 ]; then
   echo "Invalid success from corrected history verification." >&2
   code=3
 fi
 case "$code" in
  0) ;;
  2) if [ "$overall" = 0 ]; then overall=2; fi ;;
  1) if [ "$overall" != 3 ]; then overall=1; fi ;;
  *) overall=3 ;;
 esac
done
exit "$overall"
