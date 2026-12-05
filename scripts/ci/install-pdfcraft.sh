#!/usr/bin/env bash
# Install pinned, signature-verified pdfcraft-cli for CI and local test runs.
# Version and signing-key fingerprint come from scripts/ci/pdfcraft.env.
# The public key is the committed scripts/ci/pdfcraft-release-key.asc (not downloaded).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
# shellcheck source=pdfcraft.env
. "$ROOT/scripts/ci/pdfcraft.env"
: "${PDFCRAFT_VERSION:?pdfcraft.env must set PDFCRAFT_VERSION}"
: "${PDFCRAFT_KEY_FPR:?pdfcraft.env must set PDFCRAFT_KEY_FPR}"

KEY_FILE="$ROOT/scripts/ci/pdfcraft-release-key.asc"
if [[ ! -f "$KEY_FILE" ]]; then
  echo "pdfcraft: missing committed release key at $KEY_FILE" >&2
  exit 1
fi

PREFIX="${PDFCRAFT_PREFIX:-/usr/local}"
WORKDIR="$(mktemp -d "${TMPDIR:-/tmp}/pdfcraft-install.XXXXXX")"
cleanup() { rm -rf "$WORKDIR"; }
trap cleanup EXIT

BASE="https://github.com/storytold/pdfcraft/releases/download/v${PDFCRAFT_VERSION}"
curl -fsSL -o "$WORKDIR/pdfcraft-cli.tar.gz" "$BASE/pdfcraft-cli-${PDFCRAFT_VERSION}-linux-x86_64.tar.gz"
curl -fsSL -o "$WORKDIR/pdfcraft-cli.tar.gz.asc" "$BASE/pdfcraft-cli-${PDFCRAFT_VERSION}-linux-x86_64.tar.gz.asc"

GNUPGHOME="$WORKDIR/gnupg"
mkdir -m 700 "$GNUPGHOME"
export GNUPGHOME
gpg --batch --import "$KEY_FILE"
PRIMARY_COUNT="$(gpg --batch --with-colons --list-keys | awk -F: '/^pub:/ {c++} END {print c+0}')"
if [[ "$PRIMARY_COUNT" != "1" ]]; then
  echo "pdfcraft: key file must contain exactly one primary key, got $PRIMARY_COUNT" >&2
  exit 1
fi
FPR="$(gpg --batch --with-colons --list-keys --with-fingerprint | awk -F: '/^fpr:/ {print $10; exit}')"
if [[ "$FPR" != "$PDFCRAFT_KEY_FPR" ]]; then
  echo "pdfcraft signing key fingerprint mismatch: got $FPR want $PDFCRAFT_KEY_FPR" >&2
  exit 1
fi
STATUS="$(gpg --batch --status-fd 1 --verify "$WORKDIR/pdfcraft-cli.tar.gz.asc" "$WORKDIR/pdfcraft-cli.tar.gz" 2>/dev/null || true)"
# VALIDSIG fields: signer fpr … [primary_key_fpr]. Subkey signatures put the primary last.
VALID_PRIMARY="$(awk '/^\[GNUPG:\] VALIDSIG / {print $NF; exit}' <<<"$STATUS")"
if [[ "$VALID_PRIMARY" != "$PDFCRAFT_KEY_FPR" ]]; then
  echo "pdfcraft: VALIDSIG primary fingerprint mismatch: got ${VALID_PRIMARY:-none} want $PDFCRAFT_KEY_FPR" >&2
  echo "$STATUS" >&2
  exit 1
fi
tar -xzf "$WORKDIR/pdfcraft-cli.tar.gz" -C "$WORKDIR"
install -m 755 "$WORKDIR/pdfcraft-cli-${PDFCRAFT_VERSION}-linux-x86_64/pdfcraft-cli" "$PREFIX/bin/pdfcraft-cli"
"$PREFIX/bin/pdfcraft-cli" --version
