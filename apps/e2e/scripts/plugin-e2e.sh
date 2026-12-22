#!/usr/bin/env bash
# Runs one plugin's e2e specs against the E2E stack.
#
#   apps/e2e/scripts/plugin-e2e.sh <plugin_dir> [playwright args...]
#
# It builds the plugin from <plugin_dir> into plugins/local, starts the stack,
# and runs <plugin_dir>/e2e/*.spec.ts. If <plugin_dir>/e2e/docker-compose.yml
# exists it is layered on the stack (fake external services); paths in it are
# relative to deploy/, so use ${PLUGIN_E2E_DIR} for the plugin's own files.
#
# Environment:
#   E2E_SKIP_BUILD=1     reuse the plugin build already in plugins/local
#   E2E_SKIP_STACK=1     the stack is already up
#   E2E_COMPOSE_EXTRA    more compose files, space separated
#   E2E_BASE_URL         default http://localhost
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
E2E_DIR="$ROOT_DIR/apps/e2e"

if [[ $# -lt 1 ]]; then
	echo "usage: $(basename "$0") <plugin_dir> [playwright args...]" >&2
	exit 2
fi
PLUGIN_DIR="$(cd "$1" && pwd)"
shift

[[ -f "$PLUGIN_DIR/plugin.json" ]] || { echo "no plugin.json in $PLUGIN_DIR" >&2; exit 1; }
compgen -G "$PLUGIN_DIR/e2e/*.spec.ts" >/dev/null || { echo "no specs in $PLUGIN_DIR/e2e" >&2; exit 1; }

PLUGIN_ID="$(jq -r .id "$PLUGIN_DIR/plugin.json")"
export E2E_PLUGIN_DIR="$PLUGIN_DIR"
export PLUGIN_E2E_DIR="$PLUGIN_DIR/e2e"

COMPOSE_FILES=("$ROOT_DIR/deploy/docker-compose.e2e.yml" "$ROOT_DIR/deploy/docker-compose.e2e-plugins.yml")
[[ -f "$PLUGIN_E2E_DIR/docker-compose.yml" ]] && COMPOSE_FILES+=("$PLUGIN_E2E_DIR/docker-compose.yml")
for file in ${E2E_COMPOSE_EXTRA:-}; do COMPOSE_FILES+=("$file"); done

# Read by `docker compose` here and by specs that exec into the stack.
export COMPOSE_FILE
COMPOSE_FILE="$(IFS=:; echo "${COMPOSE_FILES[*]}")"
export COMPOSE_PATH_SEPARATOR=:

# The plugin stores are gitignored; create them so the bind mounts are owned by
# the current user rather than created as root by Docker.
mkdir -p "$ROOT_DIR"/plugins/local/{backend,frontend,mcp,skills}

if [[ -z "${E2E_SKIP_BUILD:-}" ]]; then
	echo "==> Building $PLUGIN_ID"
	# The API container takes ownership of the stores when it starts, so another
	# run on the same checkout has to take them back, and clear any old copy of
	# this plugin, as root.
	for store in "$ROOT_DIR"/plugins/local/{backend,frontend,mcp,skills}; do
		if [[ ! -w "$store" || (-e "$store/$PLUGIN_ID" && ! -w "$store/$PLUGIN_ID") ]]; then
			docker run --rm -v "$ROOT_DIR/plugins/local:/store" alpine:3 sh -c \
				'rm -rf "/store/backend/$0" "/store/frontend/$0" "/store/mcp/$0" "/store/skills/$0"; chown "$1" /store/*' \
				"$PLUGIN_ID" "$(id -u):$(id -g)"
			break
		fi
	done
	"$ROOT_DIR/scripts/install-local-plugin.sh" "$PLUGIN_DIR" --paca-dir "$ROOT_DIR" --skip-install
fi

# A throwaway CA and one server certificate for the fake HTTPS services a
# plugin may add; the API trusts the CA (docker-compose.e2e-plugins.yml). The
# names are the hosts plugins are pointed at or have built in.
export E2E_CERT_DIR="$E2E_DIR/.certs"
if [[ ! -f "$E2E_CERT_DIR/server.crt" ]]; then
	mkdir -p "$E2E_CERT_DIR"
	(
		cd "$E2E_CERT_DIR"
		openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj "/CN=paca-e2e-ca" \
			-keyout ca.key -out ca.crt 2>/dev/null
		openssl req -newkey rsa:2048 -nodes -subj "/CN=paca-e2e" \
			-keyout server.key -out server.csr 2>/dev/null
		printf 'subjectAltName=DNS:webhook.e2e.test,DNS:smtp.e2e.test,DNS:api.github.com,DNS:github.com,DNS:gitlab.e2e.test,DNS:gitlab.com\nextendedKeyUsage=serverAuth\n' >san.ext
		openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
			-days 30 -extfile san.ext -out server.crt 2>/dev/null
		# Read by containers running as other users.
		chmod 644 ca.crt server.crt server.key
	)
fi

# Plugin MCP tools run in the local MCP server, which specs start themselves.
if [[ -z "${E2E_SKIP_BUILD:-}" && -d "$PLUGIN_DIR/mcp" ]]; then
	echo "==> Building the MCP server"
	(cd "$ROOT_DIR/apps/mcp" && bun install --frozen-lockfile && bun run build)
fi

if [[ -z "${E2E_SKIP_STACK:-}" ]]; then
	echo "==> Starting the E2E stack"
	# The gateway pulls in api, web, realtime and mcp-http; extra services a
	# plugin defines are named explicitly. No plugin spec needs a live agent.
	# The plugin's services are those the merged configuration adds to the base
	# stack. Its compose file is not read alone: it uses a network the overlay
	# defines, which Compose rejects.
	base_services="$(COMPOSE_FILE="${COMPOSE_FILES[0]}:${COMPOSE_FILES[1]}" docker compose config --services)"
	all_services="$(docker compose config --services)"
	services=(gateway)
	while IFS= read -r service; do
		grep -qxF -- "$service" <<<"$base_services" || services+=("$service")
	done <<<"$all_services"
	docker compose up -d --build --wait "${services[@]}"
fi

SPEC_DIR="$E2E_DIR/plugin-tests/$PLUGIN_ID"
# Only this plugin's specs: Playwright runs everything under plugin-tests/.
rm -rf "$E2E_DIR/plugin-tests"
mkdir -p "$SPEC_DIR"
cp -R "$PLUGIN_E2E_DIR/." "$SPEC_DIR/"
rm -rf "$SPEC_DIR/node_modules"

cd "$E2E_DIR"
exec bunx playwright test --config=playwright.plugin.config.ts "$@"
