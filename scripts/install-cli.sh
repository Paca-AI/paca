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
#   PACA_SKIP_CHECKSUMS    1 installs a release that has no SHA256SUMS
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

download() { curl -fsSL --retry 3 "$1" -o "$2"; }

# ── Release integrity ─────────────────────────────────────────────────────────
# Each release publishes SHA256SUMS for the files these scripts download, signed
# by the release workflow with cosign (keyless). The scripts each ship as their
# own download, so this block is kept identical in all of them.

SIGNER_IDENTITY='^https://github\.com/Paca-AI/paca/\.github/workflows/cd\.yml@refs/tags/'
SIGNER_ISSUER='https://token.actions.githubusercontent.com'

sha256_of() {
    if command -v sha256sum &>/dev/null; then
        sha256sum "$1" | cut -d' ' -f1
    elif command -v shasum &>/dev/null; then
        shasum -a 256 "$1" | cut -d' ' -f1
    else
        die "Neither sha256sum nor shasum found. Install one and retry."
    fi
}

# verify_signature DIR
# Checks DIR/SHA256SUMS against its signature when cosign 3 or later is here.
verify_signature() {
    local dir="$1" major=""
    if command -v cosign &>/dev/null; then
        major="$(cosign version 2>&1 | sed -n 's/^GitVersion:[[:space:]]*v\([0-9]*\)\..*/\1/p')"
    fi
    if [[ -z "$major" || "$major" -lt 3 ]]; then
        warn "cosign 3 or later not found — checking checksums only, not who published them."
        return 0
    fi
    download "${RELEASE_BASE}/SHA256SUMS.sigstore.json" "$dir/SHA256SUMS.sigstore.json" \
        || die "Could not download the signature of SHA256SUMS."
    cosign verify-blob --bundle "$dir/SHA256SUMS.sigstore.json" \
        --certificate-identity-regexp "$SIGNER_IDENTITY" \
        --certificate-oidc-issuer "$SIGNER_ISSUER" \
        "$dir/SHA256SUMS" \
        || die "SHA256SUMS is not signed by Paca's release workflow. Nothing was installed."
}

# download_asset NAME DEST
# Downloads a release file and writes it to DEST only if its checksum matches.
download_asset() {
    local name="$1" dest="$2" dir expected actual
    dir="$(mktemp -d)"
    download "${RELEASE_BASE}/${name}" "$dir/asset" || die "Failed to download ${RELEASE_BASE}/${name}"
    if [[ "${PACA_SKIP_CHECKSUMS:-}" == "1" ]]; then
        warn "PACA_SKIP_CHECKSUMS=1: ${name} was not verified."
    else
        download "${RELEASE_BASE}/SHA256SUMS" "$dir/SHA256SUMS" \
            || die "This release has no SHA256SUMS to verify ${name} with. Releases published before checksums have none; set PACA_SKIP_CHECKSUMS=1 to install one unverified."
        verify_signature "$dir"
        expected="$(awk -v name="$name" '$2 == name { print $1 }' "$dir/SHA256SUMS")"
        actual="$(sha256_of "$dir/asset")"
        if [[ -z "$expected" || "$actual" != "$expected" ]]; then
            die "Checksum of ${name} does not match SHA256SUMS. Nothing was installed."
        fi
    fi
    cp "$dir/asset" "$dest"
    rm -rf "$dir"
}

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
RELEASE_BASE="https://github.com/Paca-AI/paca/releases/download/${VERSION}"

# ── Download and install ────────────────────────────────────────────────────────

bold "Installing paca (${GOOS}/${GOARCH}, ${VERSION})"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

download_asset "$ARCHIVE" "$TMP_DIR/$ARCHIVE"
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
