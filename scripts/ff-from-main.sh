#!/usr/bin/env bash
# Copies the ffmpeg binaries from the main checkout into this git worktree. Git does not
# track them, so a new worktree has none, and go:embed does not accept a symbolic link.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
MAIN="$(cd "$(git -C "$ROOT" rev-parse --path-format=absolute --git-common-dir)/.." && pwd -P)"
if [ "$MAIN" = "$ROOT" ]; then
  echo "this is the main checkout: run ./scripts/build-ff.sh" >&2
  exit 1
fi

shopt -s nullglob
SRC=("$MAIN"/internal/ff/bin/ffmpeg_*)
if [ ${#SRC[@]} -eq 0 ]; then
  echo "no ffmpeg binary in $MAIN/internal/ff/bin: run ./scripts/build-ff.sh in $MAIN" >&2
  exit 1
fi
mkdir -p "$ROOT/internal/ff/bin"
cp "${SRC[@]}" "$ROOT/internal/ff/bin/"
ls -lh "$ROOT/internal/ff/bin"
