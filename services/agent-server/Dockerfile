# Sandbox image for `llm`-type agent conversations under
# services/agent-runner — the Goose-based replacement for this directory's
# old OpenHands-based Dockerfile (same filename, different content —
# removed along with services/ai-agent itself). This is now the only
# sandbox image in this directory and the one every deployment surface
# (dev/prod/e2e compose, CD) actually builds and publishes.
#
# Pinned by DIGEST to the ghcr.io/aaif-goose/goose:1.51.0 release tag's own
# manifest (bumped from 1.50.1, 2026-12-21) — required for OpenCode Go:
# 1.50.1's opencode_go declarative provider did not send the required
# `x-opencode-session` header, so every live request failed with 400
# MissingSessionID. v1.51.0 added `session_id_header_override` to its
# opencode_go definition (aaif-goose/goose PR #11944, "Send session ID header
# for OpenCode Go"); verified live below, 1.50.1 reproduced the 400 and
# 1.51.0 advanced to the expected 401 against an invalid credential instead.
#
# The digest itself was resolved from the registry directly, not guessed:
# `ghcr.io/v2/aaif-goose/goose/manifests/1.51.0` returned this OCI image
# index's Docker-Content-Digest, and the image was pulled and run against
# that exact digest — `--version` reports 1.51.0 and `acp --help` still runs
# (the ACP server subcommand Paca launches via apps/cli's provider
# registry).
#
# The E2E suite's raw-upstream-image subset (needs only this digest, no
# Node/MCP build) is the check to rerun when rotating this pin again:
# `PACA_E2E=1 go test ./test/e2e/... -run
# 'TestACPClientAgainstRealGooseContainer|TestSandboxManagerLifecycle'`.
# NOT run here: the Node/MCP-enabled agentServerImage tests (need a full
# `docker build` of this file) and the dind-sidecar tests (privileged, and
# orthogonal to which Goose image is pinned) — CI's test-e2e job covers
# those; let it run before merging.
#
# When rotating this digest again, run the full E2E suite
# (services/agent-runner/test/e2e, PACA_E2E=1) against the new one before
# changing it here — the ACP wire format and container behavior were only
# ever verified against this specific digest.
FROM ghcr.io/aaif-goose/goose@sha256:7f149151c51f204b11d9609354d59703847b85bb7c996f30ab06f5205b1c3586

