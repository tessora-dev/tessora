#!/bin/sh
# Verify an existing internal attestation. This path never contacts a signer.
set -eu
umask 077
unset SSH_AUTH_SOCK SSH_AGENT_PID GOPRIVATE GONOPROXY
export GOPROXY=off GOTOOLCHAIN=local GOWORK=off GOENV=off
if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "usage: sh tests/verify-internal.sh NEW_DIRECTORY" >&2
  exit 3
fi
if [ -n "${TESSORA_PARENT:-}${TESSORA_BASELINE:-}${TESSORA_SCHEDULE_CORRECTION:-}" ]; then
  echo "Unset legacy inputs before candidate verification." >&2
  exit 3
fi
if [ -z "${TESSORA_ISSUER_POLICY:-}" ] || [ -z "${TESSORA_ISSUER_POLICY_SHA256:-}" ] ||
   [ -z "${TESSORA_VERIFY_ROOT:-}" ] || [ -z "${TESSORA_ARCHIVE:-}" ] ||
   [ -z "${TESSORA_TRUST:-}" ] || [ -z "${TESSORA_TRUST_SHA256:-}" ] ||
   [ -z "${TESSORA_ISSUER_KEY:-}" ] || [ -z "${TESSORA_ATTESTATION:-}" ]; then
  echo "BLOCKED: missing internal issuer or candidate inputs" >&2
  exit 2
fi
dir=$(mktemp -d) || exit 3
trap 'rm -f "$dir/issuer"; rmdir "$dir"' EXIT
go build -o "$dir/issuer" ./cmd/tessora-issuer || exit 3
check_current_issuer() {
  "$dir/issuer" verify --root "$TESSORA_VERIFY_ROOT" --archive "$TESSORA_ARCHIVE" \
    --candidate profiles/edition-0.6.2 --trust "$TESSORA_TRUST" \
    --trust-sha256 "$TESSORA_TRUST_SHA256" --policy "$TESSORA_ISSUER_POLICY" \
    --policy-sha256 "$TESSORA_ISSUER_POLICY_SHA256" --issuer-key "$TESSORA_ISSUER_KEY" \
    --attestation "$TESSORA_ATTESTATION"
}
check_current_issuer
sh tests/verify-edition.sh --candidate "$1"
check_current_issuer
echo "Internal checks passed. Publication still requires owner approval." >&2
