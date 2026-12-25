#!/bin/sh
set -eu

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if ! git rev-parse --verify HEAD >/dev/null 2>&1; then
  echo "secret scan: skipped before the first commit"
  exit 0
fi

private_key='-----BEGIN [A-Z ]*'PRIVATE' KEY-----'
github_classic='gh''p_[A-Za-z0-9]{36}'
github_fine='github'_'pat_[A-Za-z0-9_]{20,}'
aws_access='AKIA[0-9A-Z]{16}'

if output="$(git grep --untracked -n -I -E \
  -e "$private_key" \
  -e "$github_classic" \
  -e "$github_fine" \
  -e "$aws_access" \
  -- . ':(exclude)scripts/check-secrets.sh' 2>&1)"; then
  echo "possible secret detected:" >&2
  printf '%s\n' "$output" >&2
  exit 1
else
  status=$?
  if [ "$status" -ne 1 ]; then
    echo "secret scan failed closed (git grep status $status):" >&2
    printf '%s\n' "$output" >&2
    exit 1
  fi
fi

echo "secret scan: ok"
