#!/bin/bash
set -e

# Colors
GREEN='\033[0;32m'
BLUE='\033[0;34m'
RED='\033[0;31m'
NC='\033[0m'

REPO="arustagi101/mcplexor"
BINARY_NAME="mcplexor"
ORIG_DIR=$(pwd)
USER_INSTALL_DIR="${INSTALL_DIR:-}"

# Resolve version: use VERSION env var, or fetch latest from GitHub
VERSION="${VERSION:-}"
if [ -z "$VERSION" ]; then
    echo -e "${BLUE}Fetching latest version...${NC}"
    VERSION=$(curl -sfL "https://api.github.com/repos/$REPO/releases/latest" \
        | grep '"tag_name"' \
        | sed -E 's/.*"tag_name": *"([^"]+)".*/\1/')
    if [ -z "$VERSION" ]; then
        echo -e "${RED}Error: Could not determine latest version from GitHub${NC}"
        exit 1
    fi
fi

echo -e "${BLUE}Installing MCPlexor CLI ${VERSION}...${NC}"

# Detect OS
RAW_OS=$(uname -s)
case "$RAW_OS" in
    Darwin*)              OS="darwin" ;;
    Linux*)               OS="linux"  ;;
    MINGW*|MSYS*|CYGWIN*) OS="windows" ;;
    *)                    echo -e "${RED}Error: Unsupported OS: $RAW_OS${NC}"; exit 1 ;;
esac

# Detect architecture
RAW_ARCH=$(uname -m)
case "$RAW_ARCH" in
    x86_64|amd64)  ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *)             echo -e "${RED}Error: Unsupported architecture: $RAW_ARCH${NC}"; exit 1 ;;
esac

# Windows arm64 not supported
if [ "$OS" = "windows" ] && [ "$ARCH" = "arm64" ]; then
    echo -e "${RED}Error: Windows ARM64 is not supported${NC}"
    exit 1
fi

echo "  Platform: ${OS}_${ARCH}"

# Set archive extension, binary name, and install directory based on OS (preserving user INSTALL_DIR)
if [ "$OS" = "windows" ]; then
    EXT="zip"
    BINARY_NAME="mcplexor.exe"
    if [ -n "$USER_INSTALL_DIR" ]; then
        INSTALL_DIR="$USER_INSTALL_DIR"
    elif [ -d "$HOME/bin" ]; then
        INSTALL_DIR="$HOME/bin"
    else
        INSTALL_DIR="$ORIG_DIR"
    fi
else
    EXT="tar.gz"
    INSTALL_DIR="${USER_INSTALL_DIR:-$HOME/.local/bin}"
fi

# Resolve relative INSTALL_DIR against the caller's original working directory before cd'ing into TMP_DIR
case "$INSTALL_DIR" in
    /*|[A-Za-z]:/*|[A-Za-z]:\\*) ;;
    *) INSTALL_DIR="$ORIG_DIR/$INSTALL_DIR" ;;
esac

TARGET="$INSTALL_DIR/$BINARY_NAME"

# Construct GitHub Release URLs
ARCHIVE="mcplexor_${OS}_${ARCH}.${EXT}"
RELEASE_BASE="https://github.com/$REPO/releases/download/$VERSION"
DOWNLOAD_URL="${RELEASE_BASE}/${ARCHIVE}"
CHECKSUMS_URL="${RELEASE_BASE}/mcplexor_checksums.txt"

# Temp directory (cleaned up on exit)
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

# Download archive
echo "  Downloading $ARCHIVE..."
if ! curl -sfL "$DOWNLOAD_URL" -o "$TMP_DIR/$ARCHIVE"; then
    echo -e "${RED}Error: Download failed. Verify that version $VERSION exists at:${NC}"
    echo "  https://github.com/$REPO/releases/tag/$VERSION"
    exit 1
fi

# Download checksums
echo "  Downloading checksums..."
if ! curl -sfL "$CHECKSUMS_URL" -o "$TMP_DIR/checksums.txt"; then
    echo -e "${RED}Error: Could not download checksums file${NC}"
    exit 1
fi

# Verify checksum (exact filename match)
echo "  Verifying checksum..."
EXPECTED=$(awk -v f="$ARCHIVE" '$2 == f {print $1}' "$TMP_DIR/checksums.txt")
if [ -z "$EXPECTED" ]; then
    echo -e "${RED}Error: $ARCHIVE not found in checksums file${NC}"
    exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
    ACTUAL=$(sha256sum "$TMP_DIR/$ARCHIVE" | awk '{print $1}')
elif command -v shasum >/dev/null 2>&1; then
    ACTUAL=$(shasum -a 256 "$TMP_DIR/$ARCHIVE" | awk '{print $1}')
else
    echo -e "${RED}Error: Neither sha256sum nor shasum available${NC}"
    exit 1
fi

if [ "$EXPECTED" != "$ACTUAL" ]; then
    echo -e "${RED}Error: Checksum mismatch${NC}"
    echo "  Expected: $EXPECTED"
    echo "  Actual:   $ACTUAL"
    exit 1
fi
echo "  Checksum OK"

# Extract
cd "$TMP_DIR"
if [ "$EXT" = "zip" ]; then
    if command -v unzip >/dev/null 2>&1; then
        unzip -q "$ARCHIVE"
    else
        echo -e "${RED}Error: unzip not found. Please install unzip and try again.${NC}"
        exit 1
    fi
else
    tar -xzf "$ARCHIVE"
fi

# Install binary
mkdir -p "$INSTALL_DIR"
mv "$TMP_DIR/$BINARY_NAME" "$TARGET"
if [ "$OS" != "windows" ]; then
    chmod +x "$TARGET"
fi

echo -e "${GREEN}Success! MCPlexor CLI ${VERSION} installed to $TARGET${NC}"
if [ "$OS" = "windows" ]; then
    if [ "$INSTALL_DIR" = "$ORIG_DIR" ]; then
        echo "Binary is in the current directory. Move it to a directory in your PATH."
    else
        echo "Make sure $INSTALL_DIR is in your PATH."
    fi
else
    case ":$PATH:" in
        *":$INSTALL_DIR:"*) ;;
        *)
            echo -e "${BLUE}Note: $INSTALL_DIR is not in your PATH.${NC}"
            echo "Add it by running:"
            echo "  echo 'export PATH=\"$INSTALL_DIR:\$PATH\"' >> ~/.bashrc  # or ~/.zshrc"
            ;;
    esac
fi

echo "Run 'mcplexor --version' to verify."
