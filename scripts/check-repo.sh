#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  if [ -n "$(git ls-files 'docs/drafts/**')" ]; then
    echo "tracked files exist under ignored docs/drafts/" >&2
    git ls-files 'docs/drafts/**' >&2
    exit 1
  fi
  if git ls-files | grep -E '(^|/)(\.env($|\.)|[^/]+\.(pem|key|p12|pfx))$' >/dev/null 2>&1; then
    echo "possible credential file is tracked" >&2
    exit 1
  fi
fi

for link in .agents/skills .claude/skills; do
  if [ ! -L "$link" ]; then
    echo "$link must be a symlink to ../.skills" >&2
    exit 1
  fi
  if [ "$(readlink "$link")" != "../.skills" ]; then
    echo "$link points to $(readlink "$link"), expected ../.skills" >&2
    exit 1
  fi
done

./scripts/check-secrets.sh

echo "repository hygiene: ok"