# The base image has no Node.js at all (confirmed directly: `node`/`npm` are
# both "not found") — needed because the Paca MCP server executor.go spawns
# for every conversation runs via `npx -y @paca-ai/paca-mcp`. Installed from
# the official Node image since Debian bookworm's own apt repos only carry a
# much older Node than @paca-ai/paca-mcp's package.json requires.
#
# Also pre-installs the Paca MCP server globally so `npx -y @paca-ai/paca-mcp`
# resolves from the local install instead of downloading the package on
# every ephemeral sandbox container boot — same rationale as the old
# OpenHands-based Dockerfile's equivalent step.
#
# Also installs the `docker` CLI (client only — `docker.io`'s bundled dockerd
# is never started here) so a conversation can run `docker` commands at all.
# sandbox.go points DOCKER_HOST at a dedicated `docker:dind` sidecar it
# starts and tears down alongside this container, on a private
# per-conversation network nothing else can reach — see sandbox.go's
# startDindSidecar doc comment for the isolation properties that gives.
#
# The base image runs as the unprivileged `goose` user (uid 1000) by
# default; this switches to root both for the install below (the base image
# doesn't give goose write access to apt's or npm's install dirs) and,
# since nothing switches back afterward, for the container's runtime user
# too — specifically so a conversation isn't blocked on ordinary
# package-manager operations (apt-get, etc.) the way an earlier version of
# this image was. Every sandbox is a disposable, ephemeral per-conversation
# container torn down at the end of the turn (see sandbox.Manager.Stop),
# not a shared or long-lived host, so the usual reasons to run a service
# unprivileged don't carry the same weight here.
USER root
# Under /usr, so npm's global prefix is /usr: agent-runner calls /usr/bin/paca
# and /usr/bin/node by absolute path.
COPY --from=node:22-bookworm-slim /usr/local/bin/node /usr/bin/node
COPY --from=node:22-bookworm-slim /usr/local/include/node /usr/include/node
COPY --from=node:22-bookworm-slim /usr/local/lib/node_modules /usr/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/bin/npm \
    && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/bin/npx \
    && ln -s ../lib/node_modules/corepack/dist/corepack.js /usr/bin/corepack \
    && apt-get update \
    && apt-get install -y --no-install-recommends curl ca-certificates docker.io \
    && npm install -g @paca-ai/paca-mcp \
    && rm -rf /home/goose/.npm \
    && rm -rf /var/lib/apt/lists/*
# curl is also one of the general-purpose tools this next layer provides.

# General-purpose developer tools an agent commonly reaches for mid-task
# that the base image (and the layer above, which only covers what Node/the
# Paca MCP server itself needs) doesn't provide — installed once here so a
# conversation never has to `apt-get install` them itself the way one
# actually did (see the `sudo`/permission-denied failure this whole image's
# root-user switch above was written to fix): ripgrep and tree specifically
# close a real gap, not a hypothetical one — Goose's own default system
# prompt tells the model to "prefer rg" for search and use tree to
# understand a codebase's structure, but neither ever actually shipped in
# this image before now, so every conversation silently fell back to
# slower alternatives without ever being told those two commands were
# missing.
#
# --no-install-recommends throughout, same as the layer above — most
# consequential for python3-pip, whose *recommended* (not required)
# packages pull in python3-dev, a full C header/build-tooling set roughly
# the same size as build-essential itself for a package whose only job here
# is running `pip install`.
#
# Measured directly, not assumed, against this exact package list (`docker
# inspect --format '{{.Size}}'` before and after): ripgrep, tree, jq,
# unzip/zip, less, nano, sqlite3, openssh-client, and python3-pip alone add
# +13MB; the full list below, build-essential/postgresql-client/shellcheck
# included, adds +106MB total — comfortably inside the 256MB budget this
# layer was given, with build-essential (a real C/C++ toolchain — needed
# for native Node/Python extensions that ship source instead of prebuilt
# binaries, a common cause of an otherwise-inexplicable `npm
# install`/`pip install` failure) accounting for most of that. Re-measure
# the same way before adding to this list — several individually-
# small-looking packages can add up faster than they look, python3-pip's
# recommends above being the clearest example already caught here.
RUN apt-get update \
    && apt-get install -y --no-install-recommends \
       ripgrep tree jq unzip zip less nano sqlite3 openssh-client openssh-server python3-pip \
       build-essential postgresql-client shellcheck \
    && apt-get autoremove -y \
    && rm -rf /var/lib/apt/lists/*

# Coding CLIs for provider_cli-type agents — Goose's own "CLI providers"
# feature (GOOSE_PROVIDER=claude-code|codex|cursor-agent|gemini-cli, see
# https://goose-docs.ai/docs/guides/cli-providers/) shells out to whichever
# one of these a given agent is configured for; see
# internal/executor/providercli for how Paca syncs that agent's MCP
# servers/skills into each CLI's own config afterward. Nothing here
# performs any authentication — every CLI still needs its own login (an
# injected API-key env var, or an interactive `<cli> login` run in the
# environment's own terminal — see providercli.Adapter.APIKeyEnvVar /
# CredentialProbePath), which is why these three are only ever installed
# into `provider_cli`-type agents' static environments, never given
# credentials at image-build time.
#
# claude-code/codex/gemini-cli package names confirmed directly against the
# npm registry, and this entire layer (all 4 installs plus `<cli>
# --version` for each) built and ran successfully end to end against a
# node:22-bookworm-slim throwaway image on 2026-09-03 — not a guess:
# claude 2.1.259, codex-cli 0.153.0, gemini 0.58.0, cursor-agent
# 2026.09.02-c22c1a3 all reported their version correctly post-install. Not
# version-pinned, unlike the base Goose image above, since these are meant
# to track upstream fixes/features rather than be protocol-pinned the way
# Goose's own ACP wire format is — expect (and accept) newer versions on
# every image rebuild; re-verify package names specifically (not just that
# `npm install` succeeds) if this layer is ever revisited after a long gap.
#
# cursor-agent has no npm package. Its release tarball is downloaded directly
# and checked against the SHA-256 pinned below, instead of piping
# https://cursor.com/install into a shell. To update: read the version from
# that script, then take each arch's digest from
# https://downloads.cursor.com/lab/<version>/linux/<x64|arm64>/agent-cli-package.tar.gz.sha256
# The layout matches the installer's ($HOME/.local/share/cursor-agent, linked
# onto PATH). HOME is pinned to /home/goose explicitly here (not assumed
# inherited) so that install — and every CLI's own config-dir resolution at
# runtime — lands exactly where syncProviderCLIConfig's symlink bootstrap
# expects it ($HOME/.claude, $HOME/.codex, $HOME/.cursor, $HOME/.gemini — see
# executor.go's sandboxWorkdir doc comment for why /home/goose is this image's
# real $HOME even while running as root).
#
# @agentclientprotocol/claude-agent-acp and @agentclientprotocol/codex-acp
# are two more npm packages, not a replacement for @anthropic-ai/claude-code/
# @openai/codex above — both pairs wrap the SAME underlying claude/codex
# binary. Goose's raw "CLI providers" feature (GOOSE_PROVIDER=claude-code|
# codex) only ever forwards the wrapped CLI's final text: confirmed directly
# in Goose 1.46.0's own source (crates/goose/src/providers/claude_code.rs's
# stream() only parses content_block_delta/text_delta; codex.rs's
# extract_text_from_item only extracts "agent_message" items) — every tool
# call the CLI itself makes is silently dropped before it ever reaches
# Goose, so it can never become an ACP tool_call/tool_call_update
# notification, and (separately) neither raw provider has any real session-
# resume mechanism, so Paca's own conversation memory breaks across
# reconnects. Goose's own provider metadata already marks claude-code
# "[Deprecated: use claude-acp instead]" for exactly this — claude-acp/
# codex-acp are real ACP agent implementations that relay their own
# session/update stream (tool calls included) straight through Goose,
# instead of Goose trying to re-derive it from a wrapped CLI's raw output.
# See executor/provider.go's gooseCLIProviderID for where cli_provider
# "claude-code"/"codex" (Paca's own stable values, unchanged) get translated
# to the "claude-acp"/"codex-acp" GOOSE_PROVIDER values these packages
# register. Verified live (2026-09-04): claude-acp correctly preserved
# conversation memory across a reconnect where claude-code lost it, using
# the exact same real, authenticated `claude` CLI/login state either way —
# see that mapping's own doc comment for the full trace. cursor-agent and
# gemini-cli have no ACP equivalent (confirmed against
# https://goose-docs.ai/docs/guides/acp-providers — only amp-acp/claude-acp/
# codex-acp/pi-acp exist), so they stay on the raw CLI-providers path below,
# unchanged.
ENV HOME=/home/goose
ARG CURSOR_VERSION=2026.12.23-045d656
ARG CURSOR_SHA256_AMD64=a3e30342107d18925ec8f0caaddfdaea187ea05b7d8498259c34e3bbb5635094
ARG CURSOR_SHA256_ARM64=9e4036633c7f34754a335156876a5bd257c97387e8f2de39277205ecbaaa004d
ARG TARGETARCH
RUN set -eu; \
    case "${TARGETARCH:-$(dpkg --print-architecture)}" in \
      amd64) arch=x64; sha="$CURSOR_SHA256_AMD64" ;; \
      arm64) arch=arm64; sha="$CURSOR_SHA256_ARM64" ;; \
      *) echo "unsupported architecture: ${TARGETARCH:-unknown}" >&2; exit 1 ;; \
    esac; \
    dir="/home/goose/.local/share/cursor-agent/versions/$CURSOR_VERSION"; \
    curl -fsSL --proto '=https' -o /tmp/cursor.tar.gz \
      "https://downloads.cursor.com/lab/$CURSOR_VERSION/linux/$arch/agent-cli-package.tar.gz"; \
    echo "$sha  /tmp/cursor.tar.gz" | sha256sum -c -; \
    mkdir -p "$dir" /home/goose/.local/bin; \
    tar --strip-components=1 -xzf /tmp/cursor.tar.gz -C "$dir"; \
    rm /tmp/cursor.tar.gz; \
    ln -s "$dir/cursor-agent" /home/goose/.local/bin/cursor-agent; \
    ln -s /home/goose/.local/bin/cursor-agent /usr/local/bin/cursor-agent; \
    cursor-agent --version
RUN npm install -g @anthropic-ai/claude-code @openai/codex @google/gemini-cli \
       @agentclientprotocol/claude-agent-acp @agentclientprotocol/codex-acp

# Provider-CLI login state must live on the environment's persistent volume
# (/home/paca/workspaces is the only path that survives a container/Pod
# recreate). Each CLI's config dir is therefore a symlink, baked in here,
# onto /home/paca/workspaces/.cli-home/<cli_provider> — so a login made at any
# time, even from the environment terminal before any conversation has run,
# is written straight to the volume. (Creating a real directory first and
# swapping it for a symlink later destroyed a just-completed login: the first
# conversation showed "Authentication required".) The volume is mounted at
# runtime, so the link targets are created by the agent-runner
# (sandbox.EnsureCLIHomeDirs, and executor.syncProviderCLIConfig) — keep the
# names below in step with providercli.HomeRoot and each adapter's
# Name()/HomeDirName(); TestDockerfileCLIHomeSymlinks enforces it.
#
# CLAUDE_CONFIG_DIR moves ~/.claude.json (account state, MCP servers) inside
# the persisted directory too — it otherwise sits outside ~/.claude and is
# lost on recreate. Verified against claude 2.1.284: `claude auth status`
# reports configDirectory and creates .claude.json under it. Codex/Gemini/
# Cursor keep all their state inside their one config dir.
ENV CLAUDE_CONFIG_DIR=/home/paca/workspaces/.cli-home/claude-code
# `ln -sfn` onto an existing real directory would create the link INSIDE it
# and still exit 0, so any leftover empty directory is removed first (rmdir
# fails the build if an installer put real content there), and every link is
# verified afterwards.
#
# Running cursor-agent can write default settings and a feature-flag cache into
# ~/.cursor. The symlink below hides that directory anyway, so those two files
# are deleted by name; anything else there still fails the build.
RUN set -e; \
    rm -f /home/goose/.cursor/cli-config.json /home/goose/.cursor/statsig-cache.json; \
    for pair in claude-code:.claude codex:.codex cursor-agent:.cursor gemini-cli:.gemini; do \
      provider="${pair%%:*}"; dir="/home/goose/${pair#*:}"; \
      if [ -d "$dir" ] && [ ! -L "$dir" ]; then rmdir "$dir"; fi; \
      ln -sfn "/home/paca/workspaces/.cli-home/$provider" "$dir"; \
      test "$(readlink "$dir")" = "/home/paca/workspaces/.cli-home/$provider"; \
    done

# Real sshd for static environments' layer-4 SSH access (see
# docs/ai-agent/environment-management.md's "Terminal / SSH Access" Phase B
# section and internal/sandbox/environmentssh.go, which starts this
# process via ExecEnvironment once a static environment is running — never
# on an ephemeral per-conversation sandbox, which has no use for it).
# Everything here is static/identical across every environment; the two
# genuinely per-environment pieces (the host key and authorized_keys) are
# generated/written at runtime under the persisted workspace volume
# instead of baked in here — see environmentssh.go's own doc comment for
# why (Kubernetes: a stop/start cycle recreates the Pod and wipes anything
# outside that volume; Docker: ContainerStop preserves the whole
# filesystem regardless, so this only strictly matters on the k8s
# backend, but both backends use the same path for one code path instead
# of two).
#
# PermitRootLogin prohibit-password (not "yes"): only a registered public
# key can log in, never a password — root is the container's only user
# either way (see this Dockerfile's own doc comment above on why this
# image runs as root), so this isn't a new privilege, just a new transport
# to the one the browser terminal/exec already grants. UsePAM no avoids
# pulling in PAM's account/session machinery for a single-user container
# with no real accounts to manage.
RUN mkdir -p /etc/ssh/sshd_config.d
COPY <<'EOF' /etc/ssh/sshd_config.d/paca-environment.conf
Port 2222
PermitRootLogin prohibit-password
PasswordAuthentication no
PubkeyAuthentication yes
UsePAM no
AuthorizedKeysFile /home/paca/workspaces/.ssh_authorized_keys
HostKey /home/paca/workspaces/.ssh_host_keys/ssh_host_ed25519_key
EOF
