#!/usr/bin/env bash
# Paca Skills Installer
#
# Installs Paca's bundled skills — plus skills contributed by plugins
# enabled on your Paca instance — into every supported AI coding tool found
# on this machine, in each tool's own native Agent Skills folder format
# (agentskills.io: a directory per skill containing SKILL.md, frontmatter
# intact) wherever that's verified to work — non-lossy:
#
#   - Claude Code   → ~/.claude/skills/<name>/SKILL.md         (global)
#   - Cursor        → <project>/.cursor/skills/<name>/SKILL.md  (project-scoped by choice —
#                                                                 Cursor also supports a global
#                                                                 ~/.cursor/skills/, this
#                                                                 installer just doesn't use it)
#   - OpenCode      → ~/.config/opencode/skills/<name>/SKILL.md (global; OpenCode's own
#                                                                 documented global skills folder)
#   - Goose         → ~/.agents/skills/<name>/SKILL.md          (global; Goose's recommended
#                                                                 global skills folder — also read
#                                                                 by OpenCode, so selecting both
#                                                                 loads each skill from two places)
#   - Any AGENTS.md-reading tool (Codex, Windsurf, ...)
#                   → <project>/AGENTS.md                     (project-scoped, merged into
#                                                              a marker-delimited section so
#                                                              any other content is preserved)
#
# Gemini CLI / Google Antigravity get THREE writes, not one — see below for
# why this isn't as redundant as it looks:
#
#   - ~/.gemini/config/plugins/paca/skills/<name>/SKILL.md
#       Verified on a real Google Antigravity IDE install (documented as
#       Gemini CLI's successor) to be the format that ACTUALLY makes a skill
#       show up in its skills list and slash-command search. Antigravity's
#       real skills come from installed "plugins" — a directory under
#       ~/.gemini/config/plugins/<plugin-name>/ containing a plugin.json
#       (name/version/description/author — no skill list; skills are
#       discovered by scanning that plugin's own skills/ subfolder) — the
#       same shape as e.g. Google's own bundled ~/.gemini/config/plugins/science/
#       plugin. This script writes (once) a minimal plugin.json — the only
#       file that matters for discovery, confirmed above — for a synthetic
#       "paca" plugin, then each skill verbatim under its skills/ folder.
#       It also writes installed_version.json alongside plugin.json:
#       unverified against any doc or the science plugin (which ships
#       without one) — presumably app-written bookkeeping — but harmless to
#       include and gives the CI smoke test a real file to assert on.
#   - ~/.gemini/skills/<name>/SKILL.md
#       What Gemini CLI's own current official docs (geminicli.com) describe
#       as the native per-skill folder. Confirmed NOT read by the Antigravity
#       install tested above, across a restart — but that docs page describes
#       the classic terminal `gemini` tool specifically, not Antigravity, and
#       the terminal tool wasn't available to test. Written anyway: harmless
#       if unread, and this is the one path directly backed by that product's
#       own documentation.
#   - ~/.gemini/commands/<name>.toml
#       The pre-existing behavior from before this script's non-lossy
#       rewrite (frontmatter stripped, re-shaped into a TOML custom command).
#       Kept unconditionally alongside the two paths above so nothing that
#       already worked for a Gemini-lineage user stops working.
#
# The project-scoped targets (Cursor, AGENTS.md) are only written when this
# script is run from inside a git working tree.
#
# Skills are Agent Skills format (YAML frontmatter + markdown body). Claude
# Code, Cursor, OpenCode, Goose, and both Gemini/Antigravity SKILL.md paths get that
# content verbatim, frontmatter included. AGENTS.md and the Gemini CLI legacy
# TOML command are the two targets that still strip frontmatter and re-shape
# the content — AGENTS.md because it's a single shared file, not a per-skill
# directory; the TOML command because that format has no frontmatter concept
# at all.
#
# All skill content — both Paca's bundled defaults and anything contributed
# by an installed plugin — is fetched from a running Paca instance's API
# (GET /api/v1/skills, GET /api/v1/plugins), never from GitHub or any local
# copy, so installed content always matches the exact version that instance
# is running. This means PACA_API_URL is *required*; the script prompts for
# it interactively if not already set via env var (see below), and errors
# clearly if it's never provided.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/Paca-AI/paca/master/scripts/install-paca-skills.sh | bash
#   OR (from a local clone):
#   bash scripts/install-paca-skills.sh
#
# Export these first (both picked up automatically — no flags needed):
#   PACA_API_URL=http://localhost:8080 PACA_API_KEY=<key> bash scripts/install-paca-skills.sh
# PACA_API_KEY is optional — both endpoints this script calls are publicly
# readable — but send it if you have one, in case your deployment locks
# things down further. If you don't export PACA_API_URL and are running
# this interactively (i.e. there's a real terminal attached), the script
# prompts for both.
#
# By default, skills are installed to every platform listed above. To
# install to only some of them, either set PACA_SKILL_PLATFORMS to a
# comma/space-separated list of "claude", "gemini", "cursor", "agents",
# "opencode", "goose" (e.g. PACA_SKILL_PLATFORMS=claude,gemini), or pass --platforms=... as an
# argument (works through a pipe too: curl ... | bash -s -- --platforms=claude).
# If neither is set and there's a real terminal attached, the script prompts
# for a selection — press Enter there to install to all of them, matching
# the old default.

set -euo pipefail

