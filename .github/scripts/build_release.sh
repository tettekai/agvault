#!/usr/bin/env bash
# 配布用のバイナリを全環境向けにビルドし、checksums.txt と一緒に dist/ へ出力する。
# 使い方: .github/scripts/build_release.sh 1.2.3
#
# 最新版の URL を固定できるよう、ファイル名にはバージョンを入れない。
set -euo pipefail

version="${1:?usage: build_release.sh <version>}"
cd "$(dirname "$0")/../.."
rm -rf dist
mkdir dist

for target in darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"
  arch="${target#*/}"
  output="dist/agvault_${os}_${arch}"
  if [ "${os}" = windows ]; then
    output="${output}.exe"
  fi
  CGO_ENABLED=0 GOOS="${os}" GOARCH="${arch}" go build -trimpath \
    -ldflags "-s -w -X github.com/tettekai/agvault/internal/cli.Version=${version}" \
    -o "${output}" .
done

cd dist
sha256sum agvault_* > checksums.txt
