# ── Production Dockerfile for apps/mcp (remote MCP over HTTP) ────────────────
#
# Multi-stage build:
#   1. deps    — production dependencies from the frozen lockfile.
#   2. builder — all dependencies, then `bun run build` (tsc into build/).
#   3. final   — Node runtime with only node_modules and build/.
#
# The default command is `serve-http`. The stdio entry still works:
#   docker run --rm -i -e PACA_API_URL=... -e PACA_API_KEY=... IMAGE node build/index.js
# --ignore-scripts skips `prepare` (a second build); the build runs explicitly.

FROM oven/bun:1-alpine AS deps
WORKDIR /app

COPY package.json bun.lock ./
RUN bun install --frozen-lockfile --production --ignore-scripts

# ── Builder ───────────────────────────────────────────────────────────────────

FROM oven/bun:1-alpine AS builder
WORKDIR /app

# The build script post-processes with `node -e`, which this image lacks.
COPY --from=node:22-alpine /usr/local/bin/node /usr/local/bin/node

COPY package.json bun.lock ./
RUN bun install --frozen-lockfile --ignore-scripts

COPY tsconfig.json ./
COPY src/ src/
RUN bun run build

# ── Final image ───────────────────────────────────────────────────────────────

FROM node:22-alpine
WORKDIR /app

COPY --from=deps /app/node_modules node_modules
COPY --from=builder /app/build build
COPY package.json ./

# Non-root user supplied by the base image. `node` is PID 1 (exec-form CMD),
# so SIGTERM reaches the server's own graceful shutdown.
USER node

ENV NODE_ENV=production \
    PACA_MCP_HTTP_HOST=0.0.0.0 \
    PACA_MCP_HTTP_PORT=3100
EXPOSE 3100

HEALTHCHECK --interval=10s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO/dev/null --tries=1 http://127.0.0.1:${PACA_MCP_HTTP_PORT}/mcp/healthz || exit 1

CMD ["node", "build/index.js", "serve-http"]