REPO="Paca-AI/paca"
BRANCH="master"
CLAUDE_DIR="${HOME}/.claude/skills"
GEMINI_DIR="${HOME}/.gemini/skills"
# Legacy fallback — see the Gemini CLI note in the header comment above for why.
GEMINI_LEGACY_DIR="${HOME}/.gemini/commands"
# Google Antigravity's actual plugin-based skill mechanism — see the header
# comment above for how this was found and verified.
GEMINI_PLUGIN_DIR="${HOME}/.gemini/config/plugins/paca"
GEMINI_PLUGIN_SKILLS_DIR="${GEMINI_PLUGIN_DIR}/skills"
GEMINI_PLUGIN_VERSION="1.0.0"
OPENCODE_DIR="${HOME}/.config/opencode/skills"
GOOSE_DIR="${HOME}/.agents/skills"

PACA_API_URL="${PACA_API_URL:-}"
PACA_API_KEY="${PACA_API_KEY:-}"

GREEN='\033[0;32m'
YELLOW='\033[1;33m'
RED='\033[0;31m'
CYAN='\033[0;36m'
NC='\033[0m'

info()    { echo -e "${CYAN}[paca]${NC} $*"; }
success() { echo -e "${GREEN}[paca]${NC} $*"; }
warn()    { echo -e "${YELLOW}[paca]${NC} $*" >&2; }
error()   { echo -e "${RED}[paca] ERROR:${NC} $*" >&2; }

echo ""
echo "  🦙 Paca Skills Installer"
echo "  ────────────────────────────────────"
echo ""

# fetch_optional URL DEST [API_KEY] — best-effort download; returns nonzero
# on failure instead of aborting, so callers decide what's fatal.
#
# The key is sent as X-API-Key, not "Authorization: Bearer" — a Paca API key
# is never a valid JWT, and the API's optional-auth middleware only degrades
# gracefully (silently ignoring a bad/unrecognized credential) for API-key-
# shaped auth. An invalid Bearer token fails JWT verification and 401s
# unconditionally, even on a route that otherwise allows anonymous access —
# so sending it as Bearer would make providing *any* key always fail.
fetch_optional() {
  local url="$1" dest="$2" key="${3:-}"
  if command -v curl &>/dev/null; then
    if [[ -n "$key" ]]; then
      curl -fsSL --max-time 30 -H "X-API-Key: ${key}" "$url" -o "$dest"
    else
      curl -fsSL --max-time 30 "$url" -o "$dest"
    fi
  elif command -v wget &>/dev/null; then
    if [[ -n "$key" ]]; then
      wget -q --timeout=30 --header="X-API-Key: ${key}" -O "$dest" "$url"
    else
      wget -q --timeout=30 -O "$dest" "$url"
    fi
  else
    return 1
  fi
}

# fetch_with_status URL DEST [API_KEY] — like fetch_optional, but also
# records the actual HTTP status code into LAST_FETCH_STATUS ("000" if no
# response was received at all, e.g. connection refused). Used for the two
# Paca API list calls (GET /api/v1/skills, GET /api/v1/plugins): unlike
# every other fetch in this script, those responses tell us whether a
# *provided* PACA_API_KEY was actually rejected (401) — a real problem worth
# stopping for — versus the instance simply being unreachable, which is
# otherwise treated as a soft/hard skip depending on the caller.
LAST_FETCH_STATUS="000"
fetch_with_status() {
  local url="$1" dest="$2" key="${3:-}"
  LAST_FETCH_STATUS="000"
  if command -v curl &>/dev/null; then
    if [[ -n "$key" ]]; then
      LAST_FETCH_STATUS="$(curl -sSL --max-time 30 -o "$dest" -w '%{http_code}' -H "X-API-Key: ${key}" "$url" 2>/dev/null || true)"
    else
      LAST_FETCH_STATUS="$(curl -sSL --max-time 30 -o "$dest" -w '%{http_code}' "$url" 2>/dev/null || true)"
    fi
  elif command -v wget &>/dev/null; then
    local stderr_log
    stderr_log="$(mktemp)"
    if [[ -n "$key" ]]; then
      wget -S --timeout=30 --header="X-API-Key: ${key}" -O "$dest" "$url" 2>"${stderr_log}" || true
    else
      wget -S --timeout=30 -O "$dest" "$url" 2>"${stderr_log}" || true
    fi
    LAST_FETCH_STATUS="$(grep -m1 -oE 'HTTP/[0-9.]+ [0-9]{3}' "${stderr_log}" | awk '{print $2}' || true)"
    [[ -z "${LAST_FETCH_STATUS}" ]] && LAST_FETCH_STATUS="000"
    rm -f "${stderr_log}"
  else
    return 1
  fi
  [[ "${LAST_FETCH_STATUS}" == 2* ]]
}

# to_lower STR — portable lowercasing. `${var,,}` (bash 4+) would do this in
# one step, but the system /bin/bash on macOS is still 3.2 (last GPLv2
# release), and this script is meant to run via `curl | bash` there too.
to_lower() {
  printf '%s' "$1" | tr '[:upper:]' '[:lower:]'
}

