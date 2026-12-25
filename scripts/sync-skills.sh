#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

case "${1:-}" in
  --list)
    find .skills -mindepth 1 -maxdepth 1 -type d -print | sed 's#^.*/##' | sort
    exit 0
    ;;
  -h|--help)
    sed -n '1,8p' "$0"
    exit 0
    ;;
  "")
    ;;
  *)
    echo "usage: scripts/sync-skills.sh [--list|--help]" >&2
    exit 2
    ;;
esac

ensure_link() {
  link="$1"
  target="$2"
  parent="$(dirname "$link")"
  mkdir -p "$parent"
  if [ -L "$link" ]; then
    if [ "$(readlink "$link")" = "$target" ]; then
      echo "OK $link -> $target"
      return 0
    fi
    ln -sfn "$target" "$link"
    echo "REPAIRED $link -> $target"
    return 0
  fi
  if [ -e "$link" ]; then
    echo "ERROR $link exists and is not a symlink" >&2
    return 1
  fi
  ln -s "$target" "$link"
  echo "CREATED $link -> $target"
}

ensure_link .agents/skills ../.skills
ensure_link .claude/skills ../.skills
