#!/bin/sh
# Seven reports with explicit local opt-in. Use an empty evidence folder.
set -eu
umask 077
: "${TESSORA_VERIFY_ROOT:?authenticated extracted spec directory}"
overall=0
candidate=
flag=--candidate
if [ "${1:-}" = --candidate ] || [ "${1:-}" = --edition-063 ]; then
 flag=$1
 shift
 candidate=profiles/edition-0.6.2
 if [ "$flag" = --edition-063 ]; then candidate=profiles/edition-0.6.3; fi
 if [ -n "${TESSORA_SCHEDULE_CORRECTION:-}${TESSORA_BASELINE:-}${TESSORA_PARENT:-}" ]; then
   echo "Unset legacy inputs and schedule correction for candidate editions." >&2
   exit 3
 fi
elif [ "${1:-}" = --diagnose ]; then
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
 echo "usage: tests/verify-edition.sh [--diagnose|--candidate|--edition-063] NEW_DIRECTORY" >&2
 exit 3
fi
out=$1
mkdir -- "$out" || exit 3
dir=$(mktemp -d) || exit 3
trap 'rm -f "$dir/tessora"; rmdir "$dir"' EXIT
go build -o "$dir/tessora" ./cmd/tessora || exit 3
if [ -n "$candidate" ]; then
 for check in parity client; do
   code=0
   if [ "$check" = parity ]; then
     python3 -B tests/parity.py --profile legacy-supported-v2 || code=$?
   else
     cmp "$candidate/client.openapi.json" profiles/legacy-supported-v2.openapi.json || code=$?
   fi
   case "$code" in 0) ;; 1) exit 1 ;; *) exit 3 ;; esac
 done
fi
for suite in contracts schemas signatures histories database authority integration;do
 set --
 case "$suite" in
  contracts)
    set -- --archive "${TESSORA_ARCHIVE:-}"
    if [ -z "$candidate" ]; then set -- "$@" --baseline "${TESSORA_BASELINE:-}" --parent "${TESSORA_PARENT:-}"; fi ;;
  signatures)
    if [ -z "$candidate" ]; then
      set -- --parent "${TESSORA_PARENT:-}"
    else
      set -- --issuer-key "${TESSORA_ISSUER_KEY:-}" --attestation "${TESSORA_ATTESTATION:-}"
    fi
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
 if [ -n "$candidate" ]; then set -- "$@" "$flag" "$candidate"; fi
 code=0
 "$dir/tessora" verify "$suite" --root "$TESSORA_VERIFY_ROOT" --report "$out/$suite.json" "$@" || code=$?
 # A corrected comparison must retain the strict failure. Treat a
 # successful process exit in this mode as an inconsistent verifier.
 if [ "$suite" = histories ] && [ -n "${TESSORA_SCHEDULE_CORRECTION:-}" ] && [ "$code" = 0 ]; then
   echo "Invalid success from corrected history verification." >&2
   code=3
 fi
 if [ "$suite" = signatures ] && [ -n "$candidate" ] && [ "$code" = 0 ]; then
   if [ -z "${TESSORA_TRUST:-}" ] || [ -z "${TESSORA_TRUST_SHA256:-}" ] || [ -z "${TESSORA_ISSUER_KEY:-}" ] || [ -z "${TESSORA_ATTESTATION:-}" ]; then
     echo "Invalid candidate success without all issuer inputs." >&2
     code=3
   fi
 fi
 case "$code" in
  0) ;;
  2) if [ "$overall" = 0 ]; then overall=2; fi ;;
  1) if [ "$overall" != 3 ]; then overall=1; fi ;;
  *) overall=3 ;;
 esac
done
exit "$overall"