# extract_origin URL — sets URL_SCHEME, URL_HOST (lowercase, no trailing dot)
# and URL_PORT (empty for the scheme's default). Fails on anything that is not a
# plain http(s) URL, so that the host checked here is the host curl connects to:
# no userinfo, backslashes or percent-encoding in the authority.
extract_origin() {
  local url="$1" rest authority host port=""
  [[ "${url}" == *://* && "${url}" != *\\* ]] || return 1
  URL_SCHEME="$(to_lower "${url%%://*}")"
  [[ "${URL_SCHEME}" == "http" || "${URL_SCHEME}" == "https" ]] || return 1
  rest="${url#*://}"
  authority="$(to_lower "${rest%%[/?#]*}")"
  if [[ "${authority}" == \[*\]* ]]; then
    host="${authority%%]*}]"
    rest="${authority#*]}"
  else
    host="${authority%%:*}"
    rest="${authority#"${host}"}"
  fi
  if [[ -n "${rest}" ]]; then
    [[ "${rest}" =~ ^:[0-9]*$ ]] || return 1
    port="${rest#:}"
  fi
  local LC_ALL=C
  [[ "${host}" =~ ^([a-z0-9._-]+|\[[0-9a-f:.]+\])$ ]] || return 1
  case "${URL_SCHEME}:${port}" in
    http:80|https:443) port="" ;;
  esac
  URL_HOST="${host%.}"
  URL_PORT="${port}"
}

# is_ipv4 HOST — a dotted quad in its canonical form.
is_ipv4() {
  local octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
  [[ "$1" =~ ^(${octet}\.){3}${octet}$ ]]
}

is_loopback_host() {
  case "$1" in
    localhost|\[::1\]) return 0 ;;
    127.*) is_ipv4 "$1" ;;
    *) return 1 ;;
  esac
}

# is_public_host HOST — false for anything that names this machine or a private
# network. IPv6 literals are refused outright, and so is every other spelling of
# an IPv4 address (127.1, 2130706433, 0x7f000001).
is_public_host() {
  local host="$1" last="${1##*.}"
  case "${host}" in
    ""|\[*|localhost|*.localhost) return 1 ;;
  esac
  [[ "${last}" =~ ^([0-9]+|0x[0-9a-f]*)$ ]] || return 0
  is_ipv4 "${host}" || return 1
  case "${host}" in
    0.*|10.*|127.*|169.254.*|192.168.*|192.0.0.*|198.18.*|198.19.*) return 1 ;;
    172.1[6-9].*|172.2[0-9].*|172.3[01].*) return 1 ;;
    100.6[4-9].*|100.[7-9][0-9].*|100.1[01][0-9].*|100.12[0-7].*) return 1 ;;
    22[4-9].*|2[3-5][0-9].*) return 1 ;;
  esac
  return 0
}

# plugin_url_allowed URL — the same rules apps/mcp/src/plugin-loader.ts's
# resolveImportUrl applies to plugin URLs: a plugin manifest is admin-installed
# but still untrusted, and what it points at here gets installed as a local
# skill. The configured Paca instance is allowed; any other host must be a
# public https one, or plain http between loopback addresses. This is a static
# check: unlike the TypeScript guard it does not resolve DNS names.
plugin_url_allowed() {
  local url="$1" api="${PACA_API_URL%/}" scheme host port
  # Under the configured URL, nothing after the slash can change the host.
  [[ "${url}" == "${api}/"* ]] && return 0

  extract_origin "${url}" || return 1
  scheme="${URL_SCHEME}" host="${URL_HOST}" port="${URL_PORT}"
  [[ "${api}" == *://* ]] || api="http://${api}"
  # Userinfo in the operator's own URL is not part of its origin.
  local api_rest="${api#*://}"
  local api_authority="${api_rest%%/*}"
  extract_origin "${api%%://*}://${api_authority##*@}" || return 1

  [[ "${host}" == "${URL_HOST}" && "${port}" == "${URL_PORT}" ]] && return 0
  if [[ "${scheme}" == "https" ]]; then
    is_public_host "${host}"
  else
    is_loopback_host "${host}" && is_loopback_host "${URL_HOST}"
  fi
}

# fetch_plugin_skill URL DEST — like fetch_optional without a key, but follows
# redirects itself so that each hop passes plugin_url_allowed.
fetch_plugin_skill() {
  local url="$1" dest="$2" status next out log
  for _ in 1 2 3 4 5 6; do
    if ! plugin_url_allowed "${url}"; then
      warn "Refusing to fetch '${url}': disallowed host"
      return 1
    fi
    if command -v curl &>/dev/null; then
      out="$(curl -gsS --max-time 30 -o "${dest}" -w '%{http_code} %{redirect_url}' "${url}")" || return 1
      status="${out%% *}"
      next="${out#* }"
    else
      log="$(mktemp)"
      wget -S --max-redirect=0 --timeout=30 -O "${dest}" "${url}" 2>"${log}" || true
      status="$(awk '$1 ~ /^HTTP\// { print $2; exit }' "${log}")"
      next="$(awk 'tolower($1) == "location:" { print $2; exit }' "${log}" | tr -d '\r')"
      rm -f "${log}"
      if [[ "${next}" == /[!/]* ]]; then
        out="${url#*://}"
        next="${url%%://*}://${out%%[/?#]*}${next}"
      fi
    fi
    case "${status}" in
      2??) return 0 ;;
      301|302|303|307|308) url="${next}" ;;
      *) return 1 ;;
    esac
  done
  return 1
}

# valid_skill_name NAME — the pattern the API applies to skill names. The name
# becomes a directory or file name under each tool's skills folder.
valid_skill_name() {
  local LC_ALL=C pattern='^[a-z0-9]+(-[a-z0-9]+)*$'
  [[ "$1" =~ $pattern ]]
}

