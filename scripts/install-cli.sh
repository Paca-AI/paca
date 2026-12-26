#!/usr/bin/env bash
# paca – installs the prebuilt Paca command line
#
# Downloads the release archive matching this machine's OS/arch, extracts it
# and drops `paca` on your PATH. No Python, uv or Go toolchain required;
# Node.js only for the `npx`-launched coding CLI and MCP server that
# `paca agent bridge`, `paca mcp` and `paca doc pull|push` run.
#
#   curl -fsSL https://github.com/Paca-AI/paca/releases/latest/download/install-cli.sh | bash
#
# `paca` replaces the old ACP bridge program: a `paca-acp-bridge` link is made
# beside it, so commands and services that use that name keep working. Releases
# also ship this script as install-acp-bridge.sh.
#
# Environment variables (all optional):
#   PACA_CLI_VERSION       Release tag to install (default: latest)
#   PACA_CLI_INSTALL_DIR   Directory to install into (default: ~/.local/bin)
# The bridge installer's PACA_ACP_BRIDGE_VERSION and
# PACA_ACP_BRIDGE_INSTALL_DIR are read when these are unset.

set -euo pipefail

BOLD='\033[1m'; RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'
RESET='\033[0m'

info()  { echo -e "${GREEN}✔${RESET}  $*"; }
warn()  { echo -e "${YELLOW}!${RESET}  $*"; }
error() { echo -e "${RED}✖${RESET}  $*" >&2; }
die()   { error "$*"; exit 1; }
bold()  { echo -e "${BOLD}$*${RESET}"; }

# ── Version / URL resolution ──────────────────────────────────────────────────

# CD stamps this to the exact tag of the release install-cli.sh ships with
# (see the "Prepare assets" step in .github/workflows/cd.yml), so a plain
# `bash install-cli.sh` installs a version that's guaranteed to exist instead
# of whatever :latest happens to resolve to. The source tree keeps "latest" so
# a checkout run directly still behaves sensibly. Keep this a standalone
# `NAME="value"` assignment — CD's sed matches on that exact shape (see
# scripts/install.sh's identical convention).
PACA_DEFAULT_VERSION="latest"

VERSION="${PACA_CLI_VERSION:-${PACA_ACP_BRIDGE_VERSION:-$PACA_DEFAULT_VERSION}}"
INSTALL_DIR="${PACA_CLI_INSTALL_DIR:-${PACA_ACP_BRIDGE_INSTALL_DIR:-$HOME/.local/bin}}"

# ── OS/arch detection ──────────────────────────────────────────────────────────

case "$(uname -s)" in
    Linux)  GOOS=linux ;;
    Darwin) GOOS=darwin ;;
    *)      die "Unsupported OS: $(uname -s). Download a binary manually from https://github.com/Paca-AI/paca/releases/latest — Windows users want the .zip archive." ;;
esac

case "$(uname -m)" in
    x86_64|amd64)  GOARCH=amd64 ;;
    arm64|aarch64) GOARCH=arm64 ;;
    *)             die "Unsupported architecture: $(uname -m)" ;;
esac

# The archive's name carries the version number, which "latest" does not say:
# read it from where GitHub sends releases/latest.
if [[ "$VERSION" == "latest" ]]; then
    LATEST="$(curl -fsSL -o /dev/null -w '%{url_effective}' https://github.com/Paca-AI/paca/releases/latest)" \
        || die "Could not reach GitHub to find the latest release."
    VERSION="${LATEST##*/}"
    [[ "$VERSION" == v* ]] || die "Could not find the latest release; set PACA_CLI_VERSION."
fi

ARCHIVE="paca_${VERSION#v}_${GOOS}_${GOARCH}.tar.gz"
URL="https://github.com/Paca-AI/paca/releases/download/${VERSION}/${ARCHIVE}"

# ── Download and install ────────────────────────────────────────────────────────

bold "Installing paca (${GOOS}/${GOARCH}, ${VERSION})"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

if ! curl -fsSL "$URL" -o "$TMP_DIR/$ARCHIVE"; then
    die "Failed to download $URL — check that $VERSION is a real release tag."
fi
tar -xzf "$TMP_DIR/$ARCHIVE" -C "$TMP_DIR"

mkdir -p "$INSTALL_DIR"
mv "$TMP_DIR/paca" "$INSTALL_DIR/paca"
chmod +x "$INSTALL_DIR/paca"
ln -sf paca "$INSTALL_DIR/paca-acp-bridge"

info "Installed to $INSTALL_DIR/paca"

case ":$PATH:" in
    *":$INSTALL_DIR:"*)
        found="$(command -v paca || true)"
        if [[ -n "$found" && "$found" != "$INSTALL_DIR/paca" ]]; then
            warn "Another 'paca' comes first on your PATH: $found"
            echo "  Older releases of @paca-ai/paca-mcp installed a command by that name; update or remove it."
        fi
        ;;
    *)
        warn "$INSTALL_DIR is not on your PATH."
        echo "  Add this to your shell profile:"
        echo "    export PATH=\"$INSTALL_DIR:\$PATH\""
        ;;
esac

if command -v node &>/dev/null; then
    info "Node.js found ($(node --version))."
else
    warn "Node.js not found. Install 22 or later before running an agent with Claude Code, Codex or Gemini CLI, or using 'paca mcp' and 'paca doc pull|push'."
fi

echo ""
bold "Next, sign in:"
echo "  $INSTALL_DIR/paca auth login --server <your-paca-url>"
echo "To run an agent on this machine, copy the commands from Paca's Agents UI."
