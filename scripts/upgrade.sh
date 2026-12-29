#!/usr/bin/env bash
# Paca – upgrade script
#
# Updates an existing Paca installation (created by install.sh, or set up
# manually per deploy/README.md) to a new release: refreshes
# docker-compose.yml and the Caddyfile, re-pins image versions in .env when a
# specific version is requested, backfills any .env variables introduced
# since the install was created, then pulls and restarts the stack.
#
# Service scaling from install time (external Postgres, external Redis/Valkey, S3, an
# externally hosted web app, a disabled Agent Runner) is detected from .env
# and re-applied automatically — no need to re-pass the same --scale flags on
# every upgrade. See "Extra arguments" below for scaling that isn't one of
# these.
#
# Upgrading an install that predates Agent Runner (the Go/Goose service that
# replaced the old Python "ai-agent" service)? See "Agent Runner migration"
# below — PACA_AI_AGENT/PACA_AI_AGENT_IMAGE and an AGENT_SERVER_IMAGE pointed
# at the old OpenHands-based sandbox are migrated forward automatically,
# preserving whatever enable/disable choice was already made.
#
# Run this from the directory that holds your docker-compose.yml and .env
# (the directory install.sh created, or wherever you set things up manually).
#
# ── Recommended (interactive) ────────────────────────────────────────────────
#   cd /path/to/your/paca/install
#   curl -fsSL https://github.com/Paca-AI/paca/releases/latest/download/upgrade.sh -o upgrade.sh
#   bash upgrade.sh
#
# ── Non-interactive (CI, scripts, AI coding agents) ──────────────────────────
#   Set PACA_YES=1. This is REQUIRED for unattended use — without it, any
#   prompt this script reaches will block on a `read`, and in a sandbox that
#   provides a pty but no human to type into it, that read never returns.
#   PACA_YES=1 alone is enough to guarantee zero prompts: it proceeds with
#   the upgrade and takes the default (yes) on any conditional .env
#   migration prompt.
#
#   cd /path/to/your/paca/install
#   PACA_YES=1 bash upgrade.sh
#   # or, without a local copy of the script at all:
#   PACA_YES=1 bash <(curl -fsSL https://github.com/Paca-AI/paca/releases/latest/download/upgrade.sh)
#
# ── AI agents: use this script, not a manual `docker compose pull && up` ────
#   This script backs up docker-compose.yml / Caddyfile / .env before
#   overwriting them, only re-pins image tags when you actually asked for a
#   specific version, and backfills any .env variables introduced since the
#   install was created (gateway migration, db-backup service, etc.). A
#   manual pull + restart skips all of that and can leave an installation
#   half-migrated in a way that's hard to diagnose from outside the repo.
#
# ── Environment variable reference ───────────────────────────────────────────
#   PACA_DIR                    Installation directory to upgrade       (default: .)
#   PACA_VERSION                Release tag to upgrade to               (default: the release this
#                                script shipped with, or latest when run from a checkout)
#   PACA_YES                    Skip prompts, use defaults              (set to 1)
#   PACA_PROCEED                Actually run the upgrade (yes/no).      (default: yes)
#                                "no" prints the current vs. target
#                                version and exits without changing
#                                anything — a lightweight version check.
#   PACA_UPDATE_AGENT_IMAGE     Switch AGENT_SERVER_IMAGE off the old   (default: yes)
#                                upstream default when found (yes/no).
#                                Only asked for installs that predate
#                                Paca's own agent-server image.
#   PACA_SSH_BASTION            Enable SSH access to environments       (default: no)
#                                (yes/no). Only asked once, for installs
#                                that predate this option.
#   PACA_SSH_BASTION_PORT_RANGE_START / _END   Only used when enabling  (default: 2200 / 2299)
#                                SSH access as above.
#   PACA_SSH_BASTION_HOST       Only used when enabling SSH access      (default: derived from
#                                as above.                                the existing PUBLIC_URL)
#   PACA_REMOTE_MCP             Remote MCP server for Claude connectors  (default: what .env records,
#                                (yes/no), recorded in .env like PACA_WEB  else yes, asked once)
#                                and PACA_AGENT_RUNNER. yes sets
#                                MCP_REMOTE=on and OAUTH_ENABLED=true,
#                                generates an OAUTH_HMAC_SECRET if there
#                                is none and runs the mcp-http service; no
#                                turns it off, keeps the secret and scales
#                                mcp-http to 0. It stays off, with a
#                                warning and nothing recorded, when
#                                PUBLIC_URL is not https (http only on
#                                localhost), the secret is under 32 bytes,
#                                or the release has no mcp-http service.
#   PACA_OAUTH                  OAuth sign-in for the paca CLI and agents (default: what .env records,
#                                (yes/no). On wherever PUBLIC_URL is     else yes)
#                                https (or http on localhost); no keeps
#                                it off when remote MCP is off too.
#   PACA_ACKNOWLEDGE_STORAGE_MIGRATION   Proceed even though a real     (default: unset)
#                                bundled MinIO container still exists (see
#                                "Storage backend migration" below) — set to
#                                1 only after migrating its data to RustFS
#                                by hand (docs/deployment/README.md).
#   PACA_PRUNE_IMAGES           Remove the images the stack ran on      (default: yes)
#                                before this upgrade once they're no
#                                longer used (yes/no), so repeated
#                                upgrades don't slowly fill the disk.
#   PACA_KEEP_MINIO              Keep STORAGE_PROVIDER=minio instead of   (default: unset)
#                                migrating to rustfs (see "Storage
#                                backend migration" below) — a stopgap,
#                                not a long-term choice.
#
# Upgrading an install still running the bundled MinIO container? MinIO
# removed its own images from Docker Hub, so this release replaces it with
# RustFS — see "Storage backend migration" further down in this script and
# docs/deployment/README.md's "Migrating from MinIO to RustFS" section. This
# script refuses to proceed until you say which way you want it: migrate the
# data (PACA_ACKNOWLEDGE_STORAGE_MIGRATION=1, after following the guide
# above) or keep the existing MinIO container running for now
# (PACA_KEEP_MINIO=1) — it will never silently swap your storage backend out
# from under real attachment data, or silently decide for you which of the
# two you meant.
#
# Extra arguments are passed through to the final `docker compose up -d`,
# for any --scale (or other compose flag) beyond what's already inferred
# from .env above, e.g.:
#   bash upgrade.sh --scale <service>=<n>
#   PACA_YES=1 bash upgrade.sh --scale <service>=<n>

set -euo pipefail

# ── Colours ───────────────────────────────────────────────────────────────────

BOLD='\033[1m'; DIM='\033[2m'
RED='\033[0;31m'; GREEN='\033[0;32m'; YELLOW='\033[1;33m'; CYAN='\033[0;36m'
RESET='\033[0m'

info()    { echo -e "${GREEN}✔${RESET}  $*"; }
warn()    { echo -e "${YELLOW}!${RESET}  $*"; }
error()   { echo -e "${RED}✖${RESET}  $*" >&2; }
die()     { error "$*"; exit 1; }
heading() { echo -e "\n${BOLD}${CYAN}── $* ${RESET}${DIM}$(printf '─%.0s' {1..40})${RESET}"; }
bold()    { echo -e "${BOLD}$*${RESET}"; }

# ── Helpers ───────────────────────────────────────────────────────────────────

# has_ctty
# /dev/tty is a device node that exists on disk regardless of whether this
# process actually has a controlling terminal to open — `[[ -e /dev/tty ]]`
# is therefore always true on Linux and doesn't tell us anything. Actually
# attempting to open it is the only reliable test, and it must be the
# condition of an if/elif so a failure (no ctty: ENXIO) doesn't trip
# `set -e` and kill the whole script.
has_ctty() { { : </dev/tty; } 2>/dev/null; }

