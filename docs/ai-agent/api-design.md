# AI Agent — REST API Design

This document describes the public REST endpoints added to `services/api` for AI Agent management.

All endpoints follow the existing Paca API conventions: JWT authentication, project-scoped authorization, and standard error envelope `{"error": "..."}`.

Every agent has an `agent_type` of either `llm` or `acp` (default `llm` when omitted). The two types are mutually exclusive in both configuration and execution:

- **`llm`** — Paca runs the conversation itself, in an isolated Docker container, using the `llm_provider`/`llm_model`/`llm_api_key`/`llm_base_url` fields. See [overview.md](overview.md) for the sandboxed execution model.
- **`acp`** — the conversation runs on the user's own machine via the [`paca agent bridge`](../../apps/cli/README.md) daemon, connecting to a coding CLI (Claude Code, Codex, Gemini CLI, or a custom [ACP](https://agentclientprotocol.com) server) the user already has installed and authenticated there. Paca never sees, stores, or requests an LLM credential for `acp` agents — `llm_api_key` is neither required nor read for this type. The only credential Paca manages is the one that connects the bridge (the agent's OAuth sign-in or its bridge token, both described below); it authenticates the WebSocket link, not the LLM.

---

## Agent Management

### `GET /api/v1/projects/:projectId/agents`

List the agents visible in a project, ordered by name and cursor-paginated: the project's own agents plus any global agents invited into it. Query: `page_size` (1-100, default 30), `cursor` (the previous page's `next_cursor`), `search` (every word must appear in the name, handle or description), `ids` (up to 100 agent ids — a batch lookup), and `scope` (`project` or `global`) to keep only one kind. The same pagination applies to `GET /api/v1/admin/agents` and `GET /api/v1/agents` (the global agents).

The two global listings differ in what they return. `GET /api/v1/admin/agents` needs `agents:read` and returns each agent's full configuration. `GET /api/v1/agents` is open to every signed-in caller, so that anyone can pick a global agent to invite into a project or chat with (chatting itself needs a permission, see [Global Chat](#global-chat)), and returns only `id`, `agent_scope`, `name`, `handle`, `description`, `avatar_url`, `avatar_thumb_url`, `agent_type`, `llm_provider`, `acp_provider` and `cli_provider`. By default it lists every global agent. With `chattable=true` it lists only those the caller may chat with (`conversations:write`), so none for a caller without the permission; an invalid value answers `400`.

**Project allowlist.** `POST /api/v1/admin/agents` and `PATCH /api/v1/admin/agents/:agentId` accept `allowed_project_ids`: a list of project ids, or `null` for unrestricted (on `PATCH`, omit it to leave it unchanged). Only the `/admin/agents` responses include it, and the project-level agent routes cannot change it. `GET /api/v1/agents?allowed_in_project=<projectId>` returns only agents that may be invited into that project. Inviting or running an excluded agent fails with `403 AGENT_PROJECT_NOT_ALLOWED`.

**Response:**
```json
{
  "page_size": 30,
  "next_cursor": null,
  "items": [
    {
      "id": "uuid",
      "project_id": "uuid",
      "member_id": "uuid",
      "name": "Dev Bot",
      "handle": "dev-bot",
      "avatar_url": null,
      "agent_type": "llm",
      "llm_provider": "anthropic",
      "llm_model": "claude-sonnet-4-6",
      "llm_base_url": "",
      "acp_provider": null,
      "acp_command": [],
      "has_acp_bridge_token": false,
      "max_iterations": 50,
      "timeout_minutes": 30,
      "created_at": "2026-05-19T00:00:00Z"
    }
  ]
}
```

---

### `POST /api/v1/projects/:projectId/agents`

Create a new agent. This also creates the corresponding `project_members` row with `member_type = 'agent'`.

**Request body (`agent_type: "llm"`, the default):**
```json
{
  "name": "Dev Bot",
  "handle": "dev-bot",
  "agent_type": "llm",
  "llm_provider": "anthropic",
  "llm_model": "claude-sonnet-4-6",
  "llm_api_key": "sk-ant-...",
  "llm_base_url": null,
  "system_prompt": "You are a senior software engineer...",
  "max_iterations": 50,
  "timeout_minutes": 30,
  "role_ids": ["uuid"]
}
```

`llm_provider`, `llm_model`, and `llm_api_key` are required when `agent_type` is `llm`. `llm_api_key` is stored in the secrets store; only a reference (`llm_api_key_secret`) is kept on the `agents` row.

