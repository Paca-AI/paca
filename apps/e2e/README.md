# End-to-End Tests

Playwright-based end-to-end tests for the paca web application.

## Prerequisites

- Bun ≥ 1.0
- Docker (for the dedicated E2E stack below), or any other running paca stack
  reachable at `E2E_BASE_URL`

## E2E stack

`deploy/docker-compose.e2e.yml` defines an isolated stack (project name
`paca-e2e`, admin `admin` / `e2e-admin-password`, gateway on `http://localhost`).
Two scripts wrap it:

```bash
# Build the agent-server sandbox image, then build and start the whole stack
bun run stack:up

# Tear it down and delete its volumes (fresh database next time)
bun run stack:down
```

`stack:up` first builds `paca-agent-server-goose:e2e`, which the compose file
references but does not build itself, then runs `docker compose up -d --build --wait`.
The stack has no LLM credentials, so anything that needs a live agent reply is
marked `test.fixme` in the specs.

It also runs a mock OpenID Connect provider (`mock-oidc`,
[mock-oauth2-server](https://github.com/navikt/mock-oauth2-server)) for the SSO
specs. The API reaches it at `http://mock-oidc:9090`, and it is published on host port
`9090` for the browser (override the host URL with `E2E_MOCK_OIDC_URL`).

## CLI tests

`tests/cli` runs the real `paca` binary against the same stack, every command of
it, with stand-ins for a coding CLI (no model) and a Git provider. They are the
`cli` project, which no browser project includes:

```bash
bunx playwright test --project=cli
bunx playwright test --project=cli-coverage   # the same, then the check below
```

`cli-coverage` walks `paca --help` and fails on a command no spec ran, on one
that never succeeded, and on a list column that was empty everywhere (a column
the API does not send shows as `-`). A new command needs a spec. One that this
stack cannot make succeed is listed with its reason in
`tests/cli-coverage/coverage.spec.ts`.

The `e2e-tests` workflow runs them in their own `Playwright (CLI)` job, beside
the browser jobs, and also against the kind cluster. Unlike two browsers, they
share no test data with a browser project. On a Compose stack, though, do not run
them beside one: the workspace-settings scenarios change the logo for a moment.
They need:

- Go, to build `apps/cli` (or `PACA_CLI_BIN` naming a build of it);
- Node.js 22 or later on the `PATH`;
- `apps/mcp` built (`bun install && bun run build` there), which `paca doc edit`
  runs (or `PACA_MCP_COMMAND` naming another);
- the sandbox image, for the environment commands (they are skipped without it):
  `docker build -f services/agent-server/Dockerfile -t paca-agent-server-goose:e2e services/agent-server`.

The Git, environment and workspace-settings scenarios reach into the Compose
containers, so they are skipped on the kind cluster.

Each test has a config directory of its own, so your own `paca` sign-ins are
never read or changed.

## Kubernetes e2e tests

`k8s/tests` installs `deploy/helm/paca` into a throwaway
[kind](https://kind.sigs.k8s.io/) cluster and checks what only a Kubernetes
deployment can break: the workloads coming up, the agent-runner's RBAC, gateway
routing (API, web, realtime, remote MCP, file uploads), data surviving pod
replacement, and environments (PVC, Deployment, NodePort port forwards and the
sandbox NetworkPolicy). Needs Docker, `kind`, `kubectl` and `helm`.

```bash
bun run stack:k8s:up     # build the images, create the cluster, install the chart
bun run test:k8s
bun run stack:k8s:down   # delete the cluster and its data
```

The gateway is published on `http://localhost:8088`, so the Compose stacks can
keep running. The cluster has its own kubeconfig (`.k8s/kubeconfig`), and the
specs only ever talk to that one. Run `stack:k8s:up` again to apply a change;
`SKIP_BUILD=1` skips the image builds.

Sandboxes run a stub image (`k8s/agent-server-stub`) in place of the
multi-gigabyte agent-server, so environments are provisioned for real but no
agent conversation can run. Not covered: Ingress and TLS, several nodes (and so
ReadWriteMany plugin storage), SSH access, Docker-in-sandbox and upgrades from
an earlier chart release.

CI runs these from `.github/workflows/e2e-k8s.yml` when the chart, the sandbox
backend or these specs change.

The same cluster can serve the main specs. The `e2e-tests` workflow does that in
its `Playwright (chromium, k8s)` job; locally:

```bash
E2E_BASE_URL=http://localhost:8088 E2E_MOCK_OIDC_URL=http://localhost:9091 \
  bunx playwright test --project=chromium --project=cli
```

Specs that reach into the Compose containers with `docker` skip themselves, so
stop the Compose e2e stack first. A cluster created before a change to
`k8s/kind.yaml` has to be recreated (`bun run stack:k8s:down`).

## Setup

```bash
# Install dependencies
bun install

# Install Playwright browsers (first time only)
bunx playwright install --with-deps

# Copy and configure environment variables
cp .env.example .env
# Edit .env with your local values if they differ from the defaults
```

## Running Tests

```bash
# Run the full suite (headless, every project one after another, 3 parallel workers each)
bun run test

# Chromium only
bun run test:chromium

# Choose browsers / worker count
E2E_BROWSERS="chromium firefox" E2E_WORKERS=2 bun run test

# Run with the Playwright UI for interactive debugging
bun run test:ui

# Run headed (visible browser window)
bun run test:headed

# Run in debug mode (step through tests)
bun run test:debug

# Open the last HTML report
bun run test:report
```

### Parallel workers

Spec files are distributed across `E2E_WORKERS` workers (default 3 locally, 2 on
CI); the tests inside one file run in order on one worker. Every spec is
self-contained so any file can run on any worker:

- it creates and cleans up its own data under a prefix no other spec shares
  (`E2E_DOCS_`, `E2E_ROLES_`, ...), and signs in with its own session;
- instance-wide state is never assumed to be quiet: branding, the global agent
  list and user totals are stubbed with `page.route` or asserted against what the
  page itself reports.

When adding a spec, pick a new unique prefix and only delete data that starts
with it. Browsers must not share a stack at the same time (the same spec in two browsers
would share its prefix), which is why `bun run test` loops over them; a bare
`bunx playwright test` with several `--project` flags is not safe. The
`e2e-tests` workflow runs browsers in parallel only because each one gets its
own runner and its own stack.

### Running a subset

```bash
# Single file
bunx playwright test tests/auth/login.spec.ts --project=chromium

# Single test by title
bunx playwright test -g "redirects to home on valid credentials"

# One browser only
bunx playwright test --project=chromium

# Mobile only
bunx playwright test --project=mobile-chrome
```

## Project Structure

```
apps/e2e/
├── .env.example            # document required environment variables
├── features/               # Gherkin feature files, one per spec (see below)
├── global-setup.ts         # runs once before all tests — saves auth state
├── playwright.config.ts    # Playwright configuration
├── scripts/
│   ├── stack-up.sh         # build + boot the dedicated E2E docker stack
│   └── stack-down.sh       # tear the stack down (including volumes)
├── fixtures/
│   └── index.ts            # extended `test` fixture with LoginPage injected
├── pages/
│   └── login.page.ts       # Page Object Model for the login page
└── tests/
    ├── helpers/            # shared API seeding/cleanup and limited-user helpers
    │                       # (realtime.ts: socket.io probe and token minting;
    │                       # sync.ts: change helpers and feed assertions)
    ├── admin/              # users, global roles, agents, settings, plugins, changelog
    ├── auth/               # login flows, forced password change
    ├── docs/               # project documentation (folders, editor, history, comments)
    ├── iam/                # IAM authorization: evaluation, scoped access, roles:assign,
    │                       # role scope rules, role editor, badges, plugin legacy warning
    ├── mcp/                # remote MCP over HTTP: API-key and OAuth sign-in
    ├── profile/            # profile editing, personal API keys
    ├── projects/           # project management, tasks, sprints, views, roles,
    │                       # agents, automation, conversations, environments
    ├── realtime/           # live events: per-event authorization, access changes on
    │                       # open sockets, token lifetime, the web app following them,
    │                       # and the resumable sync feed (sync-*.spec.ts)
    ├── security/           # injection / XSS payloads rejected at login
    ├── session/            # logout, back-button, session persistence
    ├── ui/                 # sidebar navigation, collapse, theme, user menu
    ├── ux/                 # UX: error display, password toggle, theme, mobile
    └── validation/         # client-side form validation
```

## BDD Feature Files

Every spec starts with a `// spec: features/<area>/<name>.feature` comment
pointing at the Gherkin file it implements. The feature files are the
specification; the runner is plain Playwright, and no Cucumber or
Playwright-BDD adapter is wired in.

| Area | Feature files |
| ---- | ------------- |
| `admin/` | `agents`, `changelog`, `global-roles`, `plugins`, `settings`, `users` |
| `auth/` | `login`, `change-password` |
| `docs/` | `docs` |
| `iam/` | `evaluation`, `scoped-access`, `list-scoping`, `roles-assign`, `role-scope-rules`, `role-editor`, `role-badges-selector`, `plugin-legacy-warning`, `docs-guide-examples`, `global-chat-permission`, `project-group-access` |
| `mcp/` | `remote-mcp`, `remote-mcp-oauth` |
| `profile/` | `profile`, `api-keys` |
| `projects/` | `agents`, `automation`, `conversations`, `custom-fields`, `environments`, `import-jira`, `interaction-sidebar`, `interaction-views`, `management`, `project-groups`, `roles`, `sprint-lifecycle`, `task-detail`, `task-detail-tabs`, `task-statuses`, `task-types`, `timeline`, `view-settings`, `view-settings-fields` |
| `realtime/` | `event-authorization`, `iam-changes`, `token-lifecycle`, `live-updates-ui`, `sync-protocol`, `notification-plugin-events` |
| `security/` | `login` |
| `session/` | `management` |
| `ui/` | `sidebar`, `navigate-while-loading` |
| `ux/` | `login` |
| `validation/` | `form` |

### Realtime sync specs

`tests/realtime/sync-*.spec.ts` check the resumable change feed (see the
[realtime README](../../services/realtime/README.md#sync-protocol-resumable-change-feed))
on a bare socket (`sync-protocol`, `sync-entities`, `sync-authorization`,
`sync-resilience`) and in the browser with the feature flag on (`sync-ui`).
`sync-gaps` covers row versions and `If-Match`, the client op id, the change
head and the outbox (it repairs changes by writing to the e2e Postgres with
`docker exec paca-e2e-postgres-1 psql`). `sync-replicas` starts a second
realtime container (`paca-e2e-realtime-b`, published on port 3102, same network
and Valkey) and checks collaborative editing across the two replicas, including
killing one; it needs `docker` and removes the container when it finishes.
Switches:

- `E2E_SYNC=1` runs `live-updates-ui.spec.ts` with the web app on the sync
  protocol; `E2E_SYNC_OFF=1` runs `sync-ui.spec.ts` on the plain protocol, for
  comparison.
- The "log lost or trimmed" specs delete and trim keys with
  `docker exec paca-e2e-valkey-1 valkey-cli` and skip themselves when that is
  not available (a stack that is not the local e2e compose project).
- In Chromium, `context.setOffline` does not close the page's socket, so the browser spec checks in-place delivery after going back online; a real reconnect with a cursor is checked on a bare socket in `sync-resilience`.
- `sync-resilience` includes slow cases (a replay of 1 010 changes, a 70 second
  token); run it on its own with `E2E_WORKERS=2` rather than with the whole suite.

Scenarios that hit a known app limitation or need infrastructure the E2E stack
lacks (a live LLM, a real sandbox terminal) are kept in the feature file and
marked `test.fixme` in the spec with the reason. Live terminal, SSH and
port-forward flows for environments are intentionally out of scope.

Specs that need a user with limited permissions create one through the admin
API (`tests/helpers/e2e-api.ts`) and sign in with an empty `storageState`.

### Plugin notification events

`tests/realtime/notification-plugin-events.spec.ts` reads the plugin stream with
`docker exec paca-e2e-valkey-1 valkey-cli` and skips itself when that is not
available. Set `E2E_VALKEY_CONTAINER` when the stack runs under another compose
project name.

## Plugin specs

Each plugin repository keeps its specs in `e2e/*.spec.ts`. They run against this
stack with the plugin built from that repository and installed:

```bash
# from the Paca repository; needs tinygo, bun, jq and Docker
apps/e2e/scripts/plugin-e2e.sh ../paca-plugin-checklist
```

The script builds the plugin into `plugins/local`, starts the stack, copies the
specs to `apps/e2e/plugin-tests/<plugin id>/` (git-ignored) and runs them on
Chromium with `playwright.plugin.config.ts`. `E2E_SKIP_BUILD=1` and
`E2E_SKIP_STACK=1` skip those steps on a rerun. In CI the plugin repositories
call the reusable workflow `.github/workflows/plugin-e2e.yml`.

Writing specs:

- import the shared helpers as `../../tests/helpers/e2e-api` and
  `../../tests/helpers/plugin` (the path they have once copied);
- specs share one installed plugin and run on one worker, so reset any
  instance-wide plugin setting a test changes;
- plugin MCP tools are served only by the local MCP server: use `openMcp`.

A plugin that talks to an outside service adds `e2e/docker-compose.yml` with a
fake of it. Put the fake on the `e2e-external` network
(`deploy/docker-compose.e2e-plugins.yml`): its addresses are not private, so the
API's outbound guard lets the plugin reach it. Mount the plugin's own files with
`${PLUGIN_E2E_DIR}`.

## Authentication State

`global-setup.ts` logs in once with the configured credentials and writes the
browser auth state to `playwright/.auth/user.json` (git-ignored).

Session tests that need to start in an authenticated state use:

```ts
test.use({ storageState: AUTH_FILE });
```

Other test suites start with no stored auth so every login interaction is
fully isolated.

## Environment Variables

| Variable       | Default                | Description                    |
| -------------- | ---------------------- | ------------------------------ |
| `E2E_BASE_URL` | `http://localhost`     | Base URL of the running app    |
| `E2E_USERNAME` | `admin`                | Test user username             |
| `E2E_PASSWORD` | `e2e-admin-password`   | Test user password             |
| `E2E_WORKERS`  | `3` (`2` on CI)        | Parallel workers per browser   |
| `E2E_BROWSERS` | all projects           | Projects run by `bun run test` |

Copy `.env.example` to `.env` and adjust these values for your environment.
**Never commit `.env`.**

## CI

On CI (`CI=true`), the test runner uses:

- 2 workers
- 2 retries on failure
- Chromium, Firefox, WebKit, Pixel 5 (Chrome), iPhone 12 (Safari)

Traces and screenshots are captured on failure and included in the HTML report.

The workflow also runs `sysctl -w net.ipv6.conf.default.disable_ipv6=1` before
starting the stack. Without it, each sandbox container the agent specs start
makes the browser drop pending requests (`net::ERR_NETWORK_CHANGED`) and pages
stay blank. If you see that on a Linux machine, set the same sysctl.