# ask VAR "Question" "default"
# Reads from /dev/tty when stdin is a pipe (curl | bash).
ask() {
    local _var="$1"
    local question="$2"
    local default="${3:-}"
    local prompt

    if [[ -n "$default" ]]; then
        prompt="${BOLD}→${RESET} ${question} ${DIM}[${default}]${RESET}: "
    else
        prompt="${BOLD}→${RESET} ${question}: "
    fi

    local _input=""
    if [[ "${PACA_YES:-0}" == "1" ]]; then
        printf -v "$_var" %s "${default}"
        return
    fi
    if [[ -t 0 ]]; then
        read -r -p "$(echo -e "$prompt")" _input
    elif has_ctty; then
        read -r -p "$(echo -e "$prompt")" _input </dev/tty
    else
        printf -v "$_var" %s "${default}"
        return
    fi
    printf -v "$_var" %s "${_input:-$default}"
}

# yes_no VAR "Question" "y|n"
yes_no() {
    local _var="$1"
    local question="$2"
    local default="${3:-y}"
    local answer=""
    ask answer "$question" "$default"
    local answer_lower
    answer_lower="$(printf '%s' "$answer" | tr '[:upper:]' '[:lower:]')"
    case "$answer_lower" in
        y|yes) printf -v "$_var" %s "yes" ;;
        *)     printf -v "$_var" %s "no"  ;;
    esac
}

# download URL DEST
download() {
    local url="$1" dest="$2"
    if command -v curl &>/dev/null; then
        curl -fsSL --retry 3 "$url" -o "$dest"
    elif command -v wget &>/dev/null; then
        wget -q --tries=3 -O "$dest" "$url"
    else
        die "Neither curl nor wget found. Install one and retry."
    fi
}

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

# set_env_var FILE VAR VALUE
# Replaces an existing "VAR=..." line in FILE, or appends it if absent.
# Goes through a temp file rather than `sed -i` to avoid GNU/BSD differences.
set_env_var() {
    local file="$1" var="$2" value="$3" tmp
    tmp="$(mktemp)"
    if grep -q "^${var}=" "$file" 2>/dev/null; then
        awk -v var="$var" -v val="$value" -F= '
            $1 == var { print var "=" val; next }
            { print }
        ' "$file" > "$tmp"
    else
        cp "$file" "$tmp"
        printf '%s=%s\n' "$var" "$value" >> "$tmp"
    fi
    mv "$tmp" "$file"
}

# rand_hex [LEN]
# LEN random lowercase hex characters (default 32). Same helper as install.sh.
rand_hex() { ( set +o pipefail; LC_ALL=C tr -dc 'a-f0-9' </dev/urandom | head -c "${1:-32}"; ); }

# has_env_var FILE VAR
has_env_var() {
    grep -q "^${2}=" "$1" 2>/dev/null
}

# service_has_container SERVICE
# True if this compose project currently has a container for SERVICE, in any
# state (running, stopped, created) — i.e. some previous `up` actually
# created one, as opposed to it having been scaled to 0.
service_has_container() {
    $COMPOSE_CMD --env-file .env ps -a --services 2>/dev/null | grep -qx "$1"
}

# get_env_var FILE VAR
# Prints VAR's value, or nothing when VAR is absent. A missing variable is a
# normal case (e.g. an .env that predates it), not an error: under
# `set -euo pipefail` a bare `grep` miss would fail the pipeline and silently
# kill any `X="$(get_env_var ...)"` assignment, so the miss is swallowed here.
get_env_var() {
    { grep "^${2}=" "$1" 2>/dev/null || true; } | head -1 | cut -d= -f2-
}

# derive_bare_host URL
# Strips scheme, path, and port from a URL, leaving just the bare
# hostname/IP. Used wherever a plain host is needed as a default to show the
# user (SITE_ADDRESS's own backfill below, the SSH bastion host prompt) —
# PUBLIC_URL is the one place the real reachable address survives even on a
# plain-HTTP install, since SITE_ADDRESS itself is just the literal string
# ":80" in that case (see install.sh's USE_HTTPS=no branch), with no host
# information left in it at all.
derive_bare_host() {
    local host="$1"
    host="${host#http://}"
    host="${host#https://}"
    host="${host%%/*}"
    host="${host%%:*}"
    echo "$host"
}

# ── Remote MCP (PACA_REMOTE_MCP=yes|no) ───────────────────────────────────────
# Handled like the other optional containers: the answer is recorded in .env as
# PACA_REMOTE_MCP (next to PACA_WEB and PACA_AGENT_RUNNER), and the mcp-http
# service is started or stopped with --scale. install.sh and upgrade.sh each
# ship as their own download, so this block is kept identical in both.

# mcp_val FILE VAR
# Like get_env_var, minus one pair of surrounding quotes.
mcp_val() {
    local v
    v="$(get_env_var "$1" "$2")"
    v="${v#[\"\']}"
    v="${v%[\"\']}"
    printf '%s' "$v"
}

# env_put FILE VAR VALUE
# Sets VAR in FILE in place, so .env keeps its permissions. VALUE goes through
# the environment because awk -v would interpret backslashes in it.
env_put() {
    local file="$1" var="$2" value="$3" tmp
    tmp="$(mktemp)"
    if grep -q "^${var}=" "$file"; then
        VAL="$value" awk -v var="$var" -F= '
            $1 == var { print var "=" ENVIRON["VAL"]; next }
            { print }
        ' "$file" > "$tmp"
    else
        cat "$file" > "$tmp"
        [[ -z "$(tail -c1 "$file")" ]] || echo >> "$tmp"
        printf '%s=%s\n' "$var" "$value" >> "$tmp"
    fi
    cat "$tmp" > "$file"
    rm -f "$tmp"
}

# mcp_compose_ok FILE: this release's docker-compose.yml has the mcp-http service.
mcp_compose_ok() {
    grep -q '^  mcp-http:' "$1"
}

