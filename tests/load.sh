#!/bin/sh
set -eu
export TESSORA_LOAD=${1:-full}
case "$TESSORA_LOAD" in full|smoke) ;; *) exit 2;; esac
go version
nats-server -v
docker info --format 'Docker {{.ServerVersion}} CPUs={{.NCPU}} memory={{.MemTotal}}'
tests/integration.sh -timeout 40m -v -run '^TestT35$'
