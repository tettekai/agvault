#!/usr/bin/env bash
# CHANGELOG.md から、指定したバージョンの本文を取り出す。見出しか本文が無ければ失敗する。
# 使い方: .github/scripts/changelog_section.sh 1.2.3
set -euo pipefail

version="${1:?usage: changelog_section.sh <version>}"
cd "$(dirname "$0")/../.."
section="$(awk -v heading="## [${version}]" '
  index($0, "## [") == 1 { found = (index($0, heading) == 1); next }
  found { print }
' CHANGELOG.md)"
if [ -z "${section//[[:space:]]/}" ]; then
  echo "CHANGELOG.md has no entries for ${version}" >&2
  exit 1
fi
printf '%s\n' "${section}"