# oauth_blocker URL ENVFILE
# Prints why OAuth cannot be turned on here, or nothing when it can. The API
# refuses to start with OAuth on a PUBLIC_URL that is not an https origin (http
# only on a loopback host) or with a secret under 32 bytes, so these are
# checked before anything is written. Never prints the URL or the secret.
oauth_blocker() {
    local https_re='^https://[^/?#@[:space:]]+/?$'
    local loopback_re='^http://(localhost|127(\.[0-9]+){3}|\[::1\])(:[0-9]+)?/?$'
    local secret=""
    if ! [[ "$1" =~ $https_re || "$1" =~ $loopback_re ]]; then
        printf 'PUBLIC_URL must be an https origin (http is allowed on localhost only), because the API refuses OAuth on any other URL'
        return 0
    fi
    [[ -n "$2" && -f "$2" ]] && secret="$(mcp_val "$2" OAUTH_HMAC_SECRET)"
    if [[ -n "$secret" ]] && (( ${#secret} < 32 )); then
        printf 'OAUTH_HMAC_SECRET in .env is shorter than 32 bytes, which the API rejects (replace it with openssl rand -base64 48, or remove the line to have one generated)'
        return 0
    fi
    return 0
}

# mcp_blocker URL ENVFILE COMPOSEFILE
# The same for remote MCP, which also needs its service in the compose file.
mcp_blocker() {
    local why
    why="$(oauth_blocker "$1" "$2")"
    if [[ -n "$why" ]]; then
        printf '%s' "$why"
        return 0
    fi
    mcp_compose_ok "$3" || printf "this release's docker-compose.yml has no mcp-http service"
    return 0
}

# oauth_on FILE
# Turns OAuth sign-in on, with a new secret when there is none.
oauth_on() {
    env_put "$1" OAUTH_ENABLED true
    if [[ -z "$(mcp_val "$1" OAUTH_HMAC_SECRET)" ]]; then
        env_put "$1" OAUTH_HMAC_SECRET "$(rand_hex 64)"
        info "OAuth sign-in: a new OAUTH_HMAC_SECRET was generated and saved in .env. It is not shown here."
    fi
}

# mcp_apply FILE yes|no
# Writes the choice and what the gateway and API need for it, together:
# PACA_REMOTE_MCP, MCP_REMOTE and OAUTH_ENABLED, plus an OAUTH_HMAC_SECRET when
# OAuth is turned on and there is none. An existing secret is kept even when
# turning it off, so turning it on again does not break connections that
# already exist. Running it again changes nothing.
#
# OAuth is also how the paca command line and agents on people's own computers
# sign in, so without remote MCP it is still on wherever it can work, unless
# PACA_OAUTH=no (from the environment, then recorded in FILE). Remote MCP needs
# it, and turns it on whatever PACA_OAUTH says.
mcp_apply() {
    local f="$1" choice="$2" api oauth
    if ! grep -q '^PACA_REMOTE_MCP=' "$f"; then
        [[ -z "$(tail -c1 "$f")" ]] || echo >> "$f"
        printf '\n# Remote MCP for Claude connectors (yes/no), also kept in MCP_REMOTE and OAUTH_ENABLED.\n' >> "$f"
    fi
    env_put "$f" PACA_REMOTE_MCP "$choice"
    oauth="$(printf '%s' "${PACA_OAUTH:-}" | tr '[:upper:]' '[:lower:]')"
    case "$oauth" in
        y|yes) oauth="yes"; env_put "$f" PACA_OAUTH yes ;;
        n|no)  oauth="no"; env_put "$f" PACA_OAUTH no ;;
        *)     oauth="$(mcp_val "$f" PACA_OAUTH)" ;;
    esac
    if [[ "$choice" == "yes" ]]; then
        env_put "$f" MCP_REMOTE on
        oauth_on "$f"
    else
        env_put "$f" MCP_REMOTE off
        if [[ "$oauth" != "no" && -z "$(oauth_blocker "$(mcp_val "$f" PUBLIC_URL)" "$f")" ]]; then
            oauth_on "$f"
        else
            env_put "$f" OAUTH_ENABLED false
        fi
    fi
    if ! grep -q '^PACA_MCP_IMAGE=' "$f"; then
        api="$(get_env_var "$f" PACA_API_IMAGE)"
        [[ "$api" != *:* ]] || env_put "$f" PACA_MCP_IMAGE "pacaai/paca-mcp:${api##*:}"
    fi
}

# ── Version / URL resolution ──────────────────────────────────────────────────

# CD stamps this to the exact tag of the release upgrade.sh ships with (see
# the "Prepare assets" step in .github/workflows/cd.yml), so a plain
# `bash upgrade.sh` upgrades to a version that's guaranteed to exist instead
# of whatever :latest happens to resolve to. The source tree keeps "latest"
# so a checkout run directly still behaves sensibly. Keep this a standalone
# `NAME="value"` assignment — CD's sed matches on that exact shape.
PACA_DEFAULT_VERSION="latest"

PACA_VERSION="${PACA_VERSION:-$PACA_DEFAULT_VERSION}"

if [[ "$PACA_VERSION" == "latest" ]]; then
    RELEASE_BASE="https://github.com/Paca-AI/paca/releases/latest/download"
else
    RELEASE_BASE="https://github.com/Paca-AI/paca/releases/download/${PACA_VERSION}"
fi

# Strip leading 'v' for Docker image tags (v1.2.3 → 1.2.3).
IMAGE_TAG="${PACA_VERSION#v}"

# ── Preflight ─────────────────────────────────────────────────────────────────

echo ""
bold "╔══════════════════════════════════════════════════════════╗"
bold "║         Paca  –  upgrade an existing installation        ║"
bold "╚══════════════════════════════════════════════════════════╝"
echo ""

if ! command -v docker &>/dev/null; then
    die "Docker is not installed. Get it at https://docs.docker.com/get-docker/"
fi
if ! docker info &>/dev/null 2>&1; then
    die "Docker daemon is not running. Start Docker Desktop (or the daemon) and retry."
fi

COMPOSE_CMD=""
if docker compose version &>/dev/null 2>&1; then
    COMPOSE_CMD="docker compose"
elif command -v docker-compose &>/dev/null; then
    COMPOSE_CMD="docker-compose"
else
    die "Docker Compose not found. Install it from https://docs.docker.com/compose/install/"
fi

info "Docker OK  (compose: $COMPOSE_CMD)"

PACA_DIR="${PACA_DIR:-.}"
cd "${PACA_DIR}"
info "Installation directory: $(pwd)"

if [[ ! -f docker-compose.yml || ! -f .env ]]; then
    die "No existing Paca installation found here (missing docker-compose.yml and/or .env). Use install.sh for a fresh install, or set PACA_DIR to point at your install directory."
fi

# ── Current vs target version ─────────────────────────────────────────────────

heading "Version"

CURRENT_TAG="unknown"
if grep -q "^PACA_API_IMAGE=" .env; then
    CURRENT_TAG="$(grep "^PACA_API_IMAGE=" .env | head -1 | sed -e 's/^PACA_API_IMAGE=//' -e 's/.*://')"
fi

info "Current version: ${CURRENT_TAG}"
info "Target version:  ${IMAGE_TAG}"

if [[ -f nginx/gateway.conf ]]; then
    heading "Gateway migration"
    warn "This installation predates the nginx → Caddy gateway migration."
    info "caddy/Caddyfile will be downloaded; nginx/ is no longer referenced by docker-compose.yml."
    info "SITE_ADDRESS and GATEWAY_HTTPS_PORT will be added to .env so Caddy can serve HTTPS automatically."
    info "Once you've confirmed the upgraded stack works, the nginx/ directory can be removed."
fi

PROCEED="yes"
yes_no PROCEED "Proceed with upgrade?" "${PACA_PROCEED:-y}"
if [[ "$PROCEED" != "yes" ]]; then
    warn "Upgrade cancelled."
    exit 0
fi

# .env holds every secret: it and its backups are readable by the owner only.
# Done before the backups below, which copy its mode.
for _f in .env .env.bak.*; do
    [[ -f "$_f" ]] || continue
    chmod go-rwx "$_f" || warn "Could not restrict $_f, which holds secrets. Run: chmod go-rwx $_f"
done