if ! command -v curl &>/dev/null && ! command -v wget &>/dev/null; then
  echo "Error: curl or wget is required. Install one and re-run." >&2
  exit 1
fi

# ─── Platform selection ─────────────────────────────────────────────────────

ALL_PLATFORMS="claude gemini cursor agents opencode goose"
PACA_SKILL_PLATFORMS="${PACA_SKILL_PLATFORMS:-}"

# --platforms=... overrides PACA_SKILL_PLATFORMS — only relevant when this
# script is invoked with args, e.g. `bash scripts/install-paca-skills.sh
# --platforms=claude,gemini` or, through a pipe, `curl ... | bash -s --
# --platforms=claude,gemini` (args after `--` reach the piped script, not
# the outer `bash` invocation).
for arg in "$@"; do
  case "${arg}" in
    --platforms=*) PACA_SKILL_PLATFORMS="${arg#*=}" ;;
  esac
done

# normalize_platforms LIST — validates and echoes a space-separated,
# deduplicated subset of ALL_PLATFORMS; returns nonzero if LIST contains no
# recognized platform at all (an unrecognized token alone, e.g. a typo, is
# warned about rather than treated as fatal — the run still proceeds with
# whatever else was recognized). Accepts "1"-"6" as aliases for
# claude/gemini/cursor/agents/opencode/goose too, matching the numbered menu the
# interactive prompt shows — resolved per token here (not by substituting
# digits in the raw string first), so e.g. "1,4" or "1 4" unambiguously
# means claude+agents.
normalize_platforms() {
  local raw="$1" tok matched=false
  local out=""
  for tok in ${raw//,/ }; do
    tok="$(to_lower "${tok}")"
    case "${tok}" in
      all) out="${ALL_PLATFORMS}"; matched=true; continue ;;
      1) tok=claude ;;
      2) tok=gemini ;;
      3) tok=cursor ;;
      4) tok=agents ;;
      5) tok=opencode ;;
      6) tok=goose ;;
      claude|gemini|cursor|agents|opencode|goose) ;;
      "") continue ;;
      *)
        warn "Unrecognized platform '${tok}' — ignoring it (valid: claude, gemini, cursor, agents, opencode, goose, all, or 1-6)"
        continue
        ;;
    esac
    case " ${out} " in
      *" ${tok} "*) ;; # already present — dedup without an associative array
      *) out+="${out:+ }${tok}" ;;
    esac
    matched=true
  done
  $matched || return 1
  printf '%s' "${out}"
}

if [[ -n "${PACA_SKILL_PLATFORMS}" ]]; then
  if ! PACA_SKILL_PLATFORMS="$(normalize_platforms "${PACA_SKILL_PLATFORMS}")"; then
    error "PACA_SKILL_PLATFORMS/--platforms contained no recognized platform (valid: claude, gemini, cursor, agents, opencode, goose, all)."
    exit 1
  fi
elif { : < /dev/tty; } 2>/dev/null; then
  echo ""
  info "Which platforms should skills be installed to?"
  info "  1) claude  — Claude Code   (~/.claude/skills/)"
  info "  2) gemini  — Gemini CLI / Antigravity (~/.gemini/config/plugins/paca/skills/)"
  info "  3) cursor  — Cursor        (project-scoped, needs a git working tree)"
  info "  4) agents  — AGENTS.md     (project-scoped, needs a git working tree)"
  info "  5) opencode — OpenCode     (~/.config/opencode/skills/)"
  info "  6) goose   — Goose         (~/.agents/skills/; OpenCode also reads this, so 5+6 duplicates skills)"
  read -r -p "  Enter numbers or names, space/comma-separated (Enter for all): " platform_choice < /dev/tty
  echo ""
  if [[ -z "${platform_choice// /}" ]]; then
    PACA_SKILL_PLATFORMS="${ALL_PLATFORMS}"
  elif ! PACA_SKILL_PLATFORMS="$(normalize_platforms "${platform_choice}")"; then
    error "No recognized platform in that selection — re-run and choose from: claude, gemini, cursor, agents, opencode, goose (or 1-6)."
    exit 1
  fi
else
  PACA_SKILL_PLATFORMS="${ALL_PLATFORMS}"
fi

INSTALL_CLAUDE=false
INSTALL_GEMINI=false
INSTALL_CURSOR=false
INSTALL_AGENTS=false
INSTALL_OPENCODE=false
INSTALL_GOOSE=false
for tok in ${PACA_SKILL_PLATFORMS}; do
  case "${tok}" in
    claude) INSTALL_CLAUDE=true ;;
    gemini) INSTALL_GEMINI=true ;;
    cursor) INSTALL_CURSOR=true ;;
    agents) INSTALL_AGENTS=true ;;
    opencode) INSTALL_OPENCODE=true ;;
    goose) INSTALL_GOOSE=true ;;
  esac
done
info "Installing to: ${PACA_SKILL_PLATFORMS// /, }"

