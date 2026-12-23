# AI Agent Feature — Overview

Paca AI Agents are first-class project members, triggered by task assignment, comment @mentions, or direct chat. Agents participate in the project exactly like human members — they appear in member lists, can be assigned tasks, and exchange messages in comments and chats. Depending on `agent_type`, an agent's conversations either run in an isolated Docker container managed by Paca (`llm`, powered by [Goose](https://github.com/block/goose) over [ACP](https://agentclientprotocol.com/)) or on a coding CLI the user runs locally themselves (`acp`) — see [Execution Models](#execution-models).

## Table of Contents

- [Concepts](#concepts)
- [Architecture](#architecture)
- [Execution Models](#execution-models)
- [Trigger Model](#trigger-model)
- [Conversation Lifecycle](#conversation-lifecycle)
- [Repository Access & PR Creation](#repository-access--pr-creation)
- [Skill Templates](#skill-templates)
- [Customization](#customization)
- [Related Documents](#related-documents)

---

## Concepts

| Term | Meaning |
|---|---|
| **Agent** | A project-scoped AI entity with a role, execution config, skills, MCP servers, and a system prompt. |
| **Agent Member** | A `project_members` row with `member_type = 'agent'` and a reference to the `agents` table. Agents are treated identically to human members in all product surfaces. |
| **Agent Type** | `llm` (default) or `acp` — determines *where and how* an agent's conversations execute. See [Execution Models](#execution-models) below. Not to be confused with the pre-refactor "Agent Type" template concept (PO Assistant, Business Analyst, etc.); those are now [Skill Templates](#skill-templates). |
| **Skill Template** | A built-in, reusable skill (`developer`, `ba`, `manual-tester`, `po-assistant`) that any agent — `llm` or `acp` — can attach, instead of a full agent preset. See [Skill Templates](#skill-templates). |
| **Agent Conversation** | A single execution session for one trigger event. For `llm` agents, a Goose ACP session spawned in a dedicated Docker container; for `acp` agents, a turn dispatched to the user's own locally-run bridge. |
| **Conversation Event** | An atomic action/observation within a conversation (LLM message, bash command, file edit, etc.). Persisted to the database for history and real-time monitoring. |
| **Trigger** | An event that creates an agent conversation: task assignment, comment @mention, or direct chat message. Applies identically to both agent types — only how the resulting conversation executes differs. |

---

## Architecture

```
┌─────────────────────────────────────────────────────────────────────────────┐
│  apps/web                                                                   │
│  • Agent management UI (project settings)                                   │
│  • Real-time conversation monitoring (stop / continue / history)            │
│  • @mention autocomplete for agents in comments                             │
│  • Direct chat panel with agents                                            │
└─────────────────┬───────────────────────────────────────────────────────────┘
                  │ HTTP / Socket.IO
                  ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│  services/api  (Go + Gin)                                                   │
│  • Agent CRUD (domain: agent)                                               │
│  • Publishing agent-trigger events → Valkey Stream "paca:agent:triggers"   │
│  • REST endpoints for conversation history & control                        │
│  • Writing conversation summaries / replies back to tasks/comments          │
└──────────┬───────────────────────────────┬──────────────────────────────────┘
           │  Valkey Stream (triggers)      │  Valkey Stream (events back)
           ▼                                ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│  services/agent-runner  (Go)                                                │
│  • Stream consumer: reads "paca:agent:triggers"                             │
│  • Spawns one Goose sandbox container per conversation                      │
│  • Drives the conversation over ACP (initialize / session/new / prompt)     │
│  • Publishes conversation events → Valkey Stream "paca:agent:events"        │
│  • Pause/resume/stop/heartbeat via control messages, not REST endpoints     │
└──────────────────────────────────────────────────────────────────────────────┘
                  │
                  │  Docker socket (spawn / manage containers)
                  ▼
┌─────────────────────────────────────────────────────────────────────────────┐
│  Agent Docker Containers  (services/agent-server/Dockerfile)          │
│  • One container per active conversation                                    │
│  • Completely isolated from other containers                                │
│  • Repository cloning happens inside the container, via the agent's own     │
│    Paca MCP tool calls — not pre-cloned by agent-runner                     │
│  • Destroyed when conversation finishes / is stopped                        │
└─────────────────────────────────────────────────────────────────────────────┘
```

### Service Responsibilities

| Service | Responsibility |
|---|---|
| `services/api` | Owns agent configuration, triggers agent invocations, stores conversation summaries and replies, exposes control APIs. |
| `services/agent-runner` | Executes `llm`-type agent conversations via Goose/ACP, manages Docker container lifecycle, streams events back; brokers `acp`-type dispatch to `apps/acp-bridge`. See [agent-runner-service.md](agent-runner-service.md). |
| `services/realtime` | Delivers real-time conversation events to the web client via Socket.IO (same existing Valkey→Socket.IO fan-out). |
| Docker host | Provides container isolation. Agent containers cannot reach other Paca service containers on the internal network by default. |

---

## Execution Models

Every agent has an `agent_type` of `llm` (default) or `acp`, fixed at creation. The trigger model, comment/chat surfaces, and conversation history all work identically for both — only *where the conversation actually runs* differs:

| | `llm` | `acp` |
|---|---|---|
| Runs in | A Paca-managed Docker container (the architecture diagram above) | A coding CLI running as a real local process on the user's own machine |
| LLM credential | `llm_api_key`, stored encrypted, managed by Paca | The user's own local CLI auth (e.g. `claude setup-token`, `OPENAI_API_KEY`) — Paca never sees, stores, or requests this |
| MCP servers / skills / env vars | Configured on the agent in Paca, injected into the container at conversation start | Entirely the user's own local CLI configuration — Paca injects nothing |
| Git / VCS access | Short-lived scoped token from a repository plugin (see [Repository Access & PR Creation](#repository-access--pr-creation)) | Whatever `git`/`gh` credentials are already configured on the user's machine |
| Connection to Paca | N/A — the container is spawned and controlled by `services/agent-runner` directly | An authenticated WebSocket from the [`paca-acp-bridge`](../../apps/acp-bridge/README.md) daemon to `services/agent-runner`, using a per-agent bridge token generated in the Agents UI (`POST .../agents/:agentId/acp-bridge-token`) |

`acp` exists for users who already have a coding CLI configured the way they want (auth, MCP servers, skills, git access) and would rather point Paca at that setup than duplicate it in a sandboxed container. See [api-design.md](api-design.md) for the full field-level split between the two types, and the bridge's own README for its local setup and auth model.

---

## Trigger Model

### 1. Task Assignment

A task can have multiple assignees (stored in the `task_assignees` join table). When one of a task's assignees points to a `project_members` row with `member_type = 'agent'`, the API publishes an `agent.task.assigned` event to the Valkey Stream — one event per newly-added agent assignee — containing:

```json
{
  "trigger_type": "task_assigned",
  "agent_id": "<uuid>",
  "project_id": "<uuid>",
  "task_id": "<uuid>",
  "task_title": "...",
  "task_description": "...",
  "actor_member_id": "<uuid>"
}
```

The agent service picks this up, spins up a conversation, and instructs the agent to work on the task. When complete, the agent posts a summary comment on the task and optionally creates a PR.

### 2. Comment @mention

When a comment body contains `@<agent-handle>`, the API publishes an `agent.comment.mention` event:

```json
{
  "trigger_type": "comment_mention",
  "agent_id": "<uuid>",
  "project_id": "<uuid>",
  "task_id": "<uuid>",
  "comment_id": "<uuid>",
  "comment_body": "...",
  "actor_member_id": "<uuid>"
}
```

The agent responds directly in the comment thread.

#### Comments on assigned tasks (opt-in)

Being assigned to a task does not, by itself, make an agent see later comments on it: only the @mention above does. An agent can opt in with the per-agent setting `assigned_comment_trigger` (off by default). When it is on, a comment by a *person* on a task the agent is assigned to starts the same `comment_mention` conversation as an @mention would. `worker.AssignedCommentConsumer` does this off the request path: it reads `task.comment.added` from the activity stream through its own consumer group, like the other task listeners. These rules apply:

- Only comments by people count. Comments by agents, service accounts or automations never do, so an agent's own reply cannot retrigger it.
- A comment that @mentions anyone, a person or an agent, is addressed to them and does not count. A mentioned agent is started through the mention path only, never twice, and an assigned agent the comment does not mention is not started.
- `assigned_comment_window_minutes` (default 2, 0 for immediate) batches further comments on the same task: the first comment fixes when the conversation starts, later comments during the window are appended to its message, and the consumer starts one conversation carrying all of them once the window elapses (`agent_pending_comment_triggers`, one row per agent and task).
- A batch is re-checked when its window elapses: if the setting was turned off or the agent is no longer assigned to the task, the batch is dropped without a conversation.
- Every API replica runs the consumer, and none of them holds a lock: a batch is claimed atomically against the last comment the replica read, so it starts one conversation however many replicas see it, and a comment that arrives while a batch is being processed is never lost — the batch is left for the next pass.
- The conversation is authorized as the last person who commented, and queues behind the agent's `parallelism_limit` like any other trigger.

### 3. Direct Chat

A dedicated chat API allows users to send messages to an agent member. Internally this publishes an `agent.chat.message` event and opens (or resumes) a persistent conversation per agent per user.

```json
{
  "trigger_type": "chat_message",
  "agent_id": "<uuid>",
  "project_id": "<uuid>",
  "chat_session_id": "<uuid>",
  "message": "...",
  "actor_member_id": "<uuid>"
}
```

### Per-agent trigger policy

Each agent has an `allowed_trigger_types` policy (agent overview → Triggers) deciding which of the five trigger types above may start a conversation for it: `task_assigned`, `comment_mention`, `description_write`, `automation_message` and `chat_message`. Unset (`null`) allows every type, which is the default and what existing agents keep; a list is an allowlist, and an empty list disables every trigger.

- A disabled background trigger (`task_assigned`, `comment_mention`, `automation_message`) is a silent no-op: no conversation, pending trigger or activity row is created, and the caller continues as if the event had not happened.
- `assigned_comment_trigger` conversations are `comment_mention`, so disabling `comment_mention` disables them too.
- A disabled `chat_message` or `description_write` is an explicit error (`AGENT_TRIGGER_DISABLED`), because a person is waiting on the reply.
- The policy is enforced by the API before a conversation is created or dispatched, so it also prevents a trigger from occupying a parallelism slot.

---

## Conversation Lifecycle

This describes the `llm` execution path (see [Execution Models](#execution-models)). `acp` conversations skip container spawning entirely — the trigger is dispatched as a `start_turn` message to the user's already-running bridge, which runs the turn locally and streams events back over the bridge's WebSocket instead.

```
Trigger event published
        │
        ▼
agent-runner dequeues event
        │
        ▼
Resolve agent config (LLM, skills, MCP servers, system prompt)
        │
        ▼
Spawn a Goose sandbox container (services/agent-server/Dockerfile)
        │
        ▼
ACP handshake: initialize, then session/new with:
  - Working directory
  - MCP servers from agent config, plus the built-in Paca MCP server last
  - Conversation ID stored in DB
        │
        ▼
session/prompt with the turn's message:
  - System prompt + skills + trigger/project context + user message (cold start)
  - Just the new message (resumed chat turn — see Pause/Resume below)
  - Every session/update notification → publish to Valkey "paca:agent:events"
        │
        ├─── "pause" control message → turn interrupted, sandbox kept alive
        ├─── "heartbeat" control message → paused sandbox's idle deadline extended
        ├─── "stop" control message → turn interrupted (or paused sandbox found), container destroyed
        │
        ▼
Turn finishes (Goose reports a stop reason)
        │
        ▼
Persist summary + outputs
  - Post reply comment / chat message via API
  - Repository access and PR creation happen inside the container itself, via
    the agent's own Paca MCP tool calls — not orchestrated by agent-runner
        │
        ▼
Container destroyed (non-chat, or chat conversation fully stopped),
conversation state persisted to Postgres
```

Note there is no `resume` control message the way `services/ai-agent` had one — for `llm` agents a paused *non-chat* turn simply doesn't resume (each trigger is one turn), and a paused *chat* conversation resumes automatically on its next `chat_message` trigger, reusing the same sandbox rather than needing an explicit resume call. See [agent-runner-service.md](agent-runner-service.md#pause--resume--stop--heartbeat).

---

## Repository Access & PR Creation

This describes the `llm` execution path. `acp` agents don't use Paca's Git credentials for their local `git` — they use whatever `git`/`gh` credentials are already configured on the user's own machine, exactly as if the user were driving the CLI themselves; see the [Execution Models](#execution-models) table.

Agents read and write code without ever seeing VCS credentials. `agent-runner` never clones for them: the agent calls the Git tools of the built-in Paca MCP server (`apps/mcp`) inside its sandbox, and those tools go through `services/api`, which resolves the repository's Git provider plugin.

- **Reading and working:** `workspace_inspect` and `workspace_prepare` decide whether the repository is already in the working folder and fetch, check out and fast-forward the branch needed; `git_commit` and `git_push` publish work to a branch. Git itself authenticates through a credential helper that asks core for a short-lived, repository-scoped credential for that one command, so remotes never contain a token.
- **Pull requests and review:** `change_request_open`, `review_submit`, `comment_post`, `checks_get_logs` and the other `change_request_*` / `review_*` tools are neutral across platforms; the provider plugin turns them into the platform's API calls.
- **Starting agents from the platform:** a mention, label, review feedback or CI failure on a linked repository starts an agent run (see the workflow document).

This design means:
- Agents never store credentials.
- Credentials are not readable from container logs, files or the environment.
- Provider plugins remain the single source of truth for platform auth.

See [git-agent-workflow.md](git-agent-workflow.md) for the full protocol.

---

## Skill Templates

There is no longer a preset "agent type" that bundles an LLM, skills, and a system prompt together — every agent is configured individually (`llm` or `acp`, any LLM provider, any skills, any MCP servers). What used to be built-in agent types are now built-in **skill templates**: reusable skill content a user attaches to whichever agent they're configuring, listed via `GET /api/v1/agents/skill-templates` ([api-design.md](api-design.md#llm-models--skill-templates)).

| Slug | Name | Description |
|---|---|---|
| `developer` | Developer | Implements features, fixes bugs, writes tests, and creates pull requests. |
| `ba` | Business Analyst | Requirements analysis, gap analysis, process modelling, functional specifications. |
| `manual-tester` | Manual Tester | Test case design, test plans, defect report analysis, testing documentation. |
| `po-assistant` | Product Owner Assistant | Backlog grooming, acceptance criteria, prioritization, roadmap questions. |

Each template also carries a set of trigger keywords (e.g. `developer` triggers on "implement", "fix", "bug", "pr", ...) used to route `@mention`-less task assignments to the right skill context. Users can also write their own inline or GitHub-URL-sourced skills — templates are just a shortcut, not the only option.

---

## Customization

`llm` agents expose the customization axes below; none of them apply to `acp` agents, since the system prompt, git committer identity, MCP servers, and skills for `acp` all live in the user's own local CLI config rather than Paca (see [Execution Models](#execution-models)):

| Axis | Applies to | Description |
|---|---|---|
| **LLM Provider** | `llm` only | Any LiteLLM-supported provider: Anthropic, OpenAI, Azure, AWS Bedrock, Gemini, Groq, OpenRouter, local LLMs, etc. |
| **System Prompt** | `llm` only | Free-form Jinja2 template or plain text, optionally pre-filled from a skill template. |
| **Git Committer Identity** | `llm` only | Name/email used for `GIT_AUTHOR_*`/`GIT_COMMITTER_*` in the sandbox container. |
| **Skills** | `llm` only | AgentSkills-standard `SKILL.md` directories or inline text skills. Stored in the DB, mounted into the container at runtime. |
| **MCP Servers** | `llm` only | JSON MCP config following the standard `mcpServers` format. Evaluated inside the container at conversation start. |

---

## Related Documents

- [database-schema.md](database-schema.md) — Agent tables and modifications to `project_members`
- [api-design.md](api-design.md) — REST endpoints for agent management
- [agent-runner-service.md](agent-runner-service.md) — `services/agent-runner` implementation details
- [git-agent-workflow.md](git-agent-workflow.md) — How agents work with Git platforms: providers, credentials, triggers, tools, workspace
- [realtime-events.md](realtime-events.md) — Socket.IO events emitted during conversations