# ── Storage backend migration ──────────────────────────────────────────────────
# MinIO pulled its own images from Docker Hub and archived its open-source
# repo (see docs/deployment/README.md) — this release's docker-compose.yml
# replaces the bundled "minio" service with "rustfs". An install that still
# has a real minio container from before this release has attachment data
# sitting in its minio_data volume that this script does not migrate
# automatically: downloading the new docker-compose.yml and restarting below
# would, by default, leave the api container pointed at a brand-new, empty
# rustfs container while that data sits inert in the now-orphaned minio_data
# volume — unless told otherwise below.
#
# The same question applies, for a different reason, to an install whose
# .env already stale-points at minio (STORAGE_PROVIDER=minio,
# STORAGE_ENDPOINT=minio:9000) with no minio container left to serve it at
# all — some earlier, unprotected upgrade already removed the container
# without updating .env (see "Recovery" further below for how that happens).
# There's no live connection to protect by waiting in that case, but this
# script still won't guess whether you'd rather patch STORAGE_ENDPOINT at a
# minio setup you manage yourself or move to rustfs, so the same three-way
# choice below covers it too — unless a rustfs container already exists,
# which "Recovery" below repoints to on its own since there's nothing left
# to decide by then.
#
# Three ways forward, in order of preference:
#   1. Migrate the data to RustFS by hand first (docs/deployment/README.md's
#      "Migrating from MinIO to RustFS" section), then re-run with
#      PACA_ACKNOWLEDGE_STORAGE_MIGRATION=1.
#   2. Keep STORAGE_PROVIDER=minio instead — nothing to migrate, nothing
#      removed: STORAGE_PROVIDER/STORAGE_ENDPOINT in .env are left exactly
#      as they are, and (when a minio container is actually still running)
#      this run skips --remove-orphans so it keeps running completely
#      undisturbed alongside the rest of the upgraded stack. A stopgap, not
#      a long-term choice — MinIO's own repo is archived and gets no more
#      security patches, so migrate when you get the chance. Opt in with
#      PACA_KEEP_MINIO=1, or answer the interactive prompt below.
#   3. Do neither: this script refuses to proceed. The default when neither
#      of the above is set, and the only outcome possible under PACA_YES=1
#      unless PACA_ACKNOWLEDGE_STORAGE_MIGRATION or PACA_KEEP_MINIO is also
#      set — an unattended run should never silently guess between "already
#      migrated" and "keep the old one running" on your behalf.
#
# Gated on a real minio container existing, OR on .env still literally
# pointed at the bundled minio endpoint with neither a minio nor a rustfs
# container behind it (STORAGE_MIGRATION_UNRESOLVED below) — not just
# STORAGE_PROVIDER's value, so an install that already moved to AWS S3 (and
# just never removed the old, unused minio container), or one deliberately
# pointed STORAGE_PROVIDER at a self-managed MinIO living outside this
# compose project (a custom STORAGE_ENDPOINT, not the bundled minio:9000),
# isn't blocked for no reason.
#
# These are read/derived once here and reused everywhere below (through
# "Storage backend migration, continued" and "Recovery" further down)
# instead of re-querying .env / `docker compose ps` in every branch —
# container state doesn't change out from under this script between here
# and there.
STORAGE_PROVIDER_AT_START="$(get_env_var .env STORAGE_PROVIDER)"
# Read before the version re-pin and the OpenHands migration below rewrite
# it, so "Clean up old images" removes the image the stack actually ran on,
# not the one it's being upgraded to.
AGENT_SERVER_IMAGE_AT_START="$(get_env_var .env AGENT_SERVER_IMAGE)"
HAD_MINIO_CONTAINER="no"
service_has_container minio && HAD_MINIO_CONTAINER="yes"
HAD_RUSTFS_CONTAINER="no"
service_has_container rustfs && HAD_RUSTFS_CONTAINER="yes"

STORAGE_MIGRATION_UNRESOLVED="no"
if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
    STORAGE_MIGRATION_UNRESOLVED="yes"
elif [[ "$STORAGE_PROVIDER_AT_START" == "minio" ]] \
    && [[ "$HAD_RUSTFS_CONTAINER" == "no" ]] \
    && [[ "$(get_env_var .env STORAGE_ENDPOINT)" == "minio:9000" ]]; then
    STORAGE_MIGRATION_UNRESOLVED="yes"
fi

KEEP_MINIO="no"
if [[ "$STORAGE_PROVIDER_AT_START" != "s3" ]] && [[ "$STORAGE_MIGRATION_UNRESOLVED" == "yes" ]] \
    && [[ "${PACA_ACKNOWLEDGE_STORAGE_MIGRATION:-}" != "1" ]]; then
    if [[ "${PACA_KEEP_MINIO:-}" == "1" ]]; then
        KEEP_MINIO="yes"
    elif [[ "${PACA_YES:-0}" != "1" ]]; then
        if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
            warn "This install still has a bundled MinIO container with real attachment data."
        else
            warn "This install's .env still points STORAGE_PROVIDER at minio, but no minio container is left here to serve it (and no rustfs container either)."
        fi
        warn "This release switches the bundled object store to RustFS (MinIO removed its own images from Docker Hub — see docs/deployment/README.md)."
        yes_no KEEP_MINIO "Keep STORAGE_PROVIDER=minio for now instead of migrating to rustfs? (not recommended long-term — MinIO's upstream project is archived and gets no more security patches)" "n"
    fi

    if [[ "$KEEP_MINIO" != "yes" ]]; then
        if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
            error "This install still has a bundled MinIO container with real attachment data. Nothing has been changed yet."
        else
            error "This install's .env still points STORAGE_PROVIDER at minio, with no minio container left to serve it. Nothing has been changed yet."
        fi
        error "Either migrate first — docs/deployment/README.md's \"Migrating from MinIO to RustFS\" section — then re-run with PACA_ACKNOWLEDGE_STORAGE_MIGRATION=1,"
        error "or re-run with PACA_KEEP_MINIO=1 to keep STORAGE_PROVIDER=minio for now instead (not recommended long-term)."
        exit 1
    fi

    if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
        warn "Keeping your existing MinIO container: STORAGE_PROVIDER/STORAGE_ENDPOINT in .env stay pointed at it, unchanged, and this run skips --remove-orphans so it keeps running undisturbed. Migrate to RustFS whenever you're ready — docs/deployment/README.md's \"Migrating from MinIO to RustFS\" section."
    else
        warn "Keeping STORAGE_PROVIDER=minio in .env, unchanged. No minio container exists for this compose project any more, so the api service will keep failing to start until STORAGE_ENDPOINT points at a real, reachable object store you manage yourself — set it by hand."
    fi
fi

mkdir -p caddy

# ── Backup and refresh infrastructure files ───────────────────────────────────

heading "Backing up and refreshing infrastructure files"

TS="$(date +%s)"

# Both files are downloaded and verified before either installed one changes.
STAGE_DIR="$(mktemp -d)"
download_asset docker-compose.yml "$STAGE_DIR/docker-compose.yml"
download_asset Caddyfile "$STAGE_DIR/Caddyfile"

cp docker-compose.yml "docker-compose.yml.bak.${TS}"
info "Backed up docker-compose.yml → docker-compose.yml.bak.${TS}"
cp "$STAGE_DIR/docker-compose.yml" docker-compose.yml
info "Downloaded the latest docker-compose.yml."

if [[ -f caddy/Caddyfile ]]; then
    cp caddy/Caddyfile "caddy/Caddyfile.bak.${TS}"
    info "Backed up caddy/Caddyfile → caddy/Caddyfile.bak.${TS}"
fi
cp "$STAGE_DIR/Caddyfile" caddy/Caddyfile
rm -rf "$STAGE_DIR"
info "Downloaded the latest caddy/Caddyfile."

ENV_BACKED_UP=0
backup_env_once() {
    if [[ "$ENV_BACKED_UP" == "0" ]]; then
        cp .env ".env.bak.${TS}"
        info "Backed up .env → .env.bak.${TS}"
        ENV_BACKED_UP=1
    fi
}

# repoint_storage_to_rustfs
# Shared by both storage-migration cases below (acknowledged migration, and
# recovering an already-orphaned config) — same action either way, only the
# reason and how it's logged differ, which stays at each call site.
repoint_storage_to_rustfs() {
    backup_env_once
    set_env_var .env STORAGE_PROVIDER "rustfs"
    set_env_var .env STORAGE_ENDPOINT "rustfs:9000"
}

# ── Storage backend migration, continued ──────────────────────────────────────
# Acknowledging the migration (path 1 in the "Storage backend migration"
# section above) means the data has already been copied over by hand and
# this run WILL remove the now-orphaned minio container (--remove-orphans,
# default further below) — so .env must actually point at rustfs afterwards,
# or the api service is left trying to reach a hostname nothing resolves
# anymore. Gated the same way as that section (STORAGE_MIGRATION_UNRESOLVED,
# non-S3) rather than on the ack flag alone, so setting
# PACA_ACKNOWLEDGE_STORAGE_MIGRATION=1 on an install that was never blocked
# in the first place (no existing minio container, and nothing stale to
# recover either) is a harmless no-op.
if [[ "$STORAGE_PROVIDER_AT_START" != "s3" ]] && [[ "$STORAGE_MIGRATION_UNRESOLVED" == "yes" ]] \
    && [[ "${PACA_ACKNOWLEDGE_STORAGE_MIGRATION:-}" == "1" ]]; then
    repoint_storage_to_rustfs
    info "Migration acknowledged — STORAGE_PROVIDER/STORAGE_ENDPOINT in .env now point at rustfs:9000."