if $INSTALL_CLAUDE; then mkdir -p "${CLAUDE_DIR}"; fi
if $INSTALL_OPENCODE; then mkdir -p "${OPENCODE_DIR}"; fi
if $INSTALL_GOOSE; then mkdir -p "${GOOSE_DIR}"; fi
if $INSTALL_GEMINI; then
  mkdir -p "${GEMINI_DIR}" "${GEMINI_LEGACY_DIR}" "${GEMINI_PLUGIN_SKILLS_DIR}"
  # Written once per run, not per skill — this is the plugin package's own
  # metadata, not a skill. See the header comment for why this file (plus
  # the skills/ subfolder populated below) is what actually makes Antigravity
  # recognize "paca" as an installed plugin and list its skills.
  cat > "${GEMINI_PLUGIN_DIR}/plugin.json" <<PLUGIN_JSON
{
  "name": "paca",
  "version": "${GEMINI_PLUGIN_VERSION}",
  "description": "Paca project management skills, installed by scripts/install-paca-skills.sh.",
  "author": { "name": "Paca-AI" },
  "repository": "https://github.com/${REPO}",
  "license": "MIT"
}
PLUGIN_JSON
  printf '{"version": "%s"}' "${GEMINI_PLUGIN_VERSION}" > "${GEMINI_PLUGIN_DIR}/installed_version.json"
fi

# Project-scope detection — Cursor has no global commands directory, and
# AGENTS.md is a project-root convention, so both only make sense relative
# to a specific working tree, and only if the user actually selected one of
# them.
PROJECT_ROOT=""
if $INSTALL_CURSOR || $INSTALL_AGENTS; then
  if git rev-parse --is-inside-work-tree &>/dev/null; then
    PROJECT_ROOT="$(git rev-parse --show-toplevel)"
    if $INSTALL_CURSOR; then mkdir -p "${PROJECT_ROOT}/.cursor/skills"; fi
    project_targets="AGENTS.md"
    if $INSTALL_CURSOR && $INSTALL_AGENTS; then
      project_targets="Cursor skills + AGENTS.md"
    elif $INSTALL_CURSOR; then
      project_targets="Cursor skills"
    fi
    info "Project detected (${PROJECT_ROOT}) — also installing ${project_targets} there"
  else
    warn "cursor/agents selected, but not inside a git project — both are project-scoped, so they'll be skipped this run."
  fi
fi

AGENTS_TMP=""
# Names already appended to AGENTS_TMP, one per line — guards against the
# same skill being installed twice (once mislabeled "bundled" via
# GET /api/v1/skills, which now also returns plugin skills, then again
# correctly labeled "plugin:<name>" via GET /api/v1/plugins) from producing
# a duplicate "## /{name}" section in the regenerated AGENTS.md. A plain
# temp file, not a bash associative array, so this still works under
# macOS's default bash 3.2.
AGENTS_SEEN_TMP=""
SUMMARY_TMP="$(mktemp)"
if [[ -n "${PROJECT_ROOT}" ]] && $INSTALL_AGENTS; then
  AGENTS_TMP="$(mktemp)"
  AGENTS_SEEN_TMP="$(mktemp)"
fi
cleanup() { rm -f "${AGENTS_TMP:-}" "${AGENTS_SEEN_TMP:-}" "${SUMMARY_TMP}"; }
trap cleanup EXIT

# ─── PACA_API_URL / PACA_API_KEY (if not already set) ──────────────────────

# Every skill this script installs — bundled and plugin-contributed alike —
# comes from a running Paca instance's API, so PACA_API_URL is required.
#
# Piped runs (curl | bash) have stdin consumed by the pipe, not the user's
# keyboard, so read from /dev/tty directly — the classic fix used by
# rustup/nvm-style installers — and only if a controlling terminal actually
# exists. A fully non-interactive run (CI, a Docker build, etc. with no tty
# at all) falls straight through instead of hanging, and fails with a clear
# error a few lines down instead of a `/dev/tty` crash. This has to actually
# attempt to open /dev/tty (redirecting a no-op into it) rather than just
# test `-r /dev/tty` — the device node's permission bits read as readable
# even with no controlling terminal attached, so `-r` alone doesn't catch
# that case.
if [[ -z "${PACA_API_URL}" ]] && { : < /dev/tty; } 2>/dev/null; then
  echo ""
  info "No PACA_API_URL set. This installer needs a running Paca instance to"
  info "fetch skills from."
  read -r -p "  Paca instance URL (e.g. http://localhost:8080): " PACA_API_URL < /dev/tty
  if [[ -n "${PACA_API_URL}" ]]; then
    if [[ -z "${PACA_API_KEY}" ]]; then
      info "API key is optional — both endpoints this script calls are publicly"
      info "readable — but send one in case your deployment locks things down further."
      read -rs -p "  Paca API key (press Enter to skip): " PACA_API_KEY < /dev/tty
      echo ""
    fi
  fi
  echo ""
fi

# ─── Frontmatter helpers ────────────────────────────────────────────────────

strip_frontmatter() {
  awk 'NR==1 && /^---$/{skip=1; next} skip && /^---$/{skip=0; next} !skip' "$1"
}

frontmatter_field() {
  local file="$1" field="$2"
  awk -v field="$field" '
    NR==1 && /^---$/ { infm=1; next }
    infm && /^---$/  { exit }
    infm && index($0, field ":") == 1 {
      sub("^" field ":[ \t]*", "")
      print
      exit
    }
  ' "$file"
}

