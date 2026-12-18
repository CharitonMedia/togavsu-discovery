#!/usr/bin/env bash
# Extra CI checks after go test.
set -euo pipefail
test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }
# Stamping is pure Go: the module binary must build with cgo off.
CGO_ENABLED=0 go build -o /dev/null ./cmd/discovery
