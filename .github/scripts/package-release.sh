#!/usr/bin/env bash
# Run from the repository root with the staged binary directory and output directory.
set -euo pipefail

stage=$1
dist=$(cd "$2" && pwd)
name=$(basename "$stage")

cp README.md LICENSE CHANGELOG.md go.mod "$stage/"
cp -R docs "$stage/"

# The guides ship offline, but source and lint configuration live in the repository.
source_url="https://github.com/$GITHUB_REPOSITORY/blob/$GITHUB_SHA"
for guide in docs/ARCHITECTURE.md docs/DEVELOPMENT.md; do
  sed -E "s@\(\.\./(main\.go|internal/[^)]+\.go|\.golangci\.yaml)\)@($source_url/\1)@g" \
    "$guide" > "$stage/$guide"
done

if [[ -f "$stage/rabbit.exe" ]]; then
  (cd "$(dirname "$stage")" && zip -qr "$dist/$name.zip" "$name")
else
  tar -czf "$dist/$name.tar.gz" -C "$(dirname "$stage")" "$name"
fi