fi

# Recovery: an install can end up with STORAGE_PROVIDER=minio /
# STORAGE_ENDPOINT=minio:9000 in .env while no minio container exists at all
# — confirmed live: a version of the guard above once only fired when it
# could see a real minio container to protect, so a container already
# removed by some earlier, unprotected upgrade (a manual
# `docker compose up --remove-orphans`, a script version older than that
# guard, or any other path outside this script's control) left .env silently
# stale with nothing left to catch it. The symptom looks nothing like a
# storage problem at first: the api container crash-loops on "dial tcp:
# lookup minio ... server misbehaving" during its ensure-bucket bootstrap
# step, and because gateway/web/realtime/agent-runner all wait for api to
# become healthy first, the entire stack stays down, not just uploads.
#
# STORAGE_MIGRATION_UNRESOLVED above now catches that stale state too, so
# only one half of the actual recovery still lives here: when a rustfs
# container already exists, a previous run already resolved the ambiguity
# (via the guard above, an older version of this script, or by hand) and
# just never got as far as updating .env — nothing left to decide, so
# repoint at it silently rather than ask again.
#
# Scoped narrowly on purpose — both the provider AND the exact bundled
# endpoint, not just "provider isn't s3" the way the guard above checks —
# so this never touches an install that deliberately points STORAGE_PROVIDER
# at a self-managed MinIO instance living outside this compose project.
if [[ "$STORAGE_PROVIDER_AT_START" == "minio" ]] \
    && [[ "$(get_env_var .env STORAGE_ENDPOINT)" == "minio:9000" ]] \
    && [[ "$HAD_MINIO_CONTAINER" == "no" ]] \
    && [[ "$HAD_RUSTFS_CONTAINER" == "yes" ]]; then
    repoint_storage_to_rustfs
    warn "Found STORAGE_PROVIDER=minio in .env with no minio container left to serve it — repointed at the existing rustfs container instead so the api service can start."
    warn "If that old minio container's data was never migrated before it disappeared, it may still be sitting unattached in its old volume rather than actually lost — check for it (e.g. \`docker volume ls | grep minio\`) and, if found, mirror it into rustfs by hand: docs/deployment/README.md's \"Migrating from MinIO to RustFS\" section has the mc commands, run against a temporary container pointed at that old volume instead of the (now gone) live one."
fi

# ── Agent Runner migration ────────────────────────────────────────────────────
# Installs from before Agent Runner (the Go/Goose service) replaced the old
# Python "ai-agent" service still have PACA_AI_AGENT/PACA_AI_AGENT_IMAGE in
# .env, not the PACA_AGENT_RUNNER/PACA_AGENT_RUNNER_IMAGE docker-compose.yml
# now actually reads — silently ignoring the old names would forget whatever
# enable/disable choice was made at install time and reset it to "enabled".
# Backfilling once here, before anything below reads either name, means every
# later step only ever has to deal with the current names.
if has_env_var .env PACA_AI_AGENT && ! has_env_var .env PACA_AGENT_RUNNER; then
    backup_env_once
    set_env_var .env PACA_AGENT_RUNNER "$(get_env_var .env PACA_AI_AGENT)"
    info "Migrated PACA_AI_AGENT → PACA_AGENT_RUNNER=$(get_env_var .env PACA_AGENT_RUNNER) in .env (preserving your existing choice)."
fi
if has_env_var .env PACA_AI_AGENT_IMAGE && ! has_env_var .env PACA_AGENT_RUNNER_IMAGE; then
    backup_env_once
    _old_tag="$(get_env_var .env PACA_AI_AGENT_IMAGE)"
    _old_tag="${_old_tag##*:}"
    set_env_var .env PACA_AGENT_RUNNER_IMAGE "pacaai/paca-agent-runner:${_old_tag}"
    info "Migrated PACA_AI_AGENT_IMAGE → PACA_AGENT_RUNNER_IMAGE=pacaai/paca-agent-runner:${_old_tag} in .env."
fi

# Only re-pin image tags in .env when a specific version was requested.
# Installs left on the default ":latest" floating tag are already upgraded
# by the pull below — rewriting them here would silently switch a
# deliberately-pinned install onto floating tags, or vice versa.
if [[ "$PACA_VERSION" != "latest" ]]; then
    backup_env_once
    for var in PACA_API_IMAGE PACA_WEB_IMAGE PACA_REALTIME_IMAGE PACA_MCP_IMAGE PACA_AGENT_RUNNER_IMAGE; do
        image_name="$(echo "$var" | sed -e 's/^PACA_//' -e 's/_IMAGE$//' | tr '[:upper:]' '[:lower:]' | sed 's/_/-/g')"
        set_env_var .env "$var" "pacaai/paca-${image_name}:${IMAGE_TAG}"
    done
    # Only re-pin AGENT_SERVER_IMAGE if it's already on Paca's own Goose
    # sandbox image — never overwrite a custom value. The old-default
    # migration below handles installs not on that image yet separately.
    if [[ "$(get_env_var .env AGENT_SERVER_IMAGE)" == ghcr.io/paca-ai/paca-agent-server-goose:* ]]; then
        set_env_var .env AGENT_SERVER_IMAGE "ghcr.io/paca-ai/paca-agent-server-goose:${IMAGE_TAG}"
    fi
    info "Pinned image versions in .env to ${IMAGE_TAG}."
else
    info "Using floating :latest images — no image version changes needed."
fi

# Migrate AGENT_SERVER_IMAGE off an old, OpenHands-based default. Agent
# Runner executes conversations through Goose over ACP, not OpenHands's
# agent-server protocol — neither the raw upstream image nor Paca's own
# pre-Agent-Runner build of it works with Agent Runner at all, so an install
# still on either one needs this value changed for agents to work post
# upgrade, not just as a nice-to-have. Matched by repo prefix, not an
# exact-string allowlist of known tags: an earlier version of this check only
# matched "ghcr.io/paca-ai/paca-agent-server:latest" or the *current*
# release's own tag, so an install pinned to any other old version (e.g.
# ":0.12.2", left over from before this repo existed) sailed through
# undetected — AGENT_SERVER_IMAGE stayed on the incompatible OpenHands-based
# image while Agent Runner started fine, and every conversation failed with a
# sandbox that starts, never answers /status, and is gone (AutoRemove) by the
# time diagnostics run. A prefix match catches every tag under either old
# repo, known or not — "ghcr.io/paca-ai/paca-agent-server:" (no trailing
# "-goose") never matches the current good default, which is always
# "...-agent-server-goose:...". Never touches a value the user deliberately
# customized to something outside both old repos. Asked rather than applied
# silently since it's still worth a confirmation, same as the version re-pin
# above.
_current_agent_server_image="$(get_env_var .env AGENT_SERVER_IMAGE)"
_agent_server_image_is_old=0
case "$_current_agent_server_image" in
    ghcr.io/openhands/agent-server:*)   _agent_server_image_is_old=1 ;;
    ghcr.io/paca-ai/paca-agent-server:*) _agent_server_image_is_old=1 ;;
