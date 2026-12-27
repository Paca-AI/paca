# Paca CLI

Design for [#1151](https://github.com/Paca-AI/paca/issues/1151): a `gh`-like
`paca` command that can do what the MCP server and the web app can, runs the
ACP gateway, and signs in with OAuth.

## Decisions

| Question | Decision |
|---|---|
| Language | Go, one native binary |
| Account security (API keys, two-factor, passkeys, sessions, connected apps, password, agent keys) | Stays web-only. The CLI opens the page |
| OAuth on servers | The install and upgrade scripts turn it on when `PUBLIC_URL` is https or a loopback address. `PACA_OAUTH=no` keeps it off |

## Layout

`apps/cli` is a Go module that builds `paca`. The ACP bridge moves into it, so
`apps/acp-bridge` is removed. Run as `paca-acp-bridge`, the binary behaves like
`paca agent bridge`, so installed commands keep working. The MCP package's
binary is renamed `paca-mcp` to free the name.

## Commands

`paca <noun> <verb> [args] [flags]`. `--json` prints the API's data, `--project`
(or a saved default) sets the project.

```
paca auth login | logout | status
paca config get | set
paca project|task|sprint|doc|file|view|member|role|automation|agent|... <verb>
paca repo|pr|issue|git ...            # linked repositories and their provider
paca doc read | write | edit | grep | pull | push
paca agent login | bridge | auth
paca mcp [tools | call <tool>]        # the MCP server, using the CLI's sign-in
paca account open [page]              # what stays web-only
paca api <METHOD> <path>              # any endpoint, like `gh api`
```

- An argument or flag that names something takes what a person would type: a
  task number or `KEY-12`, a document path, or the name or handle of a project,
  status, type, sprint, member, role, agent or environment. An id always works.
- Output for people shows those names too. `--json` is what the API sent.
- `edit` also answers to `update`.
- An edit changes only what is given. Where the API replaces the whole object
  (roles, Git settings and triggers, SSO providers, the sign-in policy), the CLI
  reads it first and sends the rest back as it is.

`paca repo clone` makes `paca` the clone's git credential helper for that host.
Git then asks for a short-lived credential when it needs one, and none is stored.

Exit codes: 0 ok, 1 error, 2 conflict, 3 server unreachable, 4 not signed in.

### Parity

Resource commands come from one table of method, route, flags and columns. Flows
that take several requests (sign-in, documents, uploads and downloads, bundles,
the bridge) are written by hand. Every command body also takes
`--field key=value` and `--data @file`, so no API field is unreachable.

Tests keep it honest:

- every API route is covered by a command or excluded with a reason, against a
  route list the API's own tests generate, and no command calls a route the API
  does not have;
- every core MCP tool has a command or an exclusion, against the tool list the
  MCP package's tests generate.

Neither test checks a flag's name on the wire. The API ignores a query parameter
or body field it does not know, so a wrong one fails silently: check a new flag
against its handler.

Plugin MCP tools are JavaScript loaded by the MCP server. `paca mcp call` runs
one, and `paca api` reaches a plugin's backend.

## Documents

The server stores BlockNote JSON.

- `doc read` renders it with
  [go-blocknote2md](https://github.com/Paca-AI/go-blocknote2md), which the API
  already uses.
- `doc write`, and Markdown given to any other command, needs the reverse, which
  is new: `internal/blocknote` parses Markdown with goldmark, is tested against
  the output of BlockNote's own parser, and turns `@handle` into a mention.
  `doc write` replaces the whole document.
- `doc edit`, `grep`, `pull` and `push` run the MCP package, so the rules that
  keep unchanged blocks and merge concurrent changes exist once. They need
  Node.js.

## Sign-in

`paca auth login --server https://paca.example.com`

- Discovers `/.well-known/oauth-authorization-server`, registers a public
  client, and runs authorization code + PKCE with a `127.0.0.1` redirect.
- Without a local browser (SSH), it prints the URL and accepts the pasted
  redirect URL.
- `--with-api-key` reads a key from stdin. `PACA_API_KEY` and `PACA_API_URL`
  override the stored sign-in.
- Credentials are kept in the user's config directory, mode 0600, never in a
  repository.
- Refresh tokens rotate and a reused one revokes the whole grant, so refreshing
  takes a file lock shared by every `paca` process.

## Agent sign-in

`paca agent login <agent>` asks the browser to let this computer act as that
agent.

- The authorize request carries the `agent` scope with the agent's id, and the
  project's for a project agent. The scope never comes with `mcp`, and server
  metadata does not advertise it, so an MCP client does not ask for it.
- The consent page names the agent. Approval goes to an agent-scoped consent
  route whose router gate equals the one for minting an agent key: signed-in
  session, `agents:write`, and control of the agent.
- The token's subject is the agent; the API authenticates it as an agent
  account. A migration lets `oauth_tokens` reference any account and records who
  approved it.
- That person can revoke it under Connected apps, which also disconnects the
  bridge. A new bridge token ends the agent's sign-ins too. Otherwise the grant,
  like an agent key, lasts until it expires or the agent or that person is
  deleted.
- With OAuth on, creating an ACP agent in the web app mints no bridge token and
  no API key.

## ACP gateway

`paca agent bridge` keeps the wire protocol, session scopes and multi-agent
config of the old bridge.

- With an agent sign-in, each connect exchanges the token for a bridge ticket
  (`POST /api/v1/agents/me/bridge-ticket`) that opens one connection within 60 seconds, signed like
  the terminal tickets, which `agent-runner` verifies.
- `agent-runner` checks every 30 seconds that a connected bridge's sign-in or
  token still stands, so revoking it takes effect even if the API's disconnect
  call does not arrive.
- It hands the coding CLI a Paca MCP server in ACP `session/new`
  (`paca mcp --agent <id>`), so there is no key to paste and no `mcp add` step.
  `--no-mcp` turns this off.
- `paca mcp` runs `@paca-ai/paca-mcp` behind a proxy on `127.0.0.1` that adds the
  current token. The child process never holds a Paca credential.
- The old bridge token and agent API keys still work.

## Signing in the coding CLI

`paca agent auth` starts the provider's ACP adapter, lists the sign-in methods it
advertises, and runs the one chosen. Method ids are read from the adapter.

| Provider | Browser sign-in |
|---|---|
| Claude Code | Claude subscription or Console login |
| Codex | ChatGPT, or a device code |
| Gemini CLI | Google account (headless behaviour unverified) |
| OpenCode, Goose | Their own `auth login` / `configure` |

Paca never sees these credentials.
