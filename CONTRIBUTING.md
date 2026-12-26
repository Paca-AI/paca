# Contributing to Paca

Thanks for contributing to Paca.

## Repository Shape

- `apps/web` — React + TanStack Start + shadcn/ui frontend.
- `apps/mcp` — MCP server (`@paca-ai/paca-mcp` npm package).
- `apps/cli` — the `paca` command line (Go), including the local bridge for `acp` agents.
- `apps/e2e` — Playwright end-to-end test suite.
- `services/api` — Go + Gin application backend.
- `services/realtime` — Node.js + Socket.IO real-time event fan-out.
- `services/agent-runner` — Go AI agent execution service (Goose over ACP; also brokers `acp`-type dispatch to `paca agent bridge`).
- `services/agent-server` — Docker image for the Goose sandbox agent-runner spawns per conversation.
- `docs` — architecture, guides, API, deployment, and plugin documentation.
- `deploy` — Docker Compose files and environment templates.
- `plugins` — local plugin store (WASM + frontend bundles).
- `scripts` — install and plugin management scripts.

## Our Promise to Contributors

Paca is free and non-profit, and it belongs to the community. There will never be paid tiers or paywalled features: every feature is free for everyone, and contributions will not be relicensed into a closed or commercial edition. See [Our Promise](README.md#our-promise-free-forever-owned-by-the-community) in the README.

## Development Setup

The only prerequisite is [Docker](https://docs.docker.com/get-docker/) with the Compose plugin. `deploy/docker-compose.dev.yml` sets up the entire development environment — PostgreSQL, Valkey, RustFS, the API, web app, realtime service, agent-runner, MCP server, and the gateway. You do not need to install Go or Bun, or run anything else by hand.

From the repository root:

```bash
docker compose -f deploy/docker-compose.dev.yml up -d
```

Then open <http://localhost:3000> and log in with `admin` / `adminpassword`. Every service watches your local source files and reloads automatically, so edits show up without rebuilding.

To stop the stack:

```bash
docker compose -f deploy/docker-compose.dev.yml down
```

Add `-v` to also remove the data volumes.

Running individual services on the host is optional, for IDE debugging or faster feedback. See [docs/guides/local-development.md](docs/guides/local-development.md) for that, plus migrations and default dev credentials.

## Plugin Development

If you are building a plugin, read the [plugin developer guide](docs/plugins/developer-guide.md) first. To try a plugin against your dev stack, use the install script, which builds the plugin and installs it through the API:

```bash
./scripts/install-local-plugin.sh <path-to-plugin> \
  --api-url http://localhost:3000 \
  --api-key <your-api-key>
```

- `<path-to-plugin>` is a directory containing a `plugin.json`.
- `--api-url` must point at the dev gateway (`http://localhost:3000`). The script's default is `http://localhost`, which is the production port.
- The API key can also be set with the `API_KEY` environment variable.
- Backend plugins build with TinyGo by default. Pass `--go-toolchain go` only if your plugin needs a standard-library feature TinyGo lacks (for example `html/template`).
- Use `--skip-build` or `--skip-install` to run only half of the process.

To remove a plugin, run `./scripts/remove-plugin.sh <plugin-id> --api-key <your-api-key>`.

See [scripts/README.md](scripts/README.md) for all options. You can also install published plugins from **Settings → Plugins → Marketplace** in the UI.

## Authorization

Every API route declares the permission it needs in `services/api/internal/transport/http/router/router.go`; handlers and services never check permissions. Before adding or changing a route, read [Adding or changing a route](docs/architecture/authorization.md#adding-or-changing-a-route). For the rules as users see them, read [IAM authorization](docs/guides/iam-authorization.md).

## End-to-End Tests

Every pull request that adds a feature or fixes a bug must include end-to-end (e2e) tests for it in `apps/e2e`:

- **Feature** — cover the new behaviour, including the main failure cases.
- **Bug fix** — add a test that fails without the fix and passes with it.

Update the matching Gherkin file in `apps/e2e/features` too. Documentation-only changes and refactors that do not change behaviour need no new test.

Before opening the pull request, run the tests **related to your change** and make sure they pass. You do not need to run the full suite. Related tests are the specs you added or edited, plus the existing specs for the area you touched.

E2E tests need [Bun](https://bun.sh) and run against their own Docker stack, not the dev stack (the `paca` CLI specs in `tests/cli` also need [Go](https://go.dev) and a build of `apps/mcp`):

```bash
cd apps/e2e
bun install
bunx playwright install --with-deps chromium   # first time only
bun run stack:up                               # run again after changing app code to rebuild
bunx playwright test tests/<area>/<name>.spec.ts --project=chromium
bun run stack:down                             # removes the e2e data
```

Chromium is enough unless your change is specific to another browser or to mobile. The CLI specs are a project of their own: run them with `--project=cli`. A new CLI command needs one (`--project=cli-coverage` checks). List the specs you ran in the pull request description. See [apps/e2e/README.md](apps/e2e/README.md) for conventions, such as test data prefixes.

## Contribution Guidelines

- Keep pull requests focused on one concern.
- Explain the reasoning behind non-obvious changes.
- Update relevant docs when changing behavior or interfaces.
- Avoid premature abstraction — add it when reuse is proven.

## Test Before You Open a Pull Request

This applies to every contributor, whether the code was written by hand or by an AI agent. You are responsible for what you submit.

- Run the lint and test commands for each folder you changed. [AGENTS.md](AGENTS.md) lists them.
- Exercise the change in the running app.
- Fill in the pull request template: the commands you ran with their output, how you verified the change, and what you did not test.
- For a bug fix, add a test that fails without the fix. For a UI/UX change, [include an image or video](#screenshots-or-video-for-uiux-changes).

Two checks must pass before a pull request can be merged: `ci-gate` (lint, build and tests) and `pr-evidence` (the description has the testing sections, and an image or video for UI/UX changes). Pull requests without real testing evidence, or that report tests that were not run, may be closed without review.

## Screenshots or Video for UI/UX Changes

Every pull request that changes what users see or how they interact with it must include an image or video in its description.

- Capture it from the running app with your change applied.
- Show before and after when you change something that already exists.
- Use a video for interactions, animation or multi-step flows.
- Don't include secrets or real people's data.

`pr-evidence` asks for this when a pull request changes `.tsx`, `.css`, `.html` or English locale files in `apps/web` or `apps/extension`. If such a change has no visible effect (a refactor, for example), write `None: <reason>` under "Screenshots or video".

## Pull Request Checklist

- The change is scoped to one concern.
- Tests are added or updated for changed behaviour, including [e2e tests](#end-to-end-tests) for features and bug fixes.
- Related e2e tests pass locally.
- Related documentation is updated.
- UI/UX changes include an image or video.
- New decisions or non-obvious tradeoffs are explained clearly.

## Discussion Areas

- Product workflow and user experience.
- Service responsibilities and system boundaries.
- Plugin system design and extension points.
- AI agent behaviour and collaboration model.
- Open-source governance and contributor experience.