esac
if [[ "$_agent_server_image_is_old" == "1" ]]; then
    heading "Agent-server image"
    info "AGENT_SERVER_IMAGE is still set to an OpenHands-based image (${_current_agent_server_image}), which Agent Runner cannot use."
    info "Paca now ships a Goose-based agent-server image (ghcr.io/paca-ai/paca-agent-server-goose:${IMAGE_TAG}) with the Paca MCP server pre-installed."
    UPDATE_AGENT_IMAGE="yes"
    yes_no UPDATE_AGENT_IMAGE "Switch AGENT_SERVER_IMAGE to ghcr.io/paca-ai/paca-agent-server-goose:${IMAGE_TAG}?" "${PACA_UPDATE_AGENT_IMAGE:-y}"
    if [[ "$UPDATE_AGENT_IMAGE" == "yes" ]]; then
        backup_env_once
        set_env_var .env AGENT_SERVER_IMAGE "ghcr.io/paca-ai/paca-agent-server-goose:${IMAGE_TAG}"
        info "Updated AGENT_SERVER_IMAGE to ghcr.io/paca-ai/paca-agent-server-goose:${IMAGE_TAG}."
    else
        warn "Keeping AGENT_SERVER_IMAGE unchanged — agent conversations will not work against it until you update this yourself."
    fi
fi

# Backfill variables introduced by the nginx → Caddy gateway migration.
# Installations from before that release have neither in .env. SITE_ADDRESS
# defaults to the hostname already in PUBLIC_URL so Caddy requests a
# certificate for the address Paca is actually reachable at, rather than
# silently leaving the upgraded gateway on plain HTTP.
GATEWAY_VARS_ADDED=0
if ! has_env_var .env SITE_ADDRESS; then
    backup_env_once
    _SITE_ADDRESS="$(derive_bare_host "$(get_env_var .env PUBLIC_URL)")"
    _SITE_ADDRESS="${_SITE_ADDRESS:-localhost}"
    set_env_var .env SITE_ADDRESS "$_SITE_ADDRESS"
    info "Added SITE_ADDRESS=${_SITE_ADDRESS} to .env (derived from your existing PUBLIC_URL)."
    GATEWAY_VARS_ADDED=1
fi
if ! has_env_var .env GATEWAY_HTTPS_PORT; then
    backup_env_once
    set_env_var .env GATEWAY_HTTPS_PORT "443"
    info "Added GATEWAY_HTTPS_PORT=443 to .env."
    GATEWAY_VARS_ADDED=1
fi
if [[ "$GATEWAY_VARS_ADDED" == "1" ]]; then
    warn "Ports 80 and 443 must both be reachable from the internet for Let's Encrypt to succeed."
    info "Already behind another TLS terminator (a load balancer, Cloudflare, etc.)? Set SITE_ADDRESS=:80 in .env to keep this gateway on plain HTTP."
fi

# Backfill the bundled Valkey's password. Installations from before Valkey
# was password-protected have none in .env, and the compose file refuses to
# start without it (it is required even with an external REDIS_URL, where any
# value will do). Existing data is unaffected: requirepass is a runtime flag.
if [[ -z "$(get_env_var .env VALKEY_PASSWORD)" ]]; then
    backup_env_once
    set_env_var .env VALKEY_PASSWORD "$(rand_hex 32)"
    info "Added VALKEY_PASSWORD to .env (the bundled Valkey now requires a password)."
fi

# Secrets (API keys, MCP and environment variable values, SSO client secrets)
# are no longer stored in plaintext when there is no ENCRYPTION_KEY: they are
# refused. Installations without one get one, and the API encrypts what they had
# stored when it starts. An existing key is never replaced.
if [[ -z "$(get_env_var .env ENCRYPTION_KEY | tr -d "\"'")" ]]; then
    backup_env_once
    _key="$(get_env_var .env GITHUB_ENCRYPTION_KEY)"
    set_env_var .env ENCRYPTION_KEY "${_key:-$(rand_hex 64)}"
    info "Added ENCRYPTION_KEY to .env. Back it up with your database: stored secrets cannot be read without it."
fi

# The compose file no longer falls back to known database or object store
# credentials. An existing database volume keeps the password it was created
# with, so an install that relied on the old default has to keep it until the
# operator rotates it: a new value in .env alone would lock the API out.
if [[ -z "$(get_env_var .env DATABASE_URL)" ]]; then
    if [[ -z "$(get_env_var .env POSTGRES_PASSWORD)" ]]; then
        backup_env_once
        set_env_var .env POSTGRES_PASSWORD "changeme"
    fi
    if [[ "$(get_env_var .env POSTGRES_PASSWORD)" == "changeme" ]]; then
        warn "Your database still uses the publicly known password 'changeme'. Change it: run ALTER USER for the database user in psql, then set POSTGRES_PASSWORD in .env to the same value and restart."
    fi
elif [[ -z "$(get_env_var .env POSTGRES_PASSWORD)" ]]; then
    backup_env_once
    set_env_var .env POSTGRES_PASSWORD "not-used-external-db"
fi

# RustFS reads its credentials from the environment at start, so unlike the
# database password they can be replaced outright.
if [[ "$(get_env_var .env STORAGE_PROVIDER)" != "s3" && "$KEEP_MINIO" != "yes" ]]; then
    for _key in STORAGE_ACCESS_KEY_ID STORAGE_SECRET_ACCESS_KEY; do
        case "$(get_env_var .env "$_key")" in
            ""|rustfsadmin)
                backup_env_once
                set_env_var .env "$_key" "$(rand_hex 32)"
                info "Generated a random ${_key} in .env (the bundled RustFS no longer has a default)."
                ;;
        esac
    done
fi

# Which optional services should stay scaled to 0 on this upgrade, so you
# don't have to remember and re-pass the same --scale flags you used at
# install time on every single upgrade. Anything not covered below (a custom
# scaling choice of your own) still needs to be passed through via "$@" as
# before.
SCALE_OPTS=()

# Postgres: external DB means the bundled container must never run. This is
# derived purely from DATABASE_URL — the same signal install.sh itself used
# to decide whether to start postgres in the first place — so unlike the
# services below, it needs no separate .env marker or backfill.
if [[ -n "$(get_env_var .env DATABASE_URL)" ]]; then
    SCALE_OPTS+=(--scale postgres=0)
    info "Using an external database (DATABASE_URL is set) — skipping the postgres service."
fi

# Cache: the saved connection URL is the source of truth, as in install.sh.
# Accept both bare and quoted blank dotenv values as the bundled default.
# Don't let a shell-only override disagree with the persisted scaling choice.
unset REDIS_URL
case "$(get_env_var .env REDIS_URL)" in
    ""|"''"|'""') ;;
    *)
        SCALE_OPTS+=(--scale valkey=0)
        info "Using external Redis/Valkey (REDIS_URL is set) — skipping the valkey service."
        ;;
esac

# Storage: S3, or keeping the existing MinIO container instead (see "Storage
# backend migration" above), both mean the bundled RustFS container must
# never run — same reasoning as postgres above, derived from STORAGE_PROVIDER
# for the S3 case and from KEEP_MINIO for the MinIO one.
if [[ "$(get_env_var .env STORAGE_PROVIDER)" == "s3" ]]; then
    SCALE_OPTS+=(--scale rustfs=0)
    info "Using AWS S3 (STORAGE_PROVIDER=s3 in .env) — skipping the rustfs service."
elif [[ "$KEEP_MINIO" == "yes" ]]; then
    SCALE_OPTS+=(--scale rustfs=0)
    if [[ "$HAD_MINIO_CONTAINER" == "yes" ]]; then
        info "Keeping the existing MinIO container — skipping the rustfs service."
    else
        info "STORAGE_PROVIDER=minio in .env with no bundled container behind it — skipping the rustfs service. Point STORAGE_ENDPOINT at a real, reachable object store by hand."
    fi
fi