# TOML basic ("...") strings need backslash/quote escaping; used for the
# short single-line `description` field in the Gemini CLI legacy fallback.
toml_basic_string() {
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

# ─── Install one skill into every target ───────────────────────────────────
# $1 = skill name (from the directory / manifest / plugin declaration —
#      authoritative, never re-derived from frontmatter)
# $2 = path to the raw SKILL.md (with frontmatter) on local disk
# $3 = label for logging/summary (e.g. "bundled" or "plugin:com.paca.example")
install_one_skill() {
  local name="$1" raw="$2" label="$3"
  local description body

  description="$(frontmatter_field "${raw}" "description")"
  body="$(strip_frontmatter "${raw}")"

  # Claude Code, Cursor, and Gemini CLI's native folder: each tool's own
  # native Agent Skills folder format (agentskills.io) — the raw SKILL.md is
  # copied verbatim, frontmatter included, into a directory named after the
  # skill. Non-lossy: nothing is stripped or re-shaped here.
  if $INSTALL_CLAUDE; then
    mkdir -p "${CLAUDE_DIR}/${name}"
    cp "${raw}" "${CLAUDE_DIR}/${name}/SKILL.md"
  fi

  # OpenCode and Goose: same native Agent Skills folder format, verbatim.
  if $INSTALL_OPENCODE; then
    mkdir -p "${OPENCODE_DIR}/${name}"
    cp "${raw}" "${OPENCODE_DIR}/${name}/SKILL.md"
  fi
  if $INSTALL_GOOSE; then
    mkdir -p "${GOOSE_DIR}/${name}"
    cp "${raw}" "${GOOSE_DIR}/${name}/SKILL.md"
  fi

  if $INSTALL_GEMINI; then
    # The verified-working path — see the header comment. plugin.json and
    # installed_version.json for the enclosing "paca" plugin are already
    # written once, above, before this loop starts.
    mkdir -p "${GEMINI_PLUGIN_SKILLS_DIR}/${name}"
    cp "${raw}" "${GEMINI_PLUGIN_SKILLS_DIR}/${name}/SKILL.md"

    mkdir -p "${GEMINI_DIR}/${name}"
    cp "${raw}" "${GEMINI_DIR}/${name}/SKILL.md"

    # Legacy fallback — see the Gemini CLI note in the header comment for
    # why this stays alongside the native folder above instead of replacing
    # it. `prompt` uses a literal '''...''' multi-line string (zero escaping)
    # since skill bodies routinely contain double quotes (JSON snippets,
    # etc.); `description` uses a basic "..." string since it's a short
    # single line where backslash/quote escaping is cheap and reliable.
    if printf '%s' "${body}" | grep -qF "'''"; then
      warn "Skill '${name}' body contains ''' — cannot safely embed as a TOML literal string, skipping the Gemini CLI legacy command for it"
    else
      {
        printf 'description = "%s"\n' "$(toml_basic_string "${description}")"
        printf "prompt = '''\n%s\n'''\n" "${body}"
      } > "${GEMINI_LEGACY_DIR}/${name}.toml"
    fi
  fi

  # Cursor — project-scoped only.
  if $INSTALL_CURSOR && [[ -n "${PROJECT_ROOT}" ]]; then
    mkdir -p "${PROJECT_ROOT}/.cursor/skills/${name}"
    cp "${raw}" "${PROJECT_ROOT}/.cursor/skills/${name}/SKILL.md"
  fi

  # AGENTS.md — project-scoped only, and (along with the Gemini CLI legacy
  # fallback above) one of the two targets that still use the stripped
  # `body`: it's a single shared file, not a per-skill directory, so each
  # skill becomes a plain markdown section rather than getting its own
  # SKILL.md. Skip a name already appended (see AGENTS_SEEN_TMP above)
  # instead of duplicating its section.
  if $INSTALL_AGENTS && [[ -n "${AGENTS_TMP}" ]] && ! grep -qxF "${name}" "${AGENTS_SEEN_TMP}"; then
    printf '%s\n' "${name}" >> "${AGENTS_SEEN_TMP}"
    {
      printf '## /%s\n\n' "${name}"
      [[ -n "${description}" ]] && printf '_%s_\n\n' "${description}"
      printf '%s\n\n' "${body}"
    } >> "${AGENTS_TMP}"
  fi

  printf '  %-22s %s [%s]\n' "/${name}" "${description}" "${label}" >> "${SUMMARY_TMP}"
  success "Installed: ${name} [${label}]"
}

# ─── Bundled skills ─────────────────────────────────────────────────────────

# Bundled skills come from the Paca instance's own API (GET /api/v1/skills),
# not GitHub or a local copy, so the content installed always matches the
# exact version that instance is running. There is nothing else to fall
# back on if it's missing or fails.
if [[ -z "${PACA_API_URL}" ]]; then
  error "PACA_API_URL is required to install skills."
  error "Export it (and optionally PACA_API_KEY), or answer the prompt above, and re-run."
  exit 1
fi
if ! command -v jq &>/dev/null; then
  error "jq is required to install skills from the Paca API — install it and re-run."
  exit 1
fi

info "Fetching bundled skills from ${PACA_API_URL}..."
skills_json="$(mktemp)"
if ! fetch_with_status "${PACA_API_URL%/}/api/v1/skills" "${skills_json}" "${PACA_API_KEY}"; then
  if [[ "${LAST_FETCH_STATUS}" == "401" ]]; then
    error "${PACA_API_URL}/api/v1/skills rejected the request (401 Unauthorized)."
    error "Either PACA_API_KEY is wrong, or this deployment requires authentication that wasn't provided."
    error "Check the key (Paca → Account → API keys) and re-run."
  else
    error "Could not fetch skills from ${PACA_API_URL}/api/v1/skills (status: ${LAST_FETCH_STATUS})."
    error "Check the URL is correct and the instance is reachable, then re-run."
  fi
  rm -f "${skills_json}"
  exit 1
fi

# paca-workflow was renamed paca-automation; remove every artifact of the
# retired skill so a stale copy doesn't keep documenting removed tools.
for retired_dir in "${CLAUDE_DIR}" "${OPENCODE_DIR}" "${GOOSE_DIR}" "${GEMINI_DIR}" "${GEMINI_PLUGIN_SKILLS_DIR}"; do
  [[ -f "${retired_dir}/paca-workflow/SKILL.md" ]] && rm -rf "${retired_dir}/paca-workflow"
done
rm -f "${GEMINI_LEGACY_DIR}/paca-workflow.toml"
if [[ -n "${PROJECT_ROOT}" ]]; then
  rm -rf "${PROJECT_ROOT}/.cursor/skills/paca-workflow"
fi

bundled_count=0
while IFS= read -r skill_obj; do
  name="$(jq -r '.name' <<<"${skill_obj}")"
  [[ -z "${name}" || "${name}" == "null" ]] && continue
  if ! valid_skill_name "${name}"; then
    warn "Skipping a skill with an invalid name: ${name}"
    continue
  fi
  raw="$(mktemp)"
  # -j (join-output), not -r: -r appends its own trailing newline after the
  # value regardless of whether the string already ends in one, which used
  # to be invisible (every previous target re-shaped or stripped the body
  # anyway) but would silently add a spurious blank line to the
  # byte-for-byte-verbatim SKILL.md files install_one_skill now writes for
  # Claude Code, Cursor, and both Gemini/Antigravity paths.
  jq -j '.content' <<<"${skill_obj}" > "${raw}"
  install_one_skill "${name}" "${raw}" "bundled"
  rm -f "${raw}"
  bundled_count=$((bundled_count + 1))
done < <(jq -c '.data.skills[]' "${skills_json}")
rm -f "${skills_json}"

if [[ "${bundled_count}" -eq 0 ]]; then
  error "${PACA_API_URL} returned no bundled skills — this looks like a bug on that instance, not something to retry."
  exit 1
fi

# ─── Plugin-contributed skills ──────────────────────────────────────────────

# Set whenever the fetch itself doesn't fully succeed (unreachable instance,
# etc.) — printed as a caveat in the final summary instead of letting a
# blanket "Installation complete!" imply everything succeeded. Not fatal:
# bundled skills (above) are already independently complete by this point.
PLUGIN_SKILLS_NOTE=""

# Set only on a 401 from GET /api/v1/plugins — unlike every other failure
# mode here (unreachable instance, missing jq, no plugin skills to install),
# a 401 means the request *did* reach the server and was explicitly
# rejected: either PACA_API_KEY is wrong, or this deployment requires
# authentication that wasn't provided. That's worth stopping for rather than
# quietly degrading like the rest of this script does — checked at the very
# end, after bundled skills (already independently complete by this point)
# get their normal summary, so a bad key doesn't also hide what did work.
FATAL_ERROR=""

# PACA_API_URL, jq, and curl/wget are all already confirmed present by this
# point (checked above for bundled skills, which are never optional) — the
# only thing that can still go wrong here is the /api/v1/plugins call itself.
info "Checking ${PACA_API_URL} for plugin-contributed skills..."
plugins_json="$(mktemp)"
if fetch_with_status "${PACA_API_URL%/}/api/v1/plugins" "${plugins_json}" "${PACA_API_KEY}"; then
  plugin_skill_count=0
  while IFS=$'\t' read -r plugin_name base_url skill_name; do
    [[ -z "${skill_name}" ]] && continue
    if ! valid_skill_name "${skill_name}"; then
      warn "Plugin '${plugin_name}' declares an invalid skill name — skipping it."
      continue
    fi
    case "${base_url}" in
      *://*) resolved_base="${base_url}" ;;
      /*) resolved_base="${PACA_API_URL%/}${base_url}" ;;
      *)
        warn "Plugin '${plugin_name}' declares skills baseUrl '${base_url}', which is neither a URL nor a path — skipping its skills"
        continue
        ;;
    esac
    skill_raw="$(mktemp)"
    if fetch_plugin_skill "${resolved_base%/}/${skill_name}/SKILL.md" "${skill_raw}"; then
      install_one_skill "${skill_name}" "${skill_raw}" "plugin:${plugin_name}"
      plugin_skill_count=$((plugin_skill_count + 1))
    else
      warn "Failed to fetch skill '${skill_name}' from plugin '${plugin_name}' — skipping it."
    fi
    rm -f "${skill_raw}"
  done < <(jq -r '
    (.data.plugins // [])[]
    | select(.enabled == true)
    | select(.manifest.skills != null)
    | .name as $p
    | (.manifest.skills.baseUrl // "") as $b
    | (.manifest.skills.names // [])[]
    | [$p, $b, .] | @tsv
  ' "${plugins_json}")
  if [[ "${plugin_skill_count}" -eq 0 ]]; then
    info "No plugin-contributed skills found (no enabled plugin declares a skills section)."
  fi
elif [[ "${LAST_FETCH_STATUS}" == "401" ]]; then
  error "${PACA_API_URL}/api/v1/plugins rejected the request (401 Unauthorized)."
  error "Either PACA_API_KEY is wrong, or this deployment requires authentication that wasn't provided."
  error "Check the key (Paca → Account → API keys) and re-run."
  FATAL_ERROR="Authentication to ${PACA_API_URL} failed (401) — plugin-contributed skills were not installed."
else
  warn "Could not reach ${PACA_API_URL}/api/v1/plugins — skipping plugin-contributed skills."
  PLUGIN_SKILLS_NOTE="Could not reach ${PACA_API_URL} — plugin-contributed skills were NOT installed, only bundled skills were. Check the URL (and API key, if your deployment needs one) and re-run."
fi
rm -f "${plugins_json}"

# ─── AGENTS.md merge (project-scoped only) ─────────────────────────────────

if [[ -n "${PROJECT_ROOT}" && -n "${AGENTS_TMP}" ]]; then
  agents_file="${PROJECT_ROOT}/AGENTS.md"
  begin_marker="<!-- BEGIN PACA SKILLS (managed by scripts/install-paca-skills.sh — do not edit this section by hand) -->"
  end_marker="<!-- END PACA SKILLS -->"
  block_tmp="$(mktemp)"
  {
    printf '%s\n\n' "${begin_marker}"
    printf '# Paca Skills\n\n'
    # shellcheck disable=SC2016 # literal backticks for markdown code formatting, not shell expansion
    printf '%s\n\n' 'Installed by `scripts/install-paca-skills.sh`. Re-run it to refresh this section.'
    cat "${AGENTS_TMP}"
    printf '%s\n' "${end_marker}"
  } > "${block_tmp}"

  if [[ -f "${agents_file}" ]] && grep -qF "${begin_marker}" "${agents_file}"; then
    awk -v begin="${begin_marker}" -v end="${end_marker}" -v blockfile="${block_tmp}" '
      $0 == begin { while ((getline line < blockfile) > 0) print line; close(blockfile); skip=1; next }
      $0 == end && skip { skip=0; next }
      skip { next }
      { print }
    ' "${agents_file}" > "${agents_file}.tmp"
    mv "${agents_file}.tmp" "${agents_file}"
  else
    [[ -f "${agents_file}" ]] && printf '\n' >> "${agents_file}"
    cat "${block_tmp}" >> "${agents_file}"
  fi
  rm -f "${block_tmp}"
  success "Updated: ${agents_file}"
fi

# ─── Summary ────────────────────────────────────────────────────────────────

echo ""
if [[ -n "${FATAL_ERROR}" ]]; then
  error "${FATAL_ERROR}"
  echo ""
  warn "Bundled skills below still installed successfully — only the plugin-contributed step failed."
elif [[ -n "${PLUGIN_SKILLS_NOTE}" ]]; then
  warn "${PLUGIN_SKILLS_NOTE}"
  echo ""
  success "Bundled skills installed — see the warning above for what didn't complete."
else
  success "Installation complete!"
fi
echo ""
echo "  Installed skills:"
echo "  ──────────────────────────────────────────────────────────────────────"
# GET /api/v1/skills (the "bundled" fetch above) now also returns plugin-
# contributed skills alongside Paca's own, so a plugin skill gets installed
# twice: once here labeled "bundled" (technically installed, but mislabeled
# — it came from a plugin), then again below labeled "plugin:<name>" (the
# correct label, from resolving it via GET /api/v1/plugins). Both writes are
# identical content to the same file, so nothing is functionally wrong, but
# printing both lines would be confusing. Keep the last (correctly labeled)
# occurrence per skill name while preserving overall order — the classic
# reverse/dedupe-first/reverse idiom, since `awk '!seen[$1]++'` alone would
# keep the first (mislabeled) occurrence instead.
tac "${SUMMARY_TMP}" | awk '!seen[$1]++' | tac
echo ""
echo "  Where they went:"
$INSTALL_CLAUDE && echo "    Claude Code   → ${CLAUDE_DIR}/"
$INSTALL_OPENCODE && echo "    OpenCode      → ${OPENCODE_DIR}/"
$INSTALL_GOOSE && echo "    Goose         → ${GOOSE_DIR}/"
$INSTALL_GEMINI && echo "    Gemini CLI    → ${GEMINI_PLUGIN_SKILLS_DIR}/ (Antigravity plugin, verified) + ${GEMINI_DIR}/ + ${GEMINI_LEGACY_DIR}/ (unverified fallbacks)"
if [[ -n "${PROJECT_ROOT}" ]]; then
  $INSTALL_CURSOR && echo "    Cursor        → ${PROJECT_ROOT}/.cursor/skills/"
  $INSTALL_AGENTS && echo "    AGENTS.md     → ${PROJECT_ROOT}/AGENTS.md"
fi
echo ""
echo "  Next step: configure the Paca MCP server (needed for the /paca* commands to work)."
echo "  In a Claude Code session, run:  /paca-setup"
echo ""
echo "  Or add the MCP server manually:"
echo ""
echo "    claude mcp add paca \\"
echo "      --env PACA_API_KEY=<your-api-key> \\"
echo "      --env PACA_API_URL=<your-paca-url> \\"
echo "      -- npx -y @paca-ai/paca-mcp"
echo ""
echo "  Docs: https://github.com/${REPO}/blob/${BRANCH}/docs/guides/install-skills.md"
echo ""

if [[ -n "${FATAL_ERROR}" ]]; then
  exit 1
fi
