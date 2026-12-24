#!/usr/bin/env bash
# Run from repository root. Compare against a commit, never a floating remote ref in CI.
set -euo pipefail
base=${1:-origin/main}
root=$(git rev-parse --show-toplevel)
cd "$root"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# Check the base schema using this branch's module and compatibility policy.
git archive "$base" shared/api | tar -x -C "$tmp"
cp shared/api/buf.yaml "$tmp/shared/api/"
(
  cd shared/api
  buf lint
  buf breaking --against "$tmp/shared/api"
)

# Regenerate in isolation to detect obsolete and untracked files without
# overwriting local edits or relying on a populated build cache.
mkdir "$tmp/generated"
cp -R shared/api "$tmp/generated/api"
mkdir -p "$tmp/generated/pkg/go" "$tmp/generated/pkg/py"
mkdir -p "$tmp/build"
mv "$tmp/generated" "$tmp/build/shared"
make -s -C "$tmp/build" -f "$root/Makefile" LOCAL_BIN="$root/bin" generate
for lang in go py; do
  diff -ru --exclude=__pycache__ --exclude=__init__.py "shared/pkg/$lang" "$tmp/build/shared/pkg/$lang"
done