# Backfill variables for the db-backup service introduced after this install
# was created. Installations from before that release have none of these in
# .env.
#
# BACKUP_ENABLED is the source of truth when present: it records the explicit
# choice made in install.sh (including "no, don't back up this bundled
# database"), so an upgrade must never override it. Only when it's entirely
# absent — an install that predates BACKUP_ENABLED itself — do we fall back to
# deriving a default from DATABASE_URL, mirroring the bundled-vs-external
# check in install.sh, and then record that derived choice so future upgrades
# read it back instead of re-deriving it.
if has_env_var .env BACKUP_ENABLED; then
    if [[ "$(get_env_var .env BACKUP_ENABLED)" == "false" ]]; then
        SCALE_OPTS+=(--scale db-backup=0)
        info "Database backups are disabled (BACKUP_ENABLED=false in .env) — skipping the db-backup service."
    fi
elif [[ -z "$(get_env_var .env DATABASE_URL)" ]]; then
    backup_env_once
    set_env_var .env BACKUP_ENABLED "true"
    if ! has_env_var .env BACKUP_DIR; then
        set_env_var .env BACKUP_DIR "./backups"
        info "Added BACKUP_DIR=./backups to .env."
    fi
    if ! has_env_var .env BACKUP_RETENTION_DAYS; then
        set_env_var .env BACKUP_RETENTION_DAYS "7"
        info "Added BACKUP_RETENTION_DAYS=7 to .env."
    fi
    if ! has_env_var .env BACKUP_CRON; then
        set_env_var .env BACKUP_CRON "0 2 * * *"
        info "Added BACKUP_CRON=0 2 * * * to .env (runs daily at 02:00 UTC)."
    fi
    _BACKUP_DIR="$(get_env_var .env BACKUP_DIR)"
    _BACKUP_DIR="${_BACKUP_DIR:-./backups}"
    mkdir -p "$_BACKUP_DIR"
    warn "A new db-backup service now writes a daily database dump to ${_BACKUP_DIR}. Disable with --scale db-backup=0 if you already back up this database elsewhere, or set BACKUP_ENABLED=false in .env to keep it off on future upgrades."
else
    backup_env_once
    set_env_var .env BACKUP_ENABLED "false"
    SCALE_OPTS+=(--scale db-backup=0)
    info "Using an external database (DATABASE_URL is set) — skipping the automated db-backup service."
fi

# Used by the web/agent-runner inference below: distinguishes "some services were
# intentionally scaled to 0" from "the whole stack simply isn't running right
# now" (e.g. after `docker compose down`) — in the latter case NO service has
# a container, and without this check everything would look scaled to 0 and
# an upgrade would silently bring nothing back up.
PROJECT_EVER_STARTED=0
[[ -n "$($COMPOSE_CMD --env-file .env ps -a --services 2>/dev/null)" ]] && PROJECT_EVER_STARTED=1

# Web app: PACA_WEB (written to .env by install.sh since this release) is the
# source of truth when present. Installs that predate it get a best-effort
# guess from whether a 'web' container currently exists — only attempted when
# the project has been started before at all, per PROJECT_EVER_STARTED above.
# Either way, the value is written back so future upgrades read it instead of
# re-guessing.
if has_env_var .env PACA_WEB; then
    if [[ "$(get_env_var .env PACA_WEB)" == "external" ]]; then
        SCALE_OPTS+=(--scale web=0)
        info "Web app is externally hosted (PACA_WEB=external in .env) — skipping the web service."
    fi
elif [[ "$PROJECT_EVER_STARTED" == "1" ]]; then
    backup_env_once
    if service_has_container web; then
        set_env_var .env PACA_WEB "bundled"
    else
        set_env_var .env PACA_WEB "external"
        SCALE_OPTS+=(--scale web=0)
        warn "No existing 'web' container found, and this install predates PACA_WEB being tracked in .env — assuming the web app is hosted externally and recording PACA_WEB=external. Wrong? Pass --scale web=1 on this run, then set PACA_WEB=bundled in .env so future upgrades stop guessing."
    fi
fi

# Agent Runner: same reasoning as the web app above, via PACA_AGENT_RUNNER
# (already backfilled from the legacy PACA_AI_AGENT above, if present).
if has_env_var .env PACA_AGENT_RUNNER; then
    if [[ "$(get_env_var .env PACA_AGENT_RUNNER)" == "no" ]]; then
        SCALE_OPTS+=(--scale agent-runner=0)
        info "Agent Runner is disabled (PACA_AGENT_RUNNER=no in .env) — skipping the agent-runner service."
    fi
elif [[ "$PROJECT_EVER_STARTED" == "1" ]]; then
    backup_env_once
    # Checks for a container under either name: an install old enough to
    # have neither PACA_AI_AGENT nor PACA_AGENT_RUNNER in .env may still have
    # a running 'ai-agent' container from before the migration above ran.
    if service_has_container agent-runner || service_has_container ai-agent; then
        set_env_var .env PACA_AGENT_RUNNER "yes"
    else
        set_env_var .env PACA_AGENT_RUNNER "no"
        SCALE_OPTS+=(--scale agent-runner=0)
        warn "No existing 'agent-runner' (or 'ai-agent') container found, and this install predates PACA_AGENT_RUNNER being tracked in .env — assuming Agent Runner is disabled and recording PACA_AGENT_RUNNER=no. Wrong? Pass --scale agent-runner=1 on this run, then set PACA_AGENT_RUNNER=yes in .env so future upgrades stop guessing."
    fi
fi

# Backfill SSH access. Only ever asked once per install: after this block
# runs, SSH_BASTION_PORT_RANGE_START always exists in .env (empty if
# declined), so has_env_var short-circuits every later upgrade — same
# "record the explicit choice" convention as BACKUP_ENABLED/PACA_AGENT_RUNNER
# above, needed here because these two vars have no separate boolean of their
# own (docker-compose.yml's own convention is "empty means off"). Skipped
# entirely when Agent Runner itself is disabled — there's no bastion to
# enable without it — so an agent-runner-less install is never asked and
# never gets these keys written at all.
if [[ "$(get_env_var .env PACA_AGENT_RUNNER)" != "no" ]] && ! has_env_var .env SSH_BASTION_PORT_RANGE_START; then
    backup_env_once
    heading "SSH access"
    echo "  Lets a user ssh straight into a running static environment's own sshd"
    echo "  for pair programming — a dedicated port per environment, published"
    echo "  directly on this host (no relay). Off by default."
    echo ""

    ENABLE_SSH_BASTION="no"
    yes_no ENABLE_SSH_BASTION "Enable SSH access to environments?" "${PACA_SSH_BASTION:-n}"

    if [[ "$ENABLE_SSH_BASTION" == "yes" ]]; then
        SSH_PORT_START="" SSH_PORT_END="" SSH_HOST=""
        ask SSH_PORT_START "SSH bastion port range start" "${PACA_SSH_BASTION_PORT_RANGE_START:-2200}"
        ask SSH_PORT_END "SSH bastion port range end" "${PACA_SSH_BASTION_PORT_RANGE_END:-2299}"
        # agent-runner's own validatePortRange refuses to boot on a bad
        # range — catch it here instead of at a confusing startup failure.
        if ! [[ "$SSH_PORT_START" =~ ^[0-9]+$ && "$SSH_PORT_END" =~ ^[0-9]+$ ]]; then
            die "SSH bastion port range must be numeric (got '${SSH_PORT_START}'-'${SSH_PORT_END}')."
        elif (( 10#$SSH_PORT_END < 10#$SSH_PORT_START )); then
            die "SSH bastion port range end (${SSH_PORT_END}) must be >= start (${SSH_PORT_START})."
        fi
        _SSH_HOST_DEFAULT="$(derive_bare_host "$(get_env_var .env PUBLIC_URL)")"
        ask SSH_HOST "Public host/IP to show in the ssh connect command" "${PACA_SSH_BASTION_HOST:-${_SSH_HOST_DEFAULT:-localhost}}"
        set_env_var .env SSH_BASTION_PORT_RANGE_START "$SSH_PORT_START"
        set_env_var .env SSH_BASTION_PORT_RANGE_END "$SSH_PORT_END"
        set_env_var .env SSH_BASTION_HOST "$SSH_HOST"
        info "SSH access enabled — ports ${SSH_PORT_START}-${SSH_PORT_END} on ${SSH_HOST:-<unset>}."
        warn "Make sure ports ${SSH_PORT_START}-${SSH_PORT_END} are reachable from wherever your users will ssh from (firewall/router forwarding, security group, etc.)."
    else
        set_env_var .env SSH_BASTION_PORT_RANGE_START ""
        set_env_var .env SSH_BASTION_PORT_RANGE_END ""
        info "SSH access left disabled. Enable later by setting SSH_BASTION_PORT_RANGE_START/_END (and optionally SSH_BASTION_HOST) in .env, then re-running docker compose up -d."
    fi
fi

# Remote MCP, like the other optional services: PACA_REMOTE_MCP in .env is the
# choice (set by install.sh, or by PACA_REMOTE_MCP here), and mcp-http is scaled
# to 0 unless it is yes. An install with no recorded choice is asked once,
# default yes. When remote MCP cannot work here it stays off with a warning and
# nothing is recorded, so the next run asks again once the cause is fixed.
# Runs after the compose file and the image pins above, so the checks and the
# PACA_MCP_IMAGE pin see this release.
REMOTE_MCP="$(printf '%s' "${PACA_REMOTE_MCP:-}" | tr '[:upper:]' '[:lower:]')"
case "$REMOTE_MCP" in
    y|yes) REMOTE_MCP="yes" ;;
    n|no)  REMOTE_MCP="no" ;;
    *)     REMOTE_MCP="$(mcp_val .env PACA_REMOTE_MCP)" ;;
