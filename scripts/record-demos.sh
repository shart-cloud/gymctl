#!/usr/bin/env bash
# record-demos.sh — Render TUI animations (GIF/MP4) & PNG screenshots via Charm VHS.
# Auto-discovers system Chrome/Chromium or Playwright's cached Chromium binary.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$REPO_ROOT"

mkdir -p demos/out

if ! command -v vhs >/dev/null 2>&1; then
  echo "vhs not found. Install from https://github.com/charmbracelet/vhs" >&2
  exit 1
fi

# Auto-locate Chromium if not already on PATH (e.g. Playwright cache on WSL/Linux).
if ! command -v chromium >/dev/null 2>&1 && ! command -v google-chrome >/dev/null 2>&1; then
  PW_CHROME="$(find "$HOME/.cache/ms-playwright" -maxdepth 3 -type f -name chrome 2>/dev/null | head -n 1 || true)"
  if [ -n "$PW_CHROME" ]; then
    SHIM_DIR="$(mktemp -d)"
    trap 'rm -rf "$SHIM_DIR"' EXIT
    ln -sf "$PW_CHROME" "$SHIM_DIR/chromium"
    export PATH="$SHIM_DIR:$PATH"
  fi
fi

export VHS_NO_SANDBOX=true

if [ "$#" -gt 0 ]; then
  TAPES=("$@")
else
  TAPES=(demos/*.tape)
fi

for tape in "${TAPES[@]}"; do
  echo "Recording $tape..."
  vhs "$tape"
done

ls -lh demos/out/
