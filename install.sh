#!/bin/sh
# Copyright (c) 2026 muxd.sh by Bata Labs
# SPDX-License-Identifier: MIT

# muxd installer — curl -fsSL https://raw.githubusercontent.com/batalabs/muxd/main/install.sh | sh
set -e

REPO="batalabs/muxd"
INSTALL_DIR="${MUXD_INSTALL_DIR:-/usr/local/bin}"

# Detect OS
OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$OS" in
  linux)  OS="linux" ;;
  darwin) OS="darwin" ;;
  mingw*|msys*|cygwin*) OS="windows" ;;
  *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac

# Detect arch
ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64)  ARCH="amd64" ;;
  aarch64|arm64)  ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

# Determine binary suffix
SUFFIX="${OS}-${ARCH}"
if [ "$OS" = "windows" ]; then
  SUFFIX="${SUFFIX}.exe"
fi

# Get latest version if not specified
VERSION="${MUXD_VERSION:-latest}"
if [ "$VERSION" = "latest" ]; then
  VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | grep '"tag_name"' | cut -d'"' -f4)"
  if [ -z "$VERSION" ]; then
    echo "Failed to fetch latest version" >&2
    exit 1
  fi
else
  # muxd release tags are v-prefixed. Normalize a bare semver like '0.53.2'
  # so the asset URL actually resolves.
  case "$VERSION" in
    v*) ;;
    [0-9]*)
      echo "Note: MUXD_VERSION='${VERSION}' has no 'v' prefix; using 'v${VERSION}'."
      VERSION="v${VERSION}"
      ;;
  esac
fi

BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
BINARIES="muxd"

# Pick an elevation helper. If the user is already root we don't need one.
# If neither sudo nor doas is available and we're not root, fall back to a
# user-local install dir instead of erroring out — common in minimal
# containers and CI images.
SUDO=""
if [ "$(id -u)" -ne 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    SUDO="sudo"
  elif command -v doas >/dev/null 2>&1; then
    SUDO="doas"
  fi
fi

# Does the chosen install dir (or its parent, when the dir is missing) need
# elevation to write to?
parent_dir="$(dirname "$INSTALL_DIR")"
need_elev=0
if [ -d "$INSTALL_DIR" ]; then
  [ -w "$INSTALL_DIR" ] || need_elev=1
else
  [ -w "$parent_dir" ] || need_elev=1
fi

if [ "$need_elev" = "1" ] && [ -z "$SUDO" ]; then
  INSTALL_DIR="${HOME}/.local/bin"
  need_elev=0
  echo "No sudo/doas available; installing to ${INSTALL_DIR} instead."
  case ":$PATH:" in
    *":$INSTALL_DIR:"*) ;;
    *)
      echo ""
      echo "Note: ${INSTALL_DIR} is not in your PATH. Add this to your shell rc:"
      echo "  export PATH=\"\$HOME/.local/bin:\$PATH\""
      echo ""
      ;;
  esac
fi

echo "Installing muxd ${VERSION} (${OS}/${ARCH})..."

# Create install directory (with elevation if required).
if [ ! -d "$INSTALL_DIR" ]; then
  if [ "$need_elev" = "1" ]; then
    $SUDO mkdir -p "$INSTALL_DIR"
  else
    mkdir -p "$INSTALL_DIR"
  fi
fi

for BIN in $BINARIES; do
  URL="${BASE_URL}/${BIN}-${SUFFIX}"
  DEST="${INSTALL_DIR}/${BIN}"

  echo "  downloading ${BIN}..."
  TMP="$(mktemp)"
  if ! curl -fsSL "$URL" -o "$TMP"; then
    echo "Failed to download: $URL" >&2
    echo "If MUXD_VERSION is set, verify it matches a real release tag." >&2
    rm -f "$TMP"
    exit 1
  fi
  chmod +x "$TMP"

  if [ "$need_elev" = "1" ]; then
    $SUDO mv "$TMP" "$DEST"
  else
    mv "$TMP" "$DEST"
  fi
done

echo ""
echo "muxd ${VERSION} installed successfully!"
echo ""
echo "Installed: ${BINARIES}"
echo ""
echo "Quick start:"
echo "  muxd                  # choose a Hub and open the terminal"
echo "  muxd dashboard        # open the local dashboard"
