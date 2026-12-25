# Agent instructions

For AI coding agents and the people driving them. [CONTRIBUTING.md](CONTRIBUTING.md) has the repository layout and contribution rules.

## Before you open a pull request

1. Run the checks below for every folder you changed, and fix the failures.
2. Start the stack and exercise the change in the running app:
   `docker compose -f deploy/docker-compose.dev.yml up -d`, then open <http://localhost:3000> (`admin` / `adminpassword`). Try the failure cases too, not only the happy path.
3. Add or update tests. A bug fix needs a test that fails without the fix. A feature or bug fix also needs [e2e tests](CONTRIBUTING.md#end-to-end-tests); run the related specs, not the full suite.
4. Fill in the pull request template with real commands, output and steps.
5. For a UI/UX change, include [an image or video](CONTRIBUTING.md#screenshots-or-video-for-uiux-changes) from the running app. If you are an agent and cannot capture or upload one, ask the person you are working for to add it.

**Never report a command you did not run or a behaviour you did not see.** If you could not test something (no Docker, no browser, no external account), say so under "Not tested". If you are an agent and cannot do step 1 or 2, tell the person you are working for before opening the pull request.

## Checks by folder

Run these from the folder itself.

| Folder | Commands |
|---|---|
| `services/api` | `make lint && make build && go test -race $(go list ./... \| grep -v /test/e2e)`; then `PACA_E2E=1 go test -timeout 450s -parallel 8 ./test/e2e/...` (needs Docker) |
| `services/agent-runner` | `golangci-lint run && go build ./... && go test -race ./...` |
| `apps/acp-bridge` | `golangci-lint run && go build ./... && go test -race ./...` |
| `services/realtime` | `bun run lint && bun run check && bun test` |
| `apps/web` | `bun run lint && bun run test && bun run build` |
| `apps/mcp` | `bun run lint && bun run build && bun run test` |
| `apps/extension` | `npm run lint && npm run build && npm test` |
| `apps/e2e` | `bun run lint` |

For `scripts` and `deploy` changes, run the tests in `scripts/tests/` that cover them.

To typecheck `apps/web` alone, use `bunx tsc -b`; `tsc --noEmit` checks nothing there.

User-facing flows are covered by Playwright specs in `apps/e2e`. They need their own stack (`bun run stack:up`), not the development stack.

## Rules that are easy to miss

- API permissions are declared on the route in `services/api/internal/transport/http/router/router.go`, never checked in handlers or services. See [authorization](docs/architecture/authorization.md#adding-or-changing-a-route).
- A new key in `apps/web/src/i18n/locales/en/` needs a translation in every other locale.
