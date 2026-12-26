#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

if [[ -z "${FTLC:-}" ]] && ! command -v ftlc >/dev/null 2>&1; then
  FALLBACK="$HOME/.local/bin/ftlc"
  if [[ -x "$FALLBACK" ]]; then
    export FTLC="$FALLBACK"
  else
    echo "error: ftlc compiler not found (set FTLC, add ftlc to PATH, or install to ~/.local/bin/ftlc)" >&2
    exit 1
  fi
fi

echo "==> Running Kuda Stage-0 -> Stage-1 -> Stage-2 -> Stage-3 fixed-point bootstrap"
echo "    repo: $REPO_ROOT"
echo "    ftlc: ${FTLC:-$(command -v ftlc)}"

KUDA_SELFHOST_VERIFY_PARITY="${KUDA_SELFHOST_VERIFY_PARITY:-1}" \
  GOWORK=off go test -v -count=1 -timeout 180s \
  -run '^(TestDefaultCompilerSourceHasNoCSTErrors|TestSelfHostBootstrapFixedPoint)$' \
  ./selfhost
