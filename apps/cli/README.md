# paca

The Paca command line: work with projects, tasks and documents from a terminal
or a script, run the Paca MCP server without an API key, and connect **ACP**
agents to a coding CLI on your own computer.

## Install

```sh
curl -fsSL https://github.com/Paca-AI/paca/releases/latest/download/install-cli.sh | bash
```

Windows users download the `.zip` of a
[release](https://github.com/Paca-AI/paca/releases/latest). From source
(Go 1.26+):

```sh
cd apps/cli
go build -o paca ./cmd/paca
```

`paca mcp`, `paca doc pull|push|edit|grep` and the built-in coding CLIs also
need Node.js 22 or later.

The installer checks the archive against the release's signed `SHA256SUMS`; see
[Verifying release downloads](../../docs/deployment/README.md#verifying-release-downloads).

## Sign in

```sh
paca auth login --server https://paca.example.com
```

This signs in with OAuth in your browser. On a machine without one, open the
printed URL elsewhere and paste back the address of the page that fails to
load. A server without OAuth (a plain `http` address that is not loopback, or
`PACA_OAUTH=no`) takes an API key instead:

```sh
paca auth login --server http://10.0.0.5 --with-api-key < key.txt
```

In scripts and CI, set `PACA_API_URL` and `PACA_API_KEY`. Sign-ins are kept in
your user config directory (`PACA_CONFIG_DIR` overrides it), never in a
repository.

## Use it

```sh
paca project list
paca config set project PACA          # or -p PACA, or PACA_PROJECT_ID
paca task list --status "In Progress"
paca task create --title "Fix the login redirect" --type Bug
paca task view PACA-12
paca task edit PACA-12 --status Done --assignee @sam
paca doc read Guides/Deploying
paca doc write Notes/Today --file notes.md
paca file download <file-id>
paca repo clone owner/name
paca api GET /users/me                # any endpoint, like `gh api`
```

Where a command names something, type its name: a task number or `PACA-12`, a
document path, a status, sprint, member, role or agent. An id always works.
`edit` also answers to `update`. `none` clears a field in an edit, and lists the
tasks without a sprint, assignee, type or epic: `paca task list --assignee none`.

`paca --help` lists every command. `--json` prints the API's data. A command
with a body also takes `--field key=value` and `--data @file`, so no API field
is out of reach. A command that deletes asks first, or takes `--yes`.

Exit codes: 0 ok, 1 error, 2 conflict, 3 server unreachable, 4 not signed in.

Account security (API keys, two-factor, passkeys, sessions, connected apps,
password, agent keys) is changed in the web app only; `paca account open`
takes you there.

## MCP

```sh
claude mcp add paca -- paca mcp
```

The MCP client needs no API key: `paca mcp` runs `@paca-ai/paca-mcp` behind a
proxy on `127.0.0.1` that adds the CLI's current token.

## Run an agent on your computer

An agent of type **ACP** runs on your machine, in your project's directory,
with your own git access. Nothing is cloned into a cloud sandbox. The Agents
page of the web app shows these steps with your agent's ids filled in.

1. Sign the coding CLI in to its model provider, unless it already is. This
   uses your Claude, ChatGPT or Google account, so no API key is needed, and
   Paca never sees it:

   ```sh
   paca agent auth claude-code     # or codex, gemini-cli, goose, opencode
   ```

2. Sign this computer in as the agent. You approve it in the browser, which
   takes permission to manage the agent:

   ```sh
   paca agent login <agent> --project <project> --server https://paca.example.com
   ```

3. Run it from the project's directory and keep it running:

   ```sh
   cd /path/to/your/project
   paca agent bridge
   ```

The bridge gives the coding CLI the Paca MCP server itself, acting as the
agent, so there is no `mcp add` step and no key in the CLI's configuration
(`--no-mcp` turns this off). Remove the sign-in with
`paca auth logout --agent <agent-id>`, or under **Connected apps** in the web
app.

For Claude Code, Codex and Gemini CLI, Paca's skill teaches the agent the task
and document workflow. Install it from the project's directory:

```sh
PACA_API_URL=<your-paca-url> \
  curl -fsSL https://raw.githubusercontent.com/Paca-AI/paca/master/scripts/install-paca-skills.sh | bash
```

See [install-skills.md](../../docs/guides/install-skills.md).

### With a bridge token instead

The token from the Agents page still works, and is the only way on a server
without OAuth:

```sh
PACA_ACP_TOKEN=<token> paca agent bridge --agent-id <agent-id> --server <url>
```

`PACA_ACP_AGENT_ID`, `PACA_ACP_TOKEN` and `PACA_ACP_SERVER` set the same. A
token only connects the agent: add the Paca MCP server to the coding CLI
yourself, with the agent's own API key, as the Agents page shows.
`paca-acp-bridge`, the program this replaces, is installed as a link to `paca`
and takes the same arguments.

### Use HTTPS

The connection carries your credential (bridge ticket or token), your task
prompts, and everything the agent sends back. The bridge therefore connects to
`https://` / `wss://` servers, and accepts unencrypted `http://` / `ws://` only
for this machine (`localhost`, `127.0.0.0/8`, `[::1]`). This also applies to
redirects.

If your instance is served over plain HTTP, for example on a home or office
network, set up HTTPS. If you can't, and you accept that anyone who can watch
that network can steal the credential and read or alter the conversations, pass
`--allow-insecure` or set `PACA_ACP_ALLOW_INSECURE=1`:

```sh
PACA_ACP_TOKEN=<token> paca agent bridge \
  --agent-id <agent-id> --server http://192.168.1.10 --allow-insecure
```

It applies to every agent in the process, including with `--config`.

### Keeping the bridge token private

The bridge takes `PACA_ACP_TOKEN` out of the environment of every process it
spawns, and on Linux also stops those processes from reading it through
`/proc`. The older `--token <token>` flag still works but is deprecated: any
local user can read it in the process list.

This does not sandbox the agent. It runs as your OS user, so it can read any
file you can: a `token_file`, a shell history that holds the command, and the
sign-ins that `paca` saves. On macOS it can also read the bridge's environment
(`ps -E`). If you think a token has leaked, regenerate it in Paca; if a sign-in
has, remove it under **Connected apps**.

### Run several agents together

One bridge process can run several agents of one Paca server:

```json
{
  "server": "https://paca.example.com",
  "agents": [
    { "agent_id": "550e8400-e29b-41d4-a716-446655440000", "workspace": "../backend" },
    {
      "agent_id": "550e8400-e29b-41d4-a716-446655440001",
      "token_file": "secrets/frontend.token",
      "workspace": "../frontend"
    }
  ]
}
```

```sh
paca agent bridge --config /path/to/agents.json
```

An agent without a `token_file` uses its sign-in from `paca agent login`.
Relative paths resolve from the directory of the config file. Keep token files
readable by the bridge's user only, and out of version control. Agent ids must
be unique, and all entries are checked before anything connects. `--log-level`,
`--session-scope`, `--session-idle-minutes` and `--auth-method` apply to all of
them.

### Providers

- **Claude Code, Codex, Gemini CLI** are started with `npx`.
- **Goose** and **OpenCode** must be on your `PATH` (`npm i -g opencode-ai`, or
  see [opencode.ai](https://opencode.ai/docs)). On Windows, run the bridge from
  a shell where `opencode --version` works.
- **Custom**: any [Agent Client Protocol](https://agentclientprotocol.com)
  server.

The coding CLI keeps its own MCP servers, skills and git credentials; the
bridge only adds Paca's server.

### How it works

The bridge starts the coding CLI as a local process in the workspace and speaks
ACP to it over standard input and output. By default it asks for the session
mode that skips permission prompts, and otherwise approves each request. When
"Auto-approve permission requests" is off in the agent's settings, it leaves the
coding CLI in a mode that asks, shows each request in the conversation and waits
for a person to answer it there. What your own configuration of the coding CLI already allows is still
not asked. For this, Goose is started with `GOOSE_MODE=approve`, and Codex is
switched from its default mode, which edits the workspace without asking, to
`read-only`, in which it asks first. After the
setting changes, the next turn starts the coding CLI anew; one that cannot
load an earlier session starts without its history.

Replies, reasoning and tool calls stream back to Paca
over an authenticated WebSocket (`/agent-bridge/ws`), where they are stored
like any other conversation. Stop in the web app sends the CLI a
`session/cancel`. The bridge reconnects on its own.

When the coding CLI offers several ACP authentication methods, name one with
`--auth-method` or `PACA_ACP_AUTH_METHOD`.

## Development

```sh
golangci-lint run && go build ./... && go test -race ./...
```

Two tests keep the commands in step with the rest of the repository: every API
route (`services/api/internal/transport/http/router/testdata/routes.txt`) and
every MCP tool (`apps/mcp/src/__tests__/tool-names.txt`) has a command or a
stated reason to have none. The design is in
[docs/architecture/cli.md](../../docs/architecture/cli.md).
