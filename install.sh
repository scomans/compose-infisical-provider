#!/bin/sh
# Installs infisical-compose from GitHub releases (Linux and macOS).
#
#   curl -fsSL https://raw.githubusercontent.com/scomans/compose-infisical-provider/main/install.sh | sh
#
# Environment:
#   VERSION      release tag to install, e.g. v0.1.0 (default: latest)
#   INSTALL_DIR  target directory (default: ~/.local/bin, /usr/local/bin as root)
#   REPO         GitHub repository (default: scomans/compose-infisical-provider)
#   DOWNLOAD_BASE  base URL holding the assets (overrides REPO/VERSION; for mirrors)
#
# The archive's SHA-256 is checked against the release's checksums.txt.
set -eu

REPO="${REPO:-scomans/compose-infisical-provider}"
VERSION="${VERSION:-latest}"
NAME=infisical-compose

say() { printf '%s\n' "$*" >&2; }
die() { say "error: $*"; exit 1; }

if [ -z "${INSTALL_DIR:-}" ]; then
  if [ "$(id -u)" = 0 ]; then INSTALL_DIR=/usr/local/bin; else INSTALL_DIR="$HOME/.local/bin"; fi
fi

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) die "unsupported OS $(uname -s); download a release manually from https://github.com/$REPO/releases" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) die "unsupported architecture $(uname -m)" ;;
esac

if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL --retry 3 -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -q -O "$2" "$1"; }
else
  die "curl or wget is required"
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null 2>&1; then
  sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
  die "sha256sum or shasum is required"
fi

if [ -n "${DOWNLOAD_BASE:-}" ]; then
  base="${DOWNLOAD_BASE%/}"
elif [ "$VERSION" = latest ]; then
  base="https://github.com/$REPO/releases/latest/download"
else
  base="https://github.com/$REPO/releases/download/$VERSION"
fi
asset="${NAME}_${os}_${arch}.tar.gz"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "downloading $asset ($VERSION)"
fetch "$base/$asset" "$tmp/$asset" || die "download failed: $base/$asset"
fetch "$base/checksums.txt" "$tmp/checksums.txt" || die "download failed: $base/checksums.txt"

want="$(awk -v f="$asset" '$2 == f || $2 == "*"f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || die "$asset not listed in checksums.txt"
got="$(sha256 "$tmp/$asset")"
[ "$want" = "$got" ] || die "checksum mismatch for $asset (expected $want, got $got)"

tar -xzf "$tmp/$asset" -C "$tmp" "$NAME"
mkdir -p "$INSTALL_DIR"
# Install via a temp name + rename so a running binary is never half-written.
cp "$tmp/$NAME" "$INSTALL_DIR/.$NAME.tmp"
chmod 755 "$INSTALL_DIR/.$NAME.tmp"
mv -f "$INSTALL_DIR/.$NAME.tmp" "$INSTALL_DIR/$NAME"

say "installed $("$INSTALL_DIR/$NAME" version) to $INSTALL_DIR/$NAME"

case ":$PATH:" in
  *":$INSTALL_DIR:"*) ;;
  *)
    say ""
    say "note: $INSTALL_DIR is not in your PATH. Docker Compose looks up the provider"
    say "      in PATH, so add it to your shell profile, for example:"
    say "        export PATH=\"$INSTALL_DIR:\$PATH\""
    ;;
esac