**Request body (`agent_type: "acp"`):**
```json
{
  "name": "Local Claude Code",
  "handle": "local-claude",
  "agent_type": "acp",
  "acp_provider": "claude-code",
  "role_ids": ["uuid"]
}
```

`acp_provider` (one of `claude-code`, `codex`, `gemini-cli`, `goose`, `opencode`, `custom`) is required when `agent_type` is `acp`. `acp_command` is required only when `acp_provider` is `custom` — built-in providers resolve a default launch command themselves, via a small registry in the bridge daemon itself (`apps/cli/internal/provider`, e.g. `"goose"` → `["goose", "acp"]`), not anything Paca's own backend knows about. `acp_model` and `acp_effort` are optional strings (`acp` agents only; accepted on create and update, project-scoped and global, and returned on the agent when non-empty). The bridge passes each to the agent exactly as stored when it starts a session, so they take effect on the next session rather than one already running; Paca trims both and rejects a value longer than 200 bytes or containing control characters with `400` and code `AGENT_ACP_MODEL_INVALID`, but does not check that the provider supports it: a value the agent rejects is logged by the bridge and the provider default is used. An empty string clears a value on update.

`acp_auto_approve` (`acp` agents only, on create and update, default `true`) decides who answers the permission requests of the coding CLI. When it is `true`, the bridge approves them itself. When it is `false`, the bridge leaves the CLI in a mode that asks, each request appears in the conversation as a [`permission_request` event](realtime-events.md), and the turn waits until a person [answers it](#post-apiv1projectsprojectidconversationsconversationidpermission-requestsrequestidanswer) or stops the turn. It applies from the next turn; if it changed, the bridge restarts the CLI first. A turn fails if the connected bridge is too old to ask, or if the CLI will not switch to a mode that asks. The setting controls what the CLI asks, not what it may do: rules and modes in the user's own CLI configuration can still allow things unasked, and an account or agent with `agents:write` can switch it back on.

None of the `llm_*` fields apply to `acp` agents, nor do `system_prompt`, `git_committer_name`, or `git_committer_email` — the local ACP client owns its own system prompt and git identity, so Paca rejects a non-empty value for any of those fields on a non-`llm` agent (create and update, project-scoped and global) with `400` and code `AGENT_FIELD_NOT_SUPPORTED_FOR_TYPE`. The message and `error_details.fields` (comma-separated) name the offending fields, e.g. `field not supported for this agent type: system_prompt, git_committer_email`. Empty values are accepted, so clients that echo defaults keep working. The same applies to `provider_cli` agents (project-scoped only).

**Response:** `201 Created` with the created agent object.

---

### `GET /api/v1/projects/:projectId/agents/:agentId`

Get a single agent, including its MCP servers, skills, and hooks.

**Response:**
```json
{
  "id": "uuid",
  "name": "Dev Bot",
  "handle": "dev-bot",
  "agent_type": "llm",
  "system_prompt": "...",
  "mcp_servers": [
    {
      "id": "uuid",
      "server_name": "fetch",
      "transport": "stdio",
      "command": "uvx",
      "args": ["mcp-server-fetch"],
      "is_enabled": true
    }
  ],
  "skills": [
    {
      "id": "uuid",
      "skill_name": "developer",
      "skill_source": "inline",
      "triggers": ["implement", "fix", "refactor"],
      "is_enabled": true
    }
  ],
  "hooks": [
    {
      "id": "uuid",
      "agent_id": "uuid",
      "event": "tool.call.before",
      "matcher": "developer__shell",
      "command": "exit 0",
      "timeout_seconds": 10,
      "blocking": true,
      "on_error": "open",
      "enabled": true,
      "position": 0
    }
  ]
}
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId`

Update agent configuration. `agent_type` itself is immutable after creation — only the fields belonging to the agent's existing type (`llm_*` or `acp_*`) can be updated.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId`

Soft-delete the agent and its corresponding project member. Stops any running conversations for this agent. A global agent is deleted everywhere, as by `DELETE /api/v1/admin/agents/:agentId`: it leaves every project and project group, not only this project.

---

## ACP Local Bridge

Endpoints for `acp`-type agents only; return an error for `llm`-type agents.

### `POST /api/v1/projects/:projectId/agents/:agentId/acp-bridge-token`

Issue a new local-bridge connection token, invalidating any previous one and ending every OAuth sign-in as this agent. The plaintext token is returned once — only its hash is persisted, so it cannot be retrieved again after this response.

**Response:**
```json
{
  "token": "<plaintext-token>",
  "run_command": "PACA_ACP_TOKEN=<plaintext-token> paca agent bridge --agent-id <agent-id> --server https://your-paca-instance.example.com",
  "run_command_powershell": "$env:PACA_ACP_TOKEN='<plaintext-token>'; paca agent bridge --agent-id <agent-id> --server https://your-paca-instance.example.com"
}
```

The bridge refuses a `--server` that is plain `http://` on another machine unless the user adds `--allow-insecure` (see [the bridge README](../../apps/cli/README.md#use-https)). Neither command includes it; the web UI warns when the returned URL needs it.

---

### `GET /api/v1/projects/:projectId/agents/:agentId/acp-bridge-status`

Live connected/disconnected status for the agent's local bridge, proxied from `services/agent-runner`'s presence check.

**Response:**
```json
{ "connected": true }
```

---

## Agent sign-in (OAuth)

`paca agent login <agent>` signs a computer in as one `acp` agent, so the bridge needs no token or API key. It is an authorization code + PKCE flow of the API's OAuth server with the scope `agent offline_access` and the parameters `agent_id` and, for an agent of a project, `project_id`. The `agent` scope is never combined with `mcp`, and is not listed in the server's metadata.

### `GET` / `POST /api/v1/projects/:projectId/agents/:agentId/oauth-consent`
### `GET` / `POST /api/v1/admin/agents/:agentId/oauth-consent`

What the consent page reads and posts for such a request. Signed-in session only, and the same permission as generating an agent's key (`agents:write` and control of the agent). The query's `agent_id` and `project_id` must be the ones in the path. The general `/api/v1/oauth/consent` can only deny an agent request.

The tokens act as the agent. They stop working when the agent or the approving person is deleted, when that person disconnects it under Connected apps, or when a bridge token is generated for the agent.

### `GET /api/v1/agents/me`

The signed-in agent: `id`, `name`, `handle`, `agent_type`, `scope`, `project_id`.

### `POST /api/v1/agents/me/bridge-ticket`

For an agent's OAuth sign-in only (not an agent API key). Returns `{"ticket": "...", "expires_in": 60}`; the bridge sends the ticket in its `hello` frame, and `services/agent-runner` verifies it with the shared internal key. The ticket names the sign-in it was asked for under; `agent-runner` refuses it, and drops a connection it opened, once that sign-in is revoked.

---

## Agent MCP Servers

### `GET /api/v1/projects/:projectId/agents/:agentId/mcp-servers`

List MCP servers configured on an agent. **Response:** `{"items": [...]}`, each item shaped like the `mcp_servers` entries above.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/mcp-servers`

Add an MCP server to an agent.

**Request body:**
```json
{
  "server_name": "repomix",
  "transport": "stdio",
  "command": "npx",
  "args": ["-y", "repomix@1.4.2", "--mcp"],
  "env": {}
}
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/mcp-servers/:serverId`

Update or enable/disable an MCP server.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/mcp-servers/:serverId`

Remove an MCP server from an agent.

---

## Agent Skills

### `GET /api/v1/projects/:projectId/agents/:agentId/skills`

List skills attached to an agent. **Response:** `{"items": [...]}`, each item shaped like the `skills` entries above.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/skills`

Add a skill to an agent.

**Request body (inline):**
```json
{
  "skill_name": "code-review-guide",
  "skill_source": "inline",
  "skill_content": "---\nname: code-review-guide\ndescription: Project code review guidelines.\n---\n\n# Code Review Guidelines\n...",
  "triggers": ["review", "pr"]
}
```

**Request body (GitHub URL):**
```json
{
  "skill_name": "github-workflow",
  "skill_source": "github_url",
  "source_url": "https://github.com/OpenHands/extensions/blob/main/github/SKILL.md",
  "triggers": ["github", "git"]
}
```

`skill_source` is one of `inline`, `marketplace`, or `github_url`.

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/skills/:skillId`

Update or enable/disable a skill.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/skills/:skillId`

Remove a skill.

---

## Agent Hooks

Lifecycle shell commands attached to an `llm` agent. `tool.call.before` hooks run inside the agent's sandbox with a JSON payload on stdin at the ACP permission seam and can block the tool call. The other events (`session.start`, `turn.start`, `tool.call.after`, `turn.end`) also run inside the sandbox but are observational: hook errors never fail the turn, and `session.start`/`turn.start` stdout is prepended to the prompt message. Hooks are not supported for `acp` or `provider_cli` agents. The same routes exist under `/api/v1/admin/agents/:agentId/hooks` for global agents.

`event` is one of `session.start`, `turn.start`, `tool.call.before`, `tool.call.after`, or `turn.end`. `timeout_seconds` defaults to `10` and must be between `1` and `60`. `on_error` is `open` (default) or `closed`. `blocking` must be `true` for `tool.call.before` and `false` for every other event; on create it defaults from `event`, and on `PATCH` changing `event` recomputes it unless `blocking` is sent explicitly. `enabled` defaults to `true` and `position` defaults to `0`.

### `GET /api/v1/projects/:projectId/agents/:agentId/hooks`

List hooks attached to an agent, ordered by `(position, id)`. **Response:** `{"items": [...]}`.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/hooks`

Add a hook to an agent.

**Request body:**
```json
{
  "event": "tool.call.before",
  "matcher": "developer__shell",
  "command": "exit 0",
  "timeout_seconds": 10,
  "blocking": true,
  "on_error": "open",
  "enabled": true,
  "position": 0
}
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/hooks/:hookId`

Update or enable/disable a hook. Omitted fields keep their current values.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/hooks/:hookId`

Remove a hook.

---

## Stored Secrets and Their Destination

API keys and MCP header and env values are write-only, so whoever changes where one is sent has to send it again, or drop it. Each of these returns `400`:

| Change | Error code |
|---|---|
| `llm_provider`, `llm_base_url` or `cli_provider` without `llm_api_key` / `cli_api_key`, while a key is stored (`""` removes the key) | `AGENT_API_KEY_REENTRY_REQUIRED` |
| Adding or replacing an endpoint, proxy or CA variable (`OPENAI_HOST`, `ANTHROPIC_BASE_URL`, `HTTPS_PROXY`, `SSL_CERT_FILE`, …) while a key is stored | `AGENT_ENV_VAR_REDIRECTS_API_KEY` |
| An MCP server's `url` while keeping stored headers, or its `command`/`args` while keeping stored env values | `AGENT_MCP_SECRETS_REENTRY_REQUIRED` |
| A project's Jev `base_url` without `api_key` | `PROJECT_JEV_API_KEY_REENTRY_REQUIRED` |
| A `call_api` node's `url` while keeping stored header values or body | `AUTOMATION_SECRETS_REENTRY_REQUIRED` |
| An SSO provider's `issuer_url` without `client_secret` | `SSO_CLIENT_SECRET_REENTRY_REQUIRED` |

Secret values are encrypted at rest with `ENCRYPTION_KEY`. Without it, a request that would store one returns `503 ENCRYPTION_NOT_CONFIGURED`. MCP `url` and `args` are not secrets: anyone with `agents:read` can read them, so put credentials in `env` or `headers`.

To point an agent at an endpoint that only a variable can express, remove the key, set the variable, then enter the key again. This does not contain the key inside the sandbox: whoever can change what the agent runs or is told can still read it there.

---

## Agent Environment Variables

`llm`-type agents only — secret environment variables injected into the agent's sandbox container at conversation start (e.g., a repo-specific token an MCP server needs). Unsupported for `acp` agents, which run entirely in the user's own local environment instead.

### `GET /api/v1/projects/:projectId/agents/:agentId/env-vars`

List env vars for an agent. **Response:** `{"items": [...]}`. Values are always redacted (`"***"`) — the plaintext is never returned once set.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/env-vars`

Add an env var.

**Request body:**
```json
{ "key": "GITHUB_TOKEN", "value": "ghp_..." }
```

---

### `PATCH /api/v1/projects/:projectId/agents/:agentId/env-vars/:envVarId`

Replace an env var's value.

---

### `DELETE /api/v1/projects/:projectId/agents/:agentId/env-vars/:envVarId`

Remove an env var.

---

## LLM Models & Skill Templates

Two read-only, project-agnostic reference endpoints under `/api/v1/agents`, used by the agent creation/edit UI:

### `GET /api/v1/agents/llm-models`

Proxies to `services/agent-runner`'s `/llm/models`, returning the verified LLM models available, grouped by provider.

If agent-runner is unreachable (for example, scaled to 0 with `PACA_AGENT_RUNNER=no`), the endpoint returns `200` with `{}` and logs a warning. A runner that answers with an error still returns `500`.

---

### `GET /api/v1/agents/skill-templates`

Lists the built-in skill templates (`developer`, `ba`, `manual-tester`, `po-assistant`) that a new agent's skills can be seeded from — see [overview.md](overview.md#skill-templates).

**Response:**
```json
[
  {
    "slug": "developer",
    "name": "Developer",
    "description": "...",
    "content": "---\nname: developer\n...",
    "triggers": ["implement", "fix", "refactor"]
  }
]
```

---

## Conversations

Conversations are project-scoped, not nested under a specific agent — a project's conversation history spans all of its agents.

### `GET /api/v1/projects/:projectId/conversations`

List conversations for the project, cursor-paginated (not offset-based).

**Query params:** `?status=running&agent_id=<uuid>&cursor=<opaque>&page_size=20`

Add `interrupted=true` to list only conversations whose last turn was interrupted (see `interrupt_reason` below).

A conversation carries `interrupt_reason` when its last turn ended without completing, and `retry_of_conversation_id` when it was created by the retry endpoint below. `interrupt_reason` is one of:

| Value | Meaning |
|---|---|
| `runner_shutdown` | agent-runner was shut down (deploy, node drain) mid-turn |
| `orphaned` | agent-runner died mid-turn; its reconciliation found no live sandbox, or an `acp` turn well past the agent's timeout |
| `timeout` | the turn hit the agent's timeout |
| `max_tool_calls` | the turn hit the agent's tool-call cap |
| `provider_rate_limit` | the LLM provider rate-limited the run |
| `provider_credits` | the LLM provider account is out of credits or quota |
| `sandbox_start_failed` | the sandbox or attached environment could not be started |
| `bridge_offline` | an `acp` agent's local bridge was not connected |
| `error` | any other failure |

It is cleared as soon as the conversation runs again.

**Response:**
```json
{
  "items": [
    {
      "id": "uuid",
      "agent_id": "uuid",
      "agent_name": "Dev Bot",
      "agent_handle": "dev-bot",
      "trigger_type": "task_assigned",
      "task_id": "uuid",
      "status": "running",
      "iteration_count": 12,
      "branch_name": "agent/implement-oauth-login",
      "pr_url": null,
      "started_at": "2026-05-19T10:00:00Z",
      "finished_at": null
    }
  ],
  "page_size": 20,
  "next_cursor": "<opaque-or-null>"
}
```

---

### `GET /api/v1/projects/:projectId/conversations/:conversationId`

Get full conversation detail.

---

### `GET /api/v1/projects/:projectId/conversations/:conversationId/events`

Offset-paginated list of conversation events. `event_type`'s value space depends on the agent's `agent_type` — see [realtime-events.md](realtime-events.md#events) for the full table of values for each.

**Query params:** `?offset=0&limit=50` (`limit` capped at 200, defaults to 50)

**Response (`llm`-type agent, via `services/agent-runner`):**
```json
{
  "items": [
    {
      "id": "uuid",
      "event_index": 0,
      "event_type": "user_message",
      "event_source": "user",
      "payload": { "content": { "type": "text", "text": "Implement the OAuth login flow..." } },
      "created_at": "2026-05-19T10:00:01Z"
    },
    {
      "id": "uuid",
      "event_index": 1,
      "event_type": "tool_call",
      "event_source": "agent",
      "payload": { "sessionUpdate": "tool_call", "toolCallId": "call_1", "title": "Developer: Shell" },
      "created_at": "2026-05-19T10:00:03Z"
    }
  ],
  "total": 45
}
```

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/pause`

Interrupt the in-flight turn without tearing anything down — for `llm` agents the container keeps running; for `acp` agents a `pause_turn` message is forwarded to the bridge. A no-op if nothing is currently running. There is no `resume` endpoint.

**Response:** `200 OK` `{"message": "conversation pause requested"}`

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/permission-requests/:requestId/answer`

Answer a permission request of an `acp` agent whose `acp_auto_approve` is off. `requestId` and the options come from the conversation's `permission_request` event. There is no time limit: the time a turn waits for an answer does not count towards the agent's `timeout_minutes`, and the request survives a lost connection of the bridge.

Requires `conversations:write` and a signed-in browser session. API keys and OAuth tokens are refused: the agent runs as the user of its computer and could read the ones saved there, so with those it could approve its own request.

```json
{ "option_id": "allow_once" }
```

**Response:** `202 Accepted`. The bridge takes the first answer that reaches it and reports it as a `permission_resolved` event. If the bridge is not connected, the request stays open and can be answered again. If the bridge was restarted in the meantime, the agent is gone and the answer ends the conversation as `failed`.

**Errors:** `404 AGENT_PERMISSION_REQUEST_NOT_FOUND`; `400 AGENT_PERMISSION_OPTION_INVALID` (not one of the offered options); `409 AGENT_PERMISSION_REQUEST_CLOSED` (already answered or cancelled); `409 AGENT_CONVERSATION_NOT_RUNNING` (the turn is over).

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/stop`

Permanently stop a conversation. For `llm` agents this also destroys the container; for `acp` agents a `stop_turn` message is forwarded to the bridge instead.

**Response:** `200 OK` `{"message": "conversation stopped"}`

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/retry`

Re-run a `failed` or `stopped` conversation that was not a chat (`task_assigned`, `comment_mention`, `description_write`, `automation_message`). Creates a new conversation with the same agent, trigger, task and message, links it through `retry_of_conversation_id`, and dispatches it through the agent's parallelism queue. The agent's environment and the installed Git provider plugins are resolved again. Requires `conversations:write`, like stop and pause.

Chats are continued by sending a message instead. Conversations created before trigger storage was added can be retried only for `task_assigned` and `description_write`.

**Response:** `201 Created` with the new conversation.

**Errors:** `409 AGENT_CONVERSATION_NOT_RETRYABLE` (a chat, not failed/stopped, or no trigger to replay); `409 AGENT_CONVERSATION_RETRY_IN_PROGRESS` (an earlier retry is still queued or running).

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/heartbeat`

Keepalive ping (~30s interval) from a client actively viewing a conversation, refreshing its idle timer.

**Response:** `200 OK` `{"status": "ok"}`

---

### `POST /api/v1/projects/:projectId/conversations/:conversationId/messages`

Send an additional message to a conversation. Requires the conversation to already be in `running` status — sending to a `paused` conversation returns an error rather than resuming it.

**Request body:**
```json
{
  "message": "Actually, please also add tests for the new endpoint."
}
```

---

## Agent Chat Sessions

Chat sessions are nested under their agent, not the project — a session is always between one member and one agent.

### `GET /api/v1/projects/:projectId/agents/:agentId/chat-sessions`

List chat sessions for the calling member with this agent. **Response:** `{"items": [...]}`.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/chat-sessions`

Start a new chat session with an agent.

**Request body:**
```json
{
  "message": "Can you help me write the acceptance criteria for PACA-42?"
}
```

**Response:** `201 Created` `{"session": {...}, "conversation": {...}}`.

---

### `POST /api/v1/projects/:projectId/agents/:agentId/chat-sessions/:sessionId/messages`

Send a follow-up message in an existing chat session. **Response:** `201 Created` `{"conversation": {...}}` — the (possibly new) conversation this message triggered. There is no separate "list messages" endpoint — a session's `conversation_id` links to its conversation, whose message history is read via the conversation events endpoint above.

---

## Global Chat

Chatting with a global agent outside any project. The routes mirror the project ones above, without the project:

| Route | Permission |
|---|---|
| `GET /api/v1/agents/:agentId/chat-sessions` | `conversations:read` on `agent/<agentId>` |
| `POST /api/v1/agents/:agentId/chat-sessions` | `conversations:write` on `agent/<agentId>` |
| `POST /api/v1/agents/chat-sessions/:sessionId/messages` | `conversations:write` on the session's agent |
| `GET /api/v1/agents/conversations` | `conversations:read` on `agent/*` |
| `GET /api/v1/agents/conversations/:conversationId`, `GET .../events`, `POST .../heartbeat` | `conversations:read` on the conversation's agent |
| `POST /api/v1/agents/conversations/:conversationId/stop`, `.../pause`, `.../messages` | `conversations:write` on the conversation's agent |
| `POST /api/v1/agents/conversations/:conversationId/permission-requests/:requestId/answer` | `conversations:write` on the conversation's agent, signed-in session only |
| `PATCH`, `DELETE /api/v1/agents/conversations/:conversationId` | `conversations:write` on the conversation's agent |
| `POST /api/v1/agents/resolve-auto` | `conversations:write` on `agent/*` |

The built-in `USER` role, which every new account starts with, holds both actions on every global agent. A caller without the permission gets `403 FORBIDDEN`. A conversation or session that does not exist answers `404` to a caller who holds the action on `agent/*`, and `403` to everyone else. A project's chat session counts as one that does not exist here.

Callers only ever see their own sessions and conversations: someone else's answers `404`, even with the permission. The conversation list, and the agents `resolve-auto` picks from, leave out agents the caller's roles deny. When none is left, `resolve-auto` answers `404 AGENT_NOT_FOUND`.
