# Agent Runner — `services/agent-runner` Implementation

The `services/agent-runner` service is a Go service responsible for executing `llm`-type agent conversations using [Goose](https://github.com/block/goose) (via [ACP](https://agentclientprotocol.com/), the Agent Client Protocol) as the execution engine, and for brokering `acp`-type agent conversations to a user's own local coding CLI via `paca agent bridge` (`apps/cli`). It consumes trigger events from a Valkey Stream, manages Docker container lifecycles for `llm`-type agents, and streams conversation events back.

It replaced `services/ai-agent` (Python, OpenHands SDK), which has been fully removed from the repository.

## Table of Contents

- [Technology Stack](#technology-stack)
- [Project Structure](#project-structure)
- [Valkey Stream Protocol](#valkey-stream-protocol)
- [Conversation Execution](#conversation-execution)
- [Docker Container Strategy](#docker-container-strategy)
- [Repository Access](#repository-access)
- [Skills & MCP Server Injection](#skills--mcp-server-injection)
- [Pause / Resume / Stop / Heartbeat](#pause--resume--stop--heartbeat)
- [Interrupted Turns](#interrupted-turns)
- [HTTP Surface](#http-surface)
- [Environment Variables](#environment-variables)

---

## Technology Stack

| Component | Choice | Reason |
|---|---|---|
| Execution engine | [Goose](https://github.com/block/goose) `goose serve`, driven over ACP (HTTP + SSE) | No Go SDK equivalent to OpenHands exists; ACP is a stable, documented wire protocol Goose implements natively |
| Container orchestration | Docker Engine API (`github.com/moby/moby/client`) | Direct control over container lifecycle — no framework wrapper equivalent to OpenHands' `DockerWorkspace` exists for Go |
| Stream consumer/producer | `github.com/redis/go-redis/v9` (Valkey-compatible) | Consume `paca:agent:triggers`, publish `paca:agent:events` |
| DB client | `github.com/jmoiron/sqlx` + `github.com/jackc/pgx/v5` | Read agent config, write conversation status/events |
| HTTP | Go stdlib `net/http` | Serves the ACP bridge WebSocket + two internal endpoints + `/llm/models`; no framework needed for this small a surface |

---

## Project Structure

```
services/agent-runner/
├── go.mod / go.sum
├── Dockerfile
├── cmd/agent-runner/
│   └── main.go                    # wiring: config, repos, executor, consumer, HTTP server
├── internal/
│   ├── acp/                       # ACP-over-HTTP+SSE client (initialize, session/new, session/prompt)
│   ├── acpbridge/                 # acp-type dispatch: WebSocket registry + HTTP server
│   ├── agent/                     # domain types: Config, Trigger, Skill, MCPServer, EnvVar
│   ├── chatsandbox/                # process-local registry of paused chat sandboxes (continuity across turns)
│   ├── config/                    # env var settings + the per-agent rollout Gate
│   ├── executor/                  # ties sandbox lifecycle + acp.Client into one conversation turn
│   ├── handler/                   # per-trigger dispatch: Gate check, executor.Run, event persistence/publishing
│   ├── messaging/                 # Valkey stream consumer, control-message routing, event/status publisher
│   ├── registry/                  # process-local map of conversation_id → in-flight turn's cancel func
│   ├── repository/postgres/       # agent config + conversation status/event repositories
│   ├── sandbox/                   # Docker container lifecycle for the Goose sandbox
│   └── secret/                    # AES-256-GCM encrypt/decrypt for LLM API keys and agent env vars
└── test/e2e/                      # automated E2E suite: real Docker/Postgres/Valkey via testcontainers-go +
                                    # sandbox.Manager, gated on PACA_E2E=1, run by the test-e2e CI job
```

Every real-infra behavior this service has (Docker/Postgres/Valkey/a real `goose serve` container) is covered by `test/e2e/` — see that directory's `common_env_test.go` doc comment and each test file's own doc comment for what it exercises. This used to be a set of manually-run `internal/*/livecheck*` programs, not wired into CI; they were replaced by this automated suite (see `.github/workflows/agent-runner-pr-ci.yml`'s `test-e2e` job).

---

## Valkey Stream Protocol

### Inbound stream: `paca:agent:triggers`

`services/api` publishes to this stream. `agent-runner` consumes it via a single consumer group (`agent-runner-workers`) — it is the only consumer of this stream (see [config.Gate's doc comment](../../services/agent-runner/internal/config/gate.go) for why that wasn't always true, back when `services/ai-agent` also read it independently).

Each new-conversation trigger is handled in its own goroutine, up to `WORKER_CONCURRENCY` at a time — but **two triggers for the same `conversation_id` never run concurrently**, regardless of how close together they arrive (e.g. a user sending two chat messages back to back). `internal/messaging.Consumer` acquires a per-`conversation_id` lock before dispatching a trigger to `handler.Handle`, and holds it for that trigger's entire handling — a second trigger for the same conversation queues behind the first rather than racing it. This matters because a turn's `event_index` allocation (`ConversationRepository.NextEventIndex`, read once per turn and then incremented purely in-memory) and the in-flight-turn registry (`internal/registry.Conversations`, below) are both only safe under that guarantee.

The same stream also carries **control messages** (`agent.stop` / `agent.pause` / `agent.heartbeat`) for an already-running conversation, distinguished from a new-conversation trigger by the entry's own `type` field — there is no separate REST endpoint for pause/resume/stop the way `services/ai-agent` exposed one.

**New-conversation trigger fields:**

| Field | Type | Description |
|---|---|---|
| `trigger_type` | string | `task_assigned` \| `comment_mention` \| `chat_message` \| `description_write` \| `automation_message` |
| `conversation_id` | UUID | Pre-allocated by the API |
| `agent_id` | UUID | |
| `project_id` | UUID | |
| `task_id` / `comment_id` / `chat_session_id` | UUID? | Present depending on `trigger_type` |
| `message` | string | User message text |
| `actor_member_id` | UUID? | Project member who triggered the agent; absent for automation-originated triggers |
| `repo_plugin_ids` | string | Comma-separated repo-plugin IDs available to this trigger |

### Outbound stream: `paca:agent:events`

`agent-runner` appends every conversation event here as a durable log. Nothing in `services/api` currently consumes this stream directly — conversation history is read from Postgres (`agent_conversation_events`, written by `agent-runner` itself via `ConversationRepository.InsertEvent`/`NextEventIndex`, seeded per-conversation so a resumed chat turn's events continue the same index sequence rather than restarting at 0); live UI updates go through the separate `paca.events` Pub/Sub channel below.

### `paca.events` (Pub/Sub)

Every individual conversation event *and* every status transition is published here for `services/realtime`'s WebSocket fan-out — not just terminal events.

### `paca:agent:conversation_status` (stream)

A terminal status (`finished` / `failed` / `stopped` — never `paused`) is appended here once a conversation ends. `services/api`'s automation engine consumes this to resume a graph walk paused at a `trigger_ai_agent` node.

---

## Conversation Execution

The core flow, in `internal/executor/executor.go`'s `Run`:

1. Decrypt the agent's LLM API key and any per-agent environment variables (`internal/secret.Encryptor`).
2. Resolve the LLM provider to Goose's own env var shape (`GOOSE_PROVIDER`, `GOOSE_MODEL`, and a provider-specific API key env var — see `resolveProviderEnv`). A handful of Paca's `llm_provider` values don't match the provider id Goose actually registers them under (verified directly against `block/goose`'s source, not its docs site — see `gooseProviderID`'s doc comment): `"gemini"` is Goose's `"google"` provider, `"deepseek"` is Goose's `"custom_deepseek"`, `"opencode"` (OpenCode Zen) is Goose's `"opencode_zen"`, and `"bedrock"` is Goose's `"aws_bedrock"`. An unmapped mismatch here means every conversation for that provider silently fails to initialize at all, with no ACP-level error to surface — this is why `gooseProviderID` exists as an explicit alias table rather than passing `llm_provider` straight through. OpenCode Go (`"opencode_go"`) is supported via Goose's bundled `opencode_go` provider; the sandbox image pin must stay at Goose ≥ 1.51.0 for its required `x-opencode-session` header. For Bedrock, the agent's API key is passed as `AWS_BEARER_TOKEN_BEDROCK` (AWS Bedrock API key auth); set `AWS_REGION` (for example `us-east-1`) in the agent's environment variables, since Goose's Bedrock client requires a region.
3. Start a dedicated sandbox container (`sandbox.Manager.Start`) — or, for a resumed chat turn, reuse an existing one (see [Pause / Resume / Stop / Heartbeat](#pause--resume--stop--heartbeat)).
4. Complete the ACP handshake: `initialize`, then `session/new` with the working directory and the agent's MCP server list (see [Skills & MCP Server Injection](#skills--mcp-server-injection)).
5. Build the turn's message. For a cold start this folds together the agent's system prompt, its enabled skills' content, project/trigger context, and the user's message into one string — Goose's `session/new` has no system-message-suffix channel the way OpenHands SDK's `AgentContext` did, confirmed empirically against a real `goose serve`, so everything rides in the turn's own message instead (`internal/executor/prompt.go`). A resumed turn sends just the new message — the agent already has full context from earlier turns.
6. `session/prompt` the message, capped at `MaxIterations` tool calls (default 50) and `TimeoutMinutes` (default 30) — Goose enforces no turn cap of its own, confirmed in the protocol spike where a non-converging reply produced 600+ tool-call cycles with no backoff.
7. Every `session/update` notification is forwarded to `onEvent`, supplied by the caller (`handler.Handle`) — `Run` itself has no Valkey/Postgres dependency, so it stays testable without either.

`Run` does **not** tear the sandbox down itself, on success or on error — that decision belongs to the caller, since whether to keep a sandbox alive depends on whether the trigger is chat-type and whether an interruption was a pause or a full stop, information `Run` doesn't have. See `Result`'s doc comment.

After `Run` returns, `handler.Handle` makes one more best-effort ACP call before persisting the turn: `_goose/unstable/session/info` (`acp.Client.SessionInfo`) — a Goose-specific extension outside the standard ACP spec, verified directly against a real, pinned Goose container the same way every other wire shape in `internal/acp` is. If Goose has named the session (its `title` is no longer the `"New Chat"` default it starts every session with), that title is copied onto `agent_conversations.title`, unless the user has already renamed the conversation directly. Bounded by its own short timeout independent of the handler's own long-lived context — a stalled peer must not be able to wedge the turn goroutine over what is purely a naming nicety.

When an environment-backed turn tears down, `handler.tearDownSandbox` also makes a best-effort ACP `session/close` call (`acp.Client.CloseSession`, bounded by a short detached timeout) before closing the local client. A static environment's `goose serve` lives across conversations, so without this call every conversation leaves its in-memory session and MCP subprocesses resident until the container is recreated or runs out of memory; the stored `acp_session_id` stays valid and the next turn resumes via `session/load`. `provider_cli` environment conversations keep their cached client open across turns and close the session when that idle entry is evicted.

---

## Docker Container Strategy

- Each conversation gets a **dedicated Docker container**, started via the Docker Engine API directly (`internal/sandbox.Manager`).
- The sandbox image is `services/agent-server/Dockerfile` — Goose plus Node.js and the Paca MCP package pre-installed. **Must** be this image, not raw upstream Goose: the raw image has no Node.js, so the built-in Paca MCP server can never start, and Goose does not surface that failure as an ACP error — `session/new` just hangs forever instead. This is why `executor.Run` derives a bounded `context.WithTimeout` from `cfg.TimeoutMinutes` (falling back to 30 minutes) for the whole ACP handshake/prompt sequence, rather than trusting the call to fail fast on its own.
- The container is stopped and removed by `sandbox.Manager.Stop`, called explicitly by the caller once it decides teardown is appropriate (see [Conversation Execution](#conversation-execution) above) — not automatically on every turn's end, since a paused chat conversation's container stays alive between turns.
- Containers are placed on this process's own Docker network, isolated from other Paca service containers.
- Port allocation: a configurable port pool (`PORT_POOL_START`/`PORT_POOL_SIZE`, default `10000`–`10099`) tracked in-process; a port is claimed on `Start` and released on `Stop`.
- **Container resource limits**, matching `services/ai-agent`'s own defaults:
  - CPU: 2 cores
  - Memory: 4 GB

---

## Repository Access

`agent-runner` **never clones a repository itself**. Reading, cloning, committing, pushing and reviewing happen inside the sandbox, driven by the agent's own tool calls against the built-in Paca MCP server (`apps/mcp`, running as `npx @paca-ai/paca-mcp` inside the container — see [Skills & MCP Server Injection](#skills--mcp-server-injection)). The Git tools call `services/api`, which resolves the repository's provider and mints a short-lived, repository-scoped credential for each git command; git receives it through a credential helper, so no token is ever in a remote URL, a file, the environment or tool output.

See [git-agent-workflow.md](git-agent-workflow.md) for the tools, the credential helper and the workspace protocol.

---

## Skills & MCP Server Injection

### Skills

`internal/repository/postgres/agent_repository.go` reads an agent's skills directly from the `agent_skills` table. **Unlike `services/ai-agent`, this is not merged with Paca's default skill set or any plugin-contributed skills** — `services/ai-agent`'s `builder.load_default_skills()` fetched and merged those in at conversation-run time (`merge_skills_by_name`); `agent-runner` has no equivalent step. Every row with `is_enabled = true` gets its content folded unconditionally into the turn's initial message (`internal/executor/prompt.go`) — trigger-based (keyword-activated) skill selection has no Goose analog yet either, so this is simpler than `services/ai-agent`'s behavior in two ways at once, not just one. See `agent.Skill`'s doc comment.

### MCP Servers

`internal/executor/executor.go`'s `buildMCPServers` sends the agent's own configured `agent_mcp_servers` rows first, then always appends the built-in Paca MCP server last (so it can't be shadowed by a same-named user entry) whenever `PACA_API_URL` is configured. The server authenticates as the agent itself: `internal/repository/postgres/agent_key_repository.go` provides the agent's own API key (an `api_keys` row of its account; derived from `ENCRYPTION_KEY` and the agent id, so it is stable across conversations and only its hash is stored). The wire shape is ACP's real schema (a `type`-discriminated stdio/http/sse enum, `env` as an array of `{name, value}` pairs) — verified against the spec directly after a hand-guessed shape omitting both made `session/new` hang. `oauth`-transport servers (a value the DB schema allows) have no ACP equivalent yet and are skipped.

### Hooks

`internal/repository/postgres/agent_repository.go` loads an agent's `agent_hooks` rows ordered by `(position, id)` into `agent.Config.Hooks` on every turn (the trigger payload carries only IDs; the runner reads Postgres directly). For `llm` agents, `executor.configurePermissionGate` installs matching enabled `tool.call.before` hooks at the ACP `session/request_permission` seam; the hook command receives the JSON trigger on stdin and its exit code decides allow/block (see `internal/hooks`). The remaining lifecycle events run in the executor (`lifecycle_hooks.go`): `session.start` once per new session, `turn.start` before every prompt, `turn.end` after a successful prompt (top-level `stop_reason` in the payload), with `session.start`/`turn.start` stdout prepended to the prompt message; `tool.call.after` runs in the ACP client when a tool call reaches a terminal status. Non-blocking events are observational: hook errors and timeouts are logged and never fail the turn, and exit code 2 has no effect outside `tool.call.before`.

---

## Pause / Resume / Stop / Heartbeat

There is no REST equivalent to `services/ai-agent`'s `/conversations/:id/pause` etc. — control is entirely message-driven, via `agent.stop` / `agent.pause` / `agent.heartbeat` / `agent.permission_answer` entries on `paca:agent:triggers`, handled by `internal/messaging.Consumer`'s `ControlHandler`:

- **In-flight turn**: `internal/registry.Conversations` is a process-local map of `conversation_id` → the running turn's `context.CancelFunc`, plus which of `stop`/`pause` was requested — read back by the goroutine actually running that turn once its context is cancelled, to decide whether to tear the sandbox down (`stop`) or hand it to `chatsandbox.Registry` to keep alive (`pause`). `Register` returns an ownership token that `Unregister` must present back; this exists specifically so a turn only ever clears the registry entry it itself created, not a newer turn's — belt-and-suspenders alongside the per-`conversation_id` serialization described above.
- **Paused chat sandbox**: `internal/chatsandbox.Registry` holds live `*acp.Client`s (already past `initialize`) for chat conversations between turns. A `chat_message` trigger for a conversation already in this registry resumes the same container instead of cold-starting a new one. `agent.heartbeat` extends its idle deadline; a background reaper (`cmd/agent-runner/main.go`) tears down any entry that's gone idle past `CHAT_SANDBOX_IDLE_TIMEOUT_MINUTES` and isn't currently mid-turn. `agent.stop` for a conversation with no in-flight turn checks this registry directly and tears the sandbox down if found there. `Handler.TeardownPausedChatSandbox` — the shared teardown path both the reaper and `agent.stop` call — re-checks `InFlight.IsRegistered` immediately before popping the sandbox, so a turn that started resuming the same conversation in the meantime (registered before it ever reads the sandbox — see `Handle`'s own comment on that ordering) isn't torn down out from under it.
- **Permission answer**: `agent.permission_answer` carries a person's answer to an `acp` agent's permission request and is forwarded to the agent's bridge as `permission_answer`. A bridge says in its `hello` that it can ask (`capabilities: ["permission_requests"]`), and its presence key in Valkey holds that, so any replica can refuse a turn that an older bridge would run with everything approved.
- **Multi-replica note** (same limitation `services/ai-agent` had): both registries above are process-local. In a multi-replica deployment, a control message is only actionable on whichever replica actually holds that conversation's turn/sandbox — nothing here routes it to the right one.

---

## Interrupted Turns

When a turn ends without completing, agent-runner records why in `agent_conversations.interrupt_reason`, next to `error_message`. Every status write sets both, so the next turn's `running` clears them again. The values (`internal/agent/interrupt.go`, enforced by a CHECK constraint in `services/api`'s migration 000105):

| Reason | Where it is set |
|---|---|
| `timeout` | the turn hit `TimeoutMinutes` (`context.DeadlineExceeded`), or an `acp` turn's watchdog fired |
| `max_tool_calls` | the turn hit `MaxIterations` (`acp.ErrMaxToolCalls`) |
| `provider_rate_limit`, `provider_credits` | `acp.ClassifyProviderError` matched the provider error |
| `sandbox_start_failed` | the sandbox or the attached environment did not start (`executor.ErrSandboxStart`) |
| `bridge_offline` | an `acp` agent's bridge was not connected at dispatch |
| `runner_shutdown` | this process received SIGTERM mid-turn |
| `orphaned` | startup reconciliation found a running ephemeral-sandbox `llm`/`provider_cli` conversation with no live sandbox, or periodic reconciliation found an environment-backed runner turn whose per-minute heartbeat stopped for longer than the 5-minute grace window, or an `acp` turn still running 5 minutes past the agent's `timeout_minutes` |
| `error` | anything else, including a failed `turn_status` from an `acp` bridge and a trigger for an agent missing from `AGENT_RUNNER_ALLOWED_AGENT_IDS` |

**Shutdown.** On SIGTERM the process context, which every turn derives from, is cancelled. `Handle` checks for that before its other failure branches and records `failed` + `runner_shutdown` on a detached context (bounded to 5 s), publishes the terminal status so services/api advances the agent's queue, and only then tears the sandbox down. `main` waits up to 8 s for in-flight triggers (`Consumer.WaitForInFlight`) before exiting, inside the 10 s `docker stop` default. A turn that can't finish in that window stays `running` and is failed as `orphaned` once its heartbeat is stale.

While a trigger waits for the consumer semaphore or executes an `llm`/`provider_cli` turn, the consumer refreshes `agent_conversations.updated_at` immediately on read and then every minute until the handler returns, so an undispatched trigger or a live environment-backed turn on any replica stays inside the reconciliation grace window. Startup reconciliation leaves environment-backed rows to the periodic pass so an unread trigger can be heartbeated first; the periodic pass reaps rows whose heartbeat stopped for over 5 minutes. An `acp` turn has no heartbeat once it is dispatched, only an in-memory watchdog that dies with the process, so the periodic pass fails an `acp` row left `running` and untouched for the agent's `timeout_minutes` plus the same 5 minutes. Neither counts time spent waiting for a person: while a `permission_request` event of the turn has no `permission_resolved`, the watchdog and the periodic pass leave the turn alone, whether or not the bridge is connected at that moment. The bridge's ping names the conversations that wait (`waiting`), and agent-runner answers with `stop_turn` for one that is no longer running, so a stop sent while the bridge was away still arrives. A Git run reaching its 6-hour timeout fails its running or queued conversation atomically, removes a queued conversation's pending trigger, sends `agent.stop` for a live turn, and publishes both realtime and durable terminal status so the queue advances.

A `failed` or `stopped` non-chat conversation can be re-run with services/api's `POST /projects/:projectId/conversations/:conversationId/retry`, which replays the trigger stored on the conversation at dispatch time.

**Previous attempt.** The first prompt of a retry (`llm` and `provider_cli` agents) gets a "Previous Attempt" section, built from stored data with no model call: why the predecessor stopped, the change requests opened anywhere in the retry chain with their state at the time the retry starts, and the predecessor's last reply text (capped at 4000 characters) and tool names (no arguments or output). Only change requests opened through Paca's own tools are linked to a conversation, and the state depends on the provider's webhooks having arrived, so the agent is told to check before redoing anything. If reading the history fails, the retry runs without the section. `acp` agents do not get it yet.

---

## HTTP Surface

`internal/acpbridge.Server` (default `:8080`, `HTTP_ADDR`) — this is a much smaller surface than `services/ai-agent`'s REST API, because conversation status/events are read directly from Postgres by `services/api` rather than proxied through this service at all:

| Method | Path | Description |
|---|---|---|
| `GET` | `/agent-bridge/ws` | WebSocket endpoint `paca agent bridge` connects to for `acp`-type agent dispatch. Its `hello` frame carries the agent's bridge `token`, or a `ticket` from `POST /api/v1/agents/me/bridge-ticket`, which opens one connection |
| `GET` | `/agent-bridge/status/{agentId}` | Internal — is this agent's bridge daemon currently connected? Proxied by `services/api` |
| `POST` | `/agent-bridge/disconnect/{agentId}` | Internal — force-disconnect an agent's bridge daemon. Proxied by `services/api` |
| `GET` | `/llm/models` | Static provider/model catalog (`data/llm_models.json`), proxied by `services/api`'s `GetLLMModels` |

The three internal endpoints require `X-Internal-Token` matching `INTERNAL_API_KEY` — `services/api`'s `AI_AGENT_INTERNAL_KEY` must equal this value.

`/agent-bridge/ws` authenticates after the upgrade, with the `hello` frame (agent id plus bridge token). Because that handshake is unauthenticated until the frame arrives, it is bounded: at most `maxPendingHellos` (128) handshakes in flight per agent-runner process — excess upgrades get `503` before the socket is accepted — the `hello` frame may not exceed 1 KiB, and a peer that sends no `hello` within 10 s is closed. The 10 MiB bridge frame limit applies only after the token checks out. Anyone exempting this path from an edge/browser authentication layer inherits that bound and must not remove it.

---

## Environment Variables

| Variable | Required | Description |
|---|---|---|
| `VALKEY_URL` | ✅ | e.g. `redis://valkey:6379/0` |
| `DATABASE_URL` | ✅ | PostgreSQL connection string |
| `ENCRYPTION_KEY` | ✅ | 64-char hex; must equal `services/api`'s own `ENCRYPTION_KEY` |
| `AGENT_SERVER_IMAGE` | ✅ | Deliberately no hardcoded default — must be a digest- or tag-pinned reference to `services/agent-server/Dockerfile`, chosen deliberately |
| `INTERNAL_API_KEY` | ✅ | Shared secret for `services/api`'s calls into the internal HTTP endpoints above; must equal `services/api`'s `AI_AGENT_INTERNAL_KEY` |
| `AGENT_RUNNER_ALLOWED_AGENT_IDS` | ✅ | Comma-separated agent UUIDs, or `*` for every agent — see `config.Gate`'s doc comment. A conversation triggered for any other agent is marked `failed` |
| `PACA_API_URL` / `PACA_GATEWAY_URL` | | Internal URLs the Paca MCP server calls out to |
| `SANDBOX_NETWORK` | | `docker` backend, when agent-runner runs in a container: the Docker network sandboxes and environments join, apart from the one holding Postgres and Valkey. agent-runner must be on it too, and refuses to start otherwise. At startup it moves existing sandboxes off its other networks. Unset: they share agent-runner's network |
| `PORT_POOL_START` / `PORT_POOL_SIZE` | | Container port pool. Default: `10000` / `100` |
| `WORKER_CONCURRENCY` | | Trigger goroutines in flight at once. Default: `5` |
| `CHAT_SANDBOX_IDLE_TIMEOUT_MINUTES` | | Idle timeout before the reaper tears down a paused chat sandbox. Default: `3` |
| `AGENT_EVENTS_STREAM_MAXLEN` | | Approximate maximum length of the `paca:agent:events` Valkey stream, which is an event history (conversation history is served from the database; the API's question-notification consumer reads new entries from it). Valkey holds it in memory, so an uncapped stream eventually exhausts the instance. A consumer lagging by more than the cap can have unread entries trimmed. `0` disables trimming. Default: `100000` |
| `SANDBOX_POD_READY_TIMEOUT` | | Kubernetes only: positive Go duration for a sandbox Pod to obtain an IP, including node provisioning. Default: `5m`; `60s` restores the old wait. Covers conversation Jobs and static environments, separately from HTTP readiness; caller deadlines still apply. |
| `HTTP_ADDR` | | Address `internal/acpbridge.Server` listens on. Default: `:8080` |
| `LLM_MODELS_PATH` | | Path to the static model catalog. Default: `./data/llm_models.json` |
| `LOG_LEVEL` | | Default: `info` |
| `PACA_MCP_DEV_SOURCE_DIR` | | Dev-only: a host path to a local `apps/mcp` checkout. When set, every sandbox runs the built-in Paca MCP server from this mount instead of the image's globally npm-installed `@paca-ai/paca-mcp` — a local `apps/mcp` change is live on the next conversation with no npm publish or image rebuild. See `sandbox.Config.MCPDevSourceDir`'s doc comment for the sibling-container path-resolution gotcha (this is a *host* path, resolved by the Docker daemon, not a path inside this container). |
