#!/bin/sh
# No parent workspace, no internal imports and no dependency downloads.
set -eu
export GOWORK=off GOTOOLCHAIN=local GOPROXY=off GONOPROXY=none
root=$(pwd)
out=$1
mkdir "$out"
cp examples/inspection/main.go "$out/"
cp go.sum "$out/"
go build -o "$out/tessora" ./cmd/tessora
(
 cd "$out"
 go mod init developer.invalid/inspection
 go mod edit -require=example.com/tessora@v0.0.0 -replace="example.com/tessora=$root"
 go build -mod=mod -o inspection .
 ./inspection > pack.json
)
export TESSORA_PACK_FILE="$out/pack.json" TESSORA_DOMAIN_PACK=inspection@1.0.0
TESSORA_PACK_SHA256=$(shasum -a 256 "$out/pack.json" | cut -d' ' -f1)
export TESSORA_PACK_SHA256
"$out/tessora" validate examples/inspection/check.yaml
if TESSORA_PACK_SHA256=invalid "$out/tessora" validate examples/inspection/check.yaml; then exit 1; fi
