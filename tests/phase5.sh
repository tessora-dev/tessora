#!/bin/sh
# Run both frozen scenarios independently. Their IDs and signatures overlap.
set -eu
: "${TESSORA_VERIFY_ROOT:?use the authenticated spec folder}"
: "${TESSORA_TEST_CHROME:?provide the local Chromium or Chrome executable}"
TESSORA_RESEARCH= tests/m2.sh
TESSORA_RESEARCH=approved tests/m2.sh
TESSORA_RESEARCH=revoked tests/m2.sh
go test -race -count=1 -v ./internal/floweditor
