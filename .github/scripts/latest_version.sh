#!/usr/bin/env bash
# CHANGELOG.md で一番上にあるリリース済みの見出し（## [X.Y.Z]）のバージョンを出力する。無ければ失敗する。
set -euo pipefail

cd "$(dirname "$0")/../.."
version="$(sed -nE 's/^## \[([0-9]+\.[0-9]+\.[0-9]+)\].*/\1/p' CHANGELOG.md | sed -n 1p)"
if [ -z "${version}" ]; then
  echo "CHANGELOG.md has no released version" >&2
  exit 1
fi
printf '%s\n' "${version}"
