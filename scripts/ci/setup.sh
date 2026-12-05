#!/usr/bin/env bash
# CI setup before go test: install the same pinned pdfcraft-cli the Dockerfile uses.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"

need_pkg=()
command -v curl >/dev/null 2>&1 || need_pkg+=(curl)
command -v gpg >/dev/null 2>&1 || need_pkg+=(gnupg)
if ((${#need_pkg[@]})); then
  if ! command -v apt-get >/dev/null 2>&1; then
    echo "pdfcraft setup: need ${need_pkg[*]} but apt-get is not available" >&2
    exit 1
  fi
  apt-get update -qq
  apt-get install -y -qq --no-install-recommends "${need_pkg[@]}"
fi

bash "$ROOT/scripts/ci/install-pdfcraft.sh"
command -v pdfcraft-cli >/dev/null 2>&1 || {
  echo "pdfcraft-cli missing from PATH after install" >&2
  exit 1
}
pdfcraft-cli --version
