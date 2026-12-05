#!/usr/bin/env bash
# Extra CI checks after go test. PdfCraft is installed by scripts/ci/setup.sh.
set -euo pipefail
if ! command -v pdfcraft-cli >/dev/null 2>&1; then
  echo "pdfcraft-cli missing on PATH; scripts/ci/setup.sh must run before tests" >&2
  exit 1
fi
pdfcraft-cli --version
test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }
