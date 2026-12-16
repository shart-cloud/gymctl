#!/usr/bin/env bash
# Run from a checkout with the Ghostty build dependencies installed.
set -euo pipefail
cd "$(dirname "$0")/.."
make build-ghostty
mkdir -p docs/media
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
ln -s "$PWD/build/gymctl-ghostty" "$scratch/gymctl"
ln -s "$PWD/demos/fixtures/log-coach.py" "$scratch/claude"
mkdir -p "$scratch/.gym"
printf 'agent:\n  backend: claude\n' > "$scratch/.gym/config.yaml"
export PATH="$scratch:$PATH"
export DEMO_HOME="$scratch"
export SHELL=/bin/bash
unset NO_COLOR GYMCTL_TASKS_DIRS GYMCTL_TASKS_DIR
export COLORTERM=truecolor
touch "$scratch/.hushlogin"
echo "PS1='gym ❯ '" > "$scratch/.bashrc"
HOME="$scratch" gymctl create pack log-basics --dir "$scratch" >/dev/null
HOME="$scratch" gymctl pack add "$scratch/log-basics"
if [[ $# == 0 ]]; then set -- demos/readme/*.tape; fi
for tape in "$@"; do
  name=$(basename "$tape" .tape)
  if [[ "$name" == home ]]; then python3 demos/fixtures/home-history.py; fi
  ./scripts/record-demos.sh "$tape"
  gif2webp -quiet "demos/out/$name.gif" -o "docs/media/$name.webp"
done