esac
if [[ -z "$REMOTE_MCP" ]]; then
    heading "Remote MCP"
    echo "  Lets Claude connectors reach this Paca at <public URL>/mcp and sign in"
    echo "  through it. Needs an https public URL (http works on localhost only);"
    echo "  if this host cannot use it, it is left off."
    echo ""
    REMOTE_MCP="no"
    yes_no REMOTE_MCP "Enable remote MCP for Claude connectors?" "y"
fi
MCP_BLOCKED=""
if [[ "$REMOTE_MCP" == "yes" ]]; then
    MCP_BLOCKED="$(mcp_blocker "$(mcp_val .env PUBLIC_URL)" .env docker-compose.yml)"
    if [[ -n "$MCP_BLOCKED" ]]; then
        warn "Remote MCP left off: ${MCP_BLOCKED}."
        REMOTE_MCP="no"
    fi
fi
if [[ -z "$MCP_BLOCKED" ]]; then
    # Work on a copy so .env is backed up and rewritten only when it changes.
    _mcp_env="$(mktemp)"
    cat .env > "$_mcp_env"
    mcp_apply "$_mcp_env" "$REMOTE_MCP"
    if ! cmp -s .env "$_mcp_env"; then
        backup_env_once
        cat "$_mcp_env" > .env
    fi
    rm -f "$_mcp_env"
fi
# A release without the service must not be named: Compose refuses that.
if [[ "$REMOTE_MCP" == "no" ]] && mcp_compose_ok docker-compose.yml; then
    SCALE_OPTS+=(--scale mcp-http=0)
fi

# ── Pull and restart ──────────────────────────────────────────────────────────

heading "Pulling images and restarting"

# Remember which images the stack is running on *before* pulling, so they can
# be cleaned up once the new ones are up (see "Clean up old images" below).
OLD_IMAGE_IDS=()
if [[ "${PACA_PRUNE_IMAGES:-yes}" != "no" ]]; then
    # shellcheck disable=SC2086
    while IFS= read -r _id; do
        [[ -n "$_id" ]] && OLD_IMAGE_IDS+=("$_id")
    done < <($COMPOSE_CMD --env-file .env images -q 2>/dev/null || true)
    if [[ -n "$AGENT_SERVER_IMAGE_AT_START" ]]; then
        _id="$(docker image inspect --format '{{.Id}}' "$AGENT_SERVER_IMAGE_AT_START" 2>/dev/null || true)"
        [[ -n "$_id" ]] && OLD_IMAGE_IDS+=("$_id")
    fi
fi

# AGENT_SERVER_IMAGE isn't a docker-compose service, just an env var
# agent-runner reads and pulls for itself — lazily, the first time a
# conversation actually needs a sandbox (see
# services/agent-runner/internal/sandbox/sandbox.go's ensureImage). Left
# alone, that first conversation after every upgrade pays for a cold pull (or
# times out entirely on a slow link/large image) instead of just running.
# Pulling it here too, best-effort: ensureImage's own pull-on-first-use stays
# the real safety net, so a failure here only costs the win, not correctness.
if [[ "$(get_env_var .env PACA_AGENT_RUNNER)" != "no" ]]; then
    _agent_server_image="$(get_env_var .env AGENT_SERVER_IMAGE)"
    if [[ -n "$_agent_server_image" ]]; then
        info "Pre-pulling agent-server image (${_agent_server_image})..."
        docker pull "$_agent_server_image" || warn "Could not pre-pull ${_agent_server_image} — agent-runner will pull it on first use instead."
    fi
fi

# shellcheck disable=SC2086
$COMPOSE_CMD --env-file .env pull

# --remove-orphans would tear down the MinIO container KEEP_MINIO is
# deliberately keeping running (it's no longer defined in the compose file
# just downloaded, so it reads as an orphan otherwise) — see "Storage
# backend migration" above.
UP_FLAGS=(-d)
if [[ "$KEEP_MINIO" != "yes" ]]; then
    UP_FLAGS+=(--remove-orphans)
fi
# shellcheck disable=SC2086
$COMPOSE_CMD --env-file .env up "${UP_FLAGS[@]}" ${SCALE_OPTS[@]+"${SCALE_OPTS[@]}"} "$@"

# ── Clean up old images ───────────────────────────────────────────────────────
#
# Every upgrade pulls a fresh set of images but leaves the previous ones on
# disk, which eventually fills the server. Remove the images the stack was
# running on before this upgrade — only those, never unrelated images on the
# host. `docker rmi` without -f refuses anything still in use (an image the
# upgrade didn't change, a sandbox still running the old agent-server image),
# so those are simply skipped. Removing by ID also catches images left
# untagged when a pull replaced the same tag (e.g. :latest). Set
# PACA_PRUNE_IMAGES=no to keep them, e.g. to be able to roll back without
# re-pulling.

if [[ "${PACA_PRUNE_IMAGES:-yes}" != "no" && ${#OLD_IMAGE_IDS[@]} -gt 0 ]]; then
    heading "Cleaning up old images"
    _removed=0
    for _id in $(printf '%s\n' "${OLD_IMAGE_IDS[@]}" | sort -u); do
        if docker rmi "$_id" >/dev/null 2>&1; then
            _removed=$((_removed + 1))
        fi
    done
    info "Removed ${_removed} old image(s)."
fi

# ── Done ──────────────────────────────────────────────────────────────────────

echo ""
bold "╔══════════════════════════════════════════════════════════╗"
bold "║              Paca has been upgraded!                     ║"
bold "╚══════════════════════════════════════════════════════════╝"
echo ""
info "Version: ${IMAGE_TAG}"
echo ""
echo -e "${DIM}Database migrations run automatically on API startup.${RESET}"
echo ""
echo -e "  ${BOLD}Check status:${RESET}  ${COMPOSE_CMD} --env-file .env ps"
echo -e "  ${BOLD}View logs:${RESET}     ${COMPOSE_CMD} --env-file .env logs -f"
echo ""
