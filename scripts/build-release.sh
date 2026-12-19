#!/bin/sh
# Cross-compiles infisical-compose and packages release archives into dist/.
# Used by the release workflow; runs the same way locally.
#
#   scripts/build-release.sh v0.1.0
#
# Asset names carry no version, so the installer can use
# https://github.com/<repo>/releases/latest/download/<asset>.
set -eu

VERSION="${1:-dev}"
TARGETS="${TARGETS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64}"
NAME=infisical-compose

cd "$(dirname "$0")/.."
rm -rf dist
mkdir -p dist

for target in $TARGETS; do
  os="${target%/*}"
  arch="${target#*/}"
  ext=""
  [ "$os" = windows ] && ext=".exe"
  work="dist/${NAME}_${os}_${arch}"
  mkdir -p "$work"

  echo "building $os/$arch"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o "$work/${NAME}${ext}" .
  cp README.md "$work/"

  if [ "$os" = windows ]; then
    (cd "$work" && zip -q -9 "../${NAME}_${os}_${arch}.zip" "${NAME}${ext}" README.md)
  else
    tar -C "$work" -czf "dist/${NAME}_${os}_${arch}.tar.gz" "${NAME}" README.md
  fi
  rm -rf "$work"
done

(cd dist && sha256sum ./*.tar.gz ./*.zip 2>/dev/null | sed 's# \./# #' > checksums.txt)
ls -l dist
