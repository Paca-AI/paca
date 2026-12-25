# Paca MCP Server

Model Context Protocol (MCP) server for Paca — an open-source, AI-native project management platform.

Connect your AI assistant (Claude, Cursor, VS Code Copilot, etc.) to your Paca workspace and manage projects, tasks, sprints, and documents using natural language.

## Getting Started

### Prerequisites

- Node.js 20.19+, 22.13+ or 24+
- A running Paca instance (local or deployed)
- A Paca API key (generate one in your Paca user settings)

## Setup

No installation or build step required. Configure your AI agent client to use the MCP server directly via `npx`.

### Environment Variables

| Variable | Required | Default | Description |
|---|---|---|---|
| `PACA_API_KEY` | ✅ | — | API key for authentication (see below) |
| `PACA_API_URL` | ❌ | `http://localhost:8080` | URL of your Paca API instance |
| `PACA_AGENT_ID` | ❌ | — | Agent UUID — set to connect as a specific ACP agent instead of yourself (see Agent Mode below) |
| `PACA_PROJECT_ID` | ❌ | — | Project UUID to pin every tool call to a single project. Optional even when `PACA_AGENT_ID` is set — a global agent left unset here runs "unpinned" across every project it's invited into |

### Claude Desktop

Add the following to your Claude Desktop config file:

- **macOS**: `~/Library/Application Support/Claude/claude_desktop_config.json`
- **Windows**: `%APPDATA%\Claude\claude_desktop_config.json`

```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "your-api-key-here",
        "PACA_API_URL": "http://localhost:8080"
      }
    }
  }
}
```

Restart Claude Desktop after saving. Claude will automatically have access to all Paca tools.

### VS Code (GitHub Copilot)

Add to your VS Code `settings.json` or `.vscode/mcp.json`:

```json
{
  "mcp": {
    "servers": {
      "paca": {
        "command": "npx",
        "args": ["-y", "@paca-ai/paca-mcp"],
        "env": {
          "PACA_API_KEY": "your-api-key-here",
          "PACA_API_URL": "http://localhost:8080"
        }
      }
    }
  }
}
```

### Other MCP-Compatible Clients

Any MCP-compatible client can use the server with:

```json
{
  "name": "paca",
  "command": "npx",
  "args": ["-y", "@paca-ai/paca-mcp"],
  "env": {
    "PACA_API_KEY": "your-api-key-here",
    "PACA_API_URL": "http://localhost:8080"
  }
}
```

For a full setup walkthrough, see the [MCP Server Setup Guide](../../docs/guides/mcp-server-setup.md).

## Features

- **API Key Authentication**: Secure access using Paca API keys
- **Comprehensive Project Management**: Full project lifecycle with member and role management
- **Advanced Task Management**: Tasks with types, statuses, custom fields, and attachments
- **Sprint Management**: Complete sprint lifecycle management
- **Document Management**: Documents with folder hierarchy, version history, and file support
- **View Management**: Multiple view types (sprint, backlog, timeline) with task positioning
- **GitHub Integration**: Repository linking, PR management, and branch creation
- **Collaboration Tools**: Comments and activities for team collaboration
- **BlockNote Integration**: Automatic conversion between BlockNote JSON and Markdown
- **Plugin MCP Tools**: Plugins can contribute additional MCP tools, loaded automatically at startup

## Agent Mode vs. User Mode

The MCP server always lists every tool it knows about — it doesn't fetch or check permissions itself. Each tool *call* is authorized by the Paca API, which returns `403` for anything the caller isn't allowed to do; the MCP server turns that into a "Permission denied: ..." error for the calling agent rather than hiding the tool up front. So whether a call succeeds depends on the caller's actual role, not on which mode below you're running in — these modes only control *identity* (who a call is made as) and *scope* (which project a call may target).

| Mode | Trigger | API Key Source | Scope |
|---|---|---|---|
| **Agent Single-Project** | `PACA_AGENT_ID` + `PACA_PROJECT_ID` | That agent's own `PACA_API_KEY` | Every tool call is pinned to the specified project |
| **Agent Global** | `PACA_AGENT_ID` only (no `PACA_PROJECT_ID`) | That agent's own `PACA_API_KEY` | Each tool call may target any project the agent is invited into |
| **User Single-Project** | `PACA_PROJECT_ID` only (no `PACA_AGENT_ID`) | User's personal API key | Every tool call is pinned to the specified project |
| **User Global** | Neither set | User's personal API key | Each tool call may target any project you're a member of |

**Note**: Each ACP agent has its own `PACA_API_KEY`, generated per-agent — not a key shared across every agent in the deployment. Generate (or regenerate) it from the agent's setup page in the Paca UI; regenerating immediately invalidates whatever key was live before, since only one key is ever active per agent.

### Agent Mode

Set `PACA_AGENT_ID` to connect as a specific ACP agent instead of as yourself. Add `PACA_PROJECT_ID` too if you want every tool call pinned to one project (recommended for a project-scoped agent); leave it unset for a global agent, which can then work across any project it's been invited into.

1. **Authentication**: Uses that agent's own `PACA_API_KEY` — the key itself identifies the agent, so no separate impersonation header is needed or honored
2. **Project Validation**: With `PACA_PROJECT_ID` set, enforces that all tool calls use that project ID

**How to Get the Agent's API Key:**

Generate it from the agent's setup page in the Paca UI (Project → Agents → the agent → "Generate key" under the local bridge setup steps). The plaintext is shown once — copy it immediately, since only its SHA-256 hash is stored server-side. It's also available via the API directly: `POST /projects/:projectId/agents/:agentId/mcp-agent-key` for a project agent, or `POST /admin/agents/:agentId/mcp-agent-key` for a global agent.

**Configuration (single-project):**
```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "agent-mcp-key-from-above",
        "PACA_API_URL": "http://localhost:8080",
        "PACA_AGENT_ID": "your-agent-uuid-here",
        "PACA_PROJECT_ID": "your-project-uuid-here"
      }
    }
  }
}
```

**Configuration (global agent, unpinned across every invited project):**
```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "agent-mcp-key-from-above",
        "PACA_API_URL": "http://localhost:8080",
        "PACA_AGENT_ID": "your-agent-uuid-here"
      }
    }
  }
}
```

**User configuration** (optional single-project mode):
```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "your-api-key-here",
        "PACA_API_URL": "http://localhost:8080",
        "PACA_PROJECT_ID": "your-project-uuid-here"
      }
    }
  }
}
```

### User Mode (No Agent ID)

When `PACA_AGENT_ID` is not set:

1. **Authentication**: Uses user's personal API key (from Settings → API Keys)
2. **No Impersonation**: Acts as the authenticated user directly

**Configuration:**
```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "your-personal-api-key-here",
        "PACA_API_URL": "http://localhost:8080"
      }
    }
  }
}
```

**To add project scope:**
```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "your-personal-api-key-here",
        "PACA_API_URL": "http://localhost:8080",
        "PACA_PROJECT_ID": "your-project-uuid-here"
      }
    }
  }
}
```

**Note**: Without `PACA_PROJECT_ID`, project-scoped tool calls (like `list_tasks`, `create_task`) must pass a `projectId` argument explicitly — the tool is listed either way, but the call still needs a project to act on, and still needs a role attached to the caller in that project that allows the underlying action (e.g. `tasks:read`).

### Configuring Permissions

Permissions live entirely on the Paca API side, so configuring them is the same regardless of the MCP server:

**For Agents:**
1. **Add the agent to the project** with one or more roles (`add_project_member` / the Team page). A project agent holds only the roles attached inside its project; a global agent holds platform roles attached by an administrator.
2. **Check the roles' policies**: the attached roles must allow the actions the tools need (for example `tasks:write` for `create_task`).

**Important**: When using agent mode, `PACA_API_KEY` must be that agent's own key (see "How to Get the Agent's API Key" above) — the key itself is what identifies the agent to the server, so `PACA_AGENT_ID` alone is not a claim the server will trust from any other key.

**For Users:**
1. **Attach platform roles**: an administrator attaches one or more roles to the user (Administration, Users). A platform role applies across the workspace.
2. **Add to projects**: add the user to projects with one or more roles (`roleIds`).
3. **Check the policies**: roles are IAM policy documents (default deny, an explicit `Deny` wins). See [IAM authorization](../../docs/guides/iam-authorization.md) and [Roles and policies](../../docs/guides/roles-and-policies.md).

If a tool call fails with `403` / "Permission denied: ...", none of the caller's roles allows the action the underlying endpoint requires. Use `get_my_project_permissions` to list the actions you hold in a project, adjust the role, and retry; no MCP server restart is needed.

### Example Configuration

```json
{
  "mcpServers": {
    "paca": {
      "command": "npx",
      "args": ["-y", "@paca-ai/paca-mcp"],
      "env": {
        "PACA_API_KEY": "your-api-key-here",
        "PACA_API_URL": "http://localhost:8080",
        "PACA_AGENT_ID": "your-agent-uuid-here"
      }
    }
  }
}
```

## Available Tools

The available tools depend on the transport and installed plugins. The API enforces the caller's permissions.


> **Paged lists.** List tools (`list_projects`, `list_sprints`, `list_project_members`, `list_project_roles`, `list_task_links`, `list_task_attachments`, `list_task_activities`, `list_doc_activities`, `list_project_activities`, `list_docs`, `get_automation` without `automationId`, `list_tasks`, `search_tasks`) return one page per call and never read a list to the end on their own. When more results exist, the reply ends with a line giving a `cursor`; call the same tool again with that `cursor` (and optionally `pageSize`, 1-100) for the next page. `get_task` loads the first 20 items of each of its lists (subtasks, attachments, activities, links) and says how to read the rest.

### Automation conditions

**Rolling upgrades.** Finish upgrading all API replicas and refresh the web editor before saving the first grouped condition through the canvas or MCP. Each API replica also runs an automation worker. An older worker treats a group as a comparison with no field, so it skips that branch and can run a later branch or the `else` action. Existing single comparisons work throughout the rollout.

In `create_automation` or `update_automation`, set a condition node's `config.branches` in evaluation order. This example routes a task to the `review` edge when its title contains "Review" and it lacks the `blocked` tag.

```json
{
  "branches": [
    {
      "handle": "review",
      "tree": {
        "op": "and",
        "children": [
          { "field": "title", "operator": "contains", "value": "Review" },
          {
            "op": "not",
            "children": [{ "field": "tags", "operator": "contains", "value": "blocked" }]
          }
        ]
      }
    }
  ]
}
```

A tree can be a single comparison or a group. Use `and` or `or` with at least two children, or `not` with exactly one. A branch allows up to eight levels (root included) and 50 comparisons. Each comparison can set its own `target` and `match_mode` to test any or all of the tasks it resolves to. Two comparisons using `any` can match different tasks.

Groups evaluate left to right and stop as soon as the result is known. The first matching branch wins, with `else` as the fallback. Run history records one `matched_handle` for the condition node. In the canvas, use **Add group** on an existing comparison, select **AND** or **OR**, and use **NOT** to negate a comparison or a group.

### 📁 Project Management (8 tools)
- `list_projects` - List accessible projects (paged)
- `get_project` - Get details of a specific project
- `create_project` - Create a new project, optionally in a project group (`project_group_id`)
- `update_project` - Update an existing project
- `delete_project` - Delete a project
- `list_project_groups` - List the visible project groups, by name, with their project counts
- `move_project_to_group` - Move a project into a group, or remove it from its group (`project_group_id: null`)
- `list_project_activities` - List what changed across a project (newest first, one page per call), filtered by entity type, actor, origin, activity type, time or text

### Initiatives (3 tools)

- `list_initiatives` lists workspace initiatives. Filter by `statuses` (any of `proposed`, `active`, `paused`, `completed`, `canceled`) and owner user UUID (`ownerId`).
- `get_initiative` takes an `initiativeId` UUID and returns the outcome metric and a breakdown of visible work by project. A caller with access to one initiative can use its ID directly even without permission to list the workspace.
- `list_initiative_tasks` takes an `initiativeId` and lists visible direct links with task keys, project IDs and subtree progress. Linked subtrees may overlap. Use the initiative's own `work` for deduplicated counts.

Both lists return JSON with `items` and `nextCursor`. Pass a non-null `nextCursor` as `cursor` with the same filters to continue. The default `pageSize` is 50 (range 1–100).

Report the outcome separately from task completion. A `metric.progress` of 1.2 means 120% of the change toward the target, and `null` means unknown. When `work.partial` is true, the counts cover only visible leaf tasks. Zero visible tasks can mean all linked work is hidden.

These reads require platform-level `initiatives:read` grants. Project roles alone do not grant access.

### ✅ Task Management (6 tools)
- `list_tasks` - List all tasks in a project
- `get_task` - Get details of a specific task
- `get_task_by_number` - Get a task by its number
- `create_task` - Create a new task
- `update_task` - Update an existing task
- `delete_task` - Delete a task

### 🏃 Sprint Management (6 tools)
- `list_sprints` - List the sprints in a project (paged)
- `get_sprint` - Get details of a specific sprint
- `create_sprint` - Create a new sprint
- `update_sprint` - Update an existing sprint
- `delete_sprint` - Delete a sprint
- `complete_sprint` - Mark a sprint as completed

### 📄 Document Management (12 tools)
- `list_docs` - List one folder of the docs tree (paged), or with `viewId` the notes of a note view with their `docId`
- `read_doc` - Read a document as Markdown by path or `docId` (whole, outline, one section or a line range)
- `grep_docs` - Find lines across documents, literal or regex, with context
- `edit_doc` - Replace an exact string in a document, rewriting only the blocks it touches
- `write_doc` - Create or update a document by path, or with `viewId` the one document of a note view
- `delete_doc` - Delete a document or folder by path, or a document (such as a note) by `docId`
- `move_doc` - Move or rename a document or folder
- `pull_docs` / `push_docs` - Mirror a project's documents to Markdown files and push file changes back; `push_docs` uploads the local images a file shows, `pull_docs` with `images: true` downloads a document's images next to its file
- `upload_doc_file` - Upload a local file (an image) to a document; returns its `docfile://` URI and a Markdown line that shows it
- `read_doc_file` - Return an image of a document (PNG, JPEG, GIF, WebP up to 5 MB) as a viewable image
- `delete_doc_file` - Delete a file of a document

A note view holds one document (a note) instead of a folder of them: it is not part of the docs tree, so no path reaches it. A second document in the same view is refused (`DOC_NOTE_VIEW_TAKEN`).

### 🤖 Agents and Configuration Bundles (4 tools)
- `list_agents` - List the agents visible in a project (paged); returns the agent IDs `export_config_bundle` expects
- `export_config_bundle` - Export agents and/or Automations as a `paca.config/v1` JSON bundle; configuration only, never secrets, API keys, webhook tokens or `call_api` headers/body. Selected agents include dependent Automations, and selected Automations pull in referenced Agents
- `preview_config_bundle` - Validate a bundle and report schema, handle conflict, model availability, environment, parallelism and Automation graph errors, warnings for MCP servers, custom LLM endpoints, missing LLM keys, `call_api` outbound requests and inactive Automation nodes, and required secrets without writing. Role assignability is checked at apply: an invalid or unassignable role can pass preview and is refused there. `roleIds` is required only when the bundle contains agents
- `apply_config_bundle` - Import a bundle in one transaction as new agents and inactive Automations; `roleIds` is required for agents and must be assignable by the caller (bundle roles are never mapped), `handleOverrides` resolves agent handle conflicts and `defaultEnvironmentId` is required for `provider_cli` agents

### 👥 Project Members (5 tools)
- `list_project_members` - List the members of a project (paged)
- `add_project_member` - Add a member to a project
- `get_my_project_permissions` - List the IAM actions (e.g. `tasks:write`) the caller may perform in a project
- `update_project_member_role` - Replace the set of roles (`roleIds`) a member holds in the project
- `remove_project_member` - Remove a member from a project

### 🎭 Project Roles (4 tools)
- `list_project_roles` - List the roles available in a project (its own roles plus attachable workspace roles)
- `create_project_role` - Create a project role from an IAM `policy` document (`name`, `description`, `policy`)
- `update_project_role` - Update a project role's name, description or policy
- `delete_project_role` - Delete a project role (it is detached from its holders)

### 🏷️ Task Types (5 tools)
- `list_task_types` - List all task types in a project
- `create_task_type` - Create a new task type
- `update_task_type` - Update an existing task type
- `delete_task_type` - Delete a task type
- `set_default_task_type` - Set a task type as default

### 📊 Task Statuses (4 tools)
- `list_task_statuses` - List all task statuses in a project
- `create_task_status` - Create a new task status
- `update_task_status` - Update an existing task status
- `delete_task_status` - Delete a task status

### 🎯 Views (9 tools)
- `list_views` - List all views in a project
- `create_view` - Create a new view (sprint/backlog/timeline; `table`, `board`, `gantt`, `calendar`, `note` or `plugin`)
- `reorder_views` - Reorder views in a project
- `get_view` - Get details of a specific view
- `update_view` - Update an existing view
- `delete_view` - Delete a view
- `list_task_positions` - List task positions in a view
- `bulk_move_tasks` - Set several tasks' positions within a view
- `move_task` - Set a task's position within a view

### 🔧 Custom Fields (5 tools)
- `list_custom_fields` - List all custom field definitions
- `create_custom_field` - Create a new custom field definition
- `get_custom_field` - Get details of a custom field
- `update_custom_field` - Update a custom field definition
- `delete_custom_field` - Delete a custom field definition

### 📎 Attachments (3 tools)
- `list_task_attachments` - List all attachments for a task
- `get_attachment_download_url` - Get a download URL for an attachment
- `delete_task_attachment` - Delete an attachment

### Project Files (9 tools)
- `list_files` - List a project's Files root. To open a folder, pass its `id` as `parentId`. For more results, pass the returned `nextOffset` as `offset` with the same project, folder, and page size. A `null` value ends the listing.
- `get_file_download_url` - Get a short-lived URL for an item of kind `file`. Pass its `id` as `fileId`. The response includes the expiration, name, MIME type, and size.
- `list_trashed_files` - List trashed files and folders. Paged like `list_files`: pass `nextOffset` as `offset` until it is `null`. Use an item's `id` with `restore_file`.
- `create_file_folder` - Create a folder at the Files root, or under `parentId`.
- `update_file` - Rename (`name`) and/or move (`parentId`, or `null` for the root) a file or folder. Provide at least one. Documents and Documentation folders cannot be moved here; use `move_doc`.
- `trash_file` - Delete a file or folder. Folders and ordinary files go to the trash and can be undone with `restore_file`. Files used by a task, document or annotation (`source` is `task_attachment`, `doc` or `annotation`) are deleted permanently and cannot be restored, so check `source` with `list_files` first.
- `restore_file` - Restore a trashed file or folder using an `id` from `list_trashed_files`.
- `start_file_upload` - Reserve a file at the Files root or under `parentId` (`name`, `contentType`, `size` in bytes). Returns `file_id` and a presigned `upload_url` that expires after 1 hour; PUT the raw bytes to it yourself with the same `Content-Type`. From 5 MiB the response has `is_multipart` and `multipart.parts` (one URL per 5 MiB part, last part takes the rest). The URL is a credential; do not share it.
- `complete_file_upload` - Finish the upload with `fileId`. For multipart also pass `uploadId` (`multipart.upload_id`) and `parts` (`partNumber` plus the `ETag` response header of each PUT).

### 📁 Document Folders (4 tools)
- `list_doc_folders` - List all folders in a project
- `create_doc_folder` - Create a new document folder
- `update_doc_folder` - Update a document folder
- `delete_doc_folder` - Delete a document folder

### 📸 Document Snapshots (2 tools)
- `list_doc_snapshots` - List all snapshots of a document
- `get_doc_snapshot` - Get a specific document snapshot

### 🔗 Git (27 tools)
- `list_repositories` - List the repositories linked to a project
- `clone_repository` - Clone a linked repository into the workspace
- `push_branch` - Push a branch of a linked repository
- `workspace_inspect` - Survey the working directory and the checkouts in it
- `workspace_prepare` - Prepare (reuse or clone, fetch, branch) a checkout
- `git_commit` - Commit changes in a checkout
- `git_push` - Push a branch of a linked repository
- `change_request_get_context` - Pull/merge request with files, review threads and CI in one call
- `change_request_get_diff` - Unified diff, whole or per file
- `review_list_threads` - Review threads with comments and resolved state
- `review_list` - Submitted reviews with author, state, body and commit SHA
- `issue_list` / `issue_get` / `comment_list` - List issues, read an issue, and read comments on an issue or pull request
- `checks_get` / `checks_get_logs` - CI results and the tail of a failing log
- `repo_get_file` / `repo_search_code` - Read a file or search code without a clone
- `change_request_open` / `change_request_update` - Open or edit a pull/merge request
- `comment_post` / `review_reply_thread` / `review_resolve_thread` - Comment and work threads
- `review_submit` - Review with a verdict and inline comments
- `labels_add` / `reviewers_request` / `assignees_set` - Metadata
- `checks_rerun` - Re-run failed CI (capped)
- `change_request_merge` - Merge (needs `git:merge` and the expected head SHA)


### 💬 Task Activities (4 tools)
- `list_task_activities` - List activities for a task (newest first, one page per call)
- `add_task_comment` - Add a comment to a task
- `update_task_comment` - Update a task comment
- `delete_task_comment` - Delete a task comment

### 🔀 Task GitHub (5 tools)
- `list_task_prs` - List pull requests linked to a task
- `link_pr_to_task` - Link a pull request to a task
- `unlink_pr_from_task` - Unlink a pull request
- `create_branch_for_task` - Create a branch for a task
- `list_task_branches` - List branches for a task

For a complete list of all tools with detailed descriptions, see [ALL_TOOLS.md](./ALL_TOOLS.md).

### 🔌 Plugin Tools

Installed Paca plugins can contribute additional MCP tools. When the server starts it fetches `GET /api/v1/plugins`, and for each enabled plugin that declares an `mcp.remoteEntryUrl` in its manifest, dynamically loads the plugin's tool module and merges its tools into the list above.

Plugin tools appear alongside core tools — there is no distinction from the AI client's perspective.

To add MCP tools to your own plugin, see the [MCP Plugin System](../../docs/plugins/mcp-plugin-system.md) docs and the [`@paca-ai/plugin-sdk-mcp`](../../plugin-sdk-mcp/README.md) SDK.

## Remote mode (experimental)

> **Experimental.** `paca serve-http` only runs when you start it, but the
> Docker installer (`install.sh`, `upgrade.sh`) starts it for you by default;
> `PACA_REMOTE_MCP=no` turns that off. Its interface may still change
> ([#906](https://github.com/Paca-AI/paca/issues/906)).

`paca serve-http` serves the same tools over MCP Streamable HTTP at `/mcp`,
for clients that cannot launch a local process. There is no shared instance
key: each caller sends their own Paca API key as
`Authorization: Bearer <key>`, and every API call runs as that caller, so
the API's permission checks apply unchanged.

- Tools that work on the server's own disk or a local git workspace
  (`pull_docs`, `push_docs`, `upload_doc_file`, `upload_task_attachment`,
  `clone_repository`, `push_branch`, `git_*`, `workspace_*`) are hidden and
  refused.
- Repository and Git provider tools are not available in this mode yet:
  they appear only when a Git provider is installed for a conversation,
  which a remote session does not have.
- Plugin tools are not loaded at all: plugin code runs inside the server
  process, so no plugin tool (or plugin context on core tools) is served
  remotely until plugins can declare themselves safe for it.
- A missing or rejected key gets `401` with `WWW-Authenticate`. Only user
  API keys are supported for now: an agent or service-account key gets
  `403`. A query
  string gets `400` and is never read, so a key cannot leak into logs that
  way.
- A session is bound to the key that opened it: its ID used with another
  key gets `404`.
- `GET /mcp/healthz` answers `200` without credentials.
- `SIGINT` or `SIGTERM` ends every session and stops the server.

| Variable | Default | Description |
|---|---|---|
| `PACA_MCP_HTTP_PORT` | `3100` | Port to listen on |
| `PACA_MCP_HTTP_HOST` | `127.0.0.1` | Address to listen on |
| `PACA_MCP_PUBLIC_URL` | — | URL clients reach the server at. Its origin is the only browser `Origin` accepted; unset, every request with an `Origin` gets `403` |
| `PACA_MCP_RESOURCE_METADATA_URL` | — | With the API's `OAUTH_ENABLED=true`, set this to `<PUBLIC_URL>/.well-known/oauth-protected-resource/mcp`. A `401` then carries it as `resource_metadata` in `WWW-Authenticate`, so OAuth clients can find the authorization server |
| `PACA_MCP_SESSION_IDLE_SECONDS` | `1800` | A session with no request or open stream for this long is closed |
| `PACA_MCP_MAX_SESSIONS_PER_KEY` | `10` | Sessions one key may hold open; past it, `429` |
| `PACA_API_URL`, `PACA_GATEWAY_URL` | as above | Where the Paca API and plugin bundles are |

Before a credential is accepted, at most 32 `initialize` requests are handled at once, 8 from one client address; past that the answer is `429`.

`PACA_API_KEY` is not read in this mode.

To run it behind the Paca gateway with Docker Compose, see [Remote MCP for Claude connectors](../../docs/deployment/README.md#remote-mcp-for-claude-connectors). The image is built from [`Dockerfile`](./Dockerfile) and runs `serve-http` by default.

## Command line

The same package is a command line for people and scripts. `paca --help` lists
the commands and `paca <command> --help` explains one.

```bash
npm install -g @paca-ai/paca-mcp
paca auth login --url https://paca.example.com
```

Without arguments `paca` prints its help in a terminal and is the MCP server
when a program starts it; `paca mcp` starts the server explicitly.

### Sign-in

`paca auth login` asks for an API key, checks it and saves it in
`~/.config/paca/config.json` (under `$XDG_CONFIG_HOME` if that is set;
`%APPDATA%\paca\config.json` on Windows), readable only by you. You can be
signed in to several servers: `paca auth switch <url>` changes the current one,
`--url <url>` picks one for a single command.

In scripts and CI set `PACA_API_URL` and `PACA_API_KEY` instead. The two go
together: a key from the environment is only ever sent to `PACA_API_URL`, and a
saved key only to the server it was saved for. The MCP server itself never
reads the saved sign-in.

### Projects

```bash
paca project list
paca project view WEB
paca project use WEB    # the default for commands without -p
```

A project is named by its task prefix, its name or its ID. `-p` wins over
`PACA_PROJECT_ID`, which wins over the saved default.

### Tasks

```bash
paca task list -p WEB --status "In progress" --assignee @me
paca task list --state all --tag api --json
paca task view WEB-123 --comments
paca task view 123 -p WEB --web
paca task create -p WEB -t "Fix the login" --body-file notes.md --assignee @me --tag api
paca task update WEB-123 --status Done --add-tag released --due none
paca task comment WEB-123 --body "Deployed to staging"
```

`task list` shows open tasks: those whose status is not in the "done" category,
and those without a status. `--state closed` and `--state all` change that.
Statuses, types, sprints and members are given by name or ID; `paca status
list`, `type list`, `sprint list` and `member list` show what a project has.
`@me` is the person the API key belongs to.

`create`, `update` and `comment` print the task's address. Descriptions and
comments are Markdown. A Markdown text cannot carry the mentions, images and
other embeds a description may have, so `task update --body` refuses to replace
one that has any unless you pass `--force`. Assigning a task to an agent may
start it working, and the command says so.

### Everything else: `paca api`

```bash
paca api /projects
paca api /projects/<id>/tasks -f title="Fix the login"
paca api /projects/<id>/views -X POST --input view.json
```

`paca api` sends one request with your sign-in and prints the answer as it
comes. `/projects` is short for `/api/v1/projects`. `-f` fields are strings;
send other types as JSON with `--input <file>`, or `-` for stdin.

### Output and exit codes

Data goes to stdout and everything else to stderr. Lists are tables in a
terminal and tab-separated lines without a header in a pipe. `--json` prints
what the API returns plus a few fields such as `url` and `status_name`; a list is an array. Lists
stop at 30 entries and say so; `--limit <n>` and `--all` change that.

| Code | Meaning |
|---|---|
| 0 | Done |
| 1 | Error, including wrong usage |
| 2 | Conflict with someone else's change |
| 3 | The server could not be reached |
| 4 | Not signed in, or the server refused the key |

## Command line: `pull` and `push`

The package also runs two commands for working with documents as files. They
read the same environment as the server: `PACA_API_KEY`, `PACA_API_URL` and
`PACA_PROJECT_ID` (or `--project <project>`: a task prefix, a name or an ID).
Without `PACA_API_KEY` they use the sign-in saved by `paca auth login` and its
default project. `PACA_CLIENT` sets the client label sent with writes (default
`paca-cli`). They do not follow redirects, so `PACA_API_URL` must be the
server's own address. They need a Paca server with the document change feed and
by-path routes; an older server answers "this Paca server is too old for
pull/push".

```bash
npx @paca-ai/paca-mcp pull [--project <project>] [--dir .paca/docs] [--force] [--images]
npx @paca-ai/paca-mcp push <file> [--path "Folder/Title"] [--project <project>] [--note "…"] [--task PACA-88] [--lock] [--force] [--dry-run] [--prune-images]
```

The server also has a `pull_docs` tool (`projectId`, optional `dir`, optional
`force`, optional `images`) that runs the same `pull`, so an agent asked to "pull docs" needs no
shell. It writes into `dir` (default `.paca/docs`) relative to the server's
working directory and returns the command's output; prefer a temporary `dir` outside the repository, and git-ignore the folder if it is inside one; a conflict is reported but
is not a tool error. A matching `push_docs` tool (`projectId`, `file`, optional
`path`, `note`, `task`, `lock`, `force`, `dryRun`, `pruneImages`) runs `push`; a conflict tells
the caller to run `pull_docs` and push again.

Both tools only read and write inside the server's working directory, the system
temp folder and any folder listed in `PACA_MCP_FILE_ROOTS` (path-delimiter
separated); anything else is refused. `pull_docs` puts a `.gitignore` of `*` in
the mirror folder so it is never committed.

`upload_doc_file` and `upload_task_attachment` read only from the same folders.

### `pull`: mirror documents to Markdown files

`pull` writes every document you can read to `<dir>/<folder path>/<title>.md`.
The first run downloads everything; later runs ask the server what changed
since the last one, so an up-to-date pull is one request. Edited documents are
fetched again, moved or renamed ones (including folder renames) are moved
without downloading them, and deleted ones are removed. When you lose access
to a document, its file is removed on the next pull.

- File names come from titles and folder names. Characters that are not safe
  in file names become `_`, and two documents that would get the same name
  (compared without case and Unicode normalization) are told apart by
  `~<first 8 characters of the id>`. Names Windows reserves (`CON`, `NUL`, …)
  get a `_` prefix. Nothing is written outside `--dir`, and files in `--dir`
  that `pull` did not write are never overwritten; a folder whose path is such
  a file gets `~<first 8 characters of the folder id>`. Sibling folders whose
  names are the same when compared that way get one directory each: a folder
  keeps the directory it had at the last pull, and a new clash gives the
  suffix to the newcomer (lowest id first when neither had one). A folder
  keeps its suffix after the clash ends, so its files do not move back.
- `pull` refuses to run (exit 1) when the mirror folder contains a symlink, so
  it never writes, moves or deletes through one.
- If a pull fails part way, files it moved are put back where they were
  (an unedited one may already hold the newer server copy) and files it
  created are removed; a file left mid-move by an interrupted pull is put back
  by the next one. Before any file is moved into place or written, the state
  records every document's new file name (and reserves the names of new
  files), so a pull stopped part way (Ctrl-C, out of memory) leaves a state
  that matches the files, and the next pull finishes the job without
  duplicates, and it records what it is about to write so a file it wrote is
  not reported as edited locally later. A file written at a reserved name
  (a new document's) is overwritten by the next pull, even if you edited it
  in between.
- One pull at a time per mirror: a pull holds `<dir>/.paca-pull.lock`, and a
  second one exits 1. A lock left by a process that is no longer running is
  taken over.
- A mirror file you edited is never overwritten. If its document did not
  change in Paca, `pull` reports it (`modified locally <file>`) and leaves it
  for `push`. If the document changed too, `pull` merges the two (see
  "Editing documents as files"). `--force` replaces an edited file with the
  Paca version only where `pull` would otherwise keep, merge or mark it (its
  document changed in Paca, or the file still has the conflict markers of an
  earlier merge); a file whose document did not change is left alone. When a document is deleted (or you lose access) while its file
  was edited, the file is kept and every pull reports it and exits 2 until you
  delete the file or run `pull --force`, which removes it. If the document
  comes back (restored in Paca), the kept file is its file again: it moves
  with the document like any edited file and is reported as edited locally,
  never overwritten without `--force`.
- State: `<dir>/.paca-sync.json` (cursor, folders and their directories, and
  per document its file, content hash and file hash) and
  `<dir>/.paca-base/<id>.md` (what the server had at the last pull). During a
  pull the state file is written up to twice: once with the new file names
  (keeping the old cursor and content hashes), and once at the end with the
  new cursor and content hashes, after every file and base copy was written.
  The state never claims content pull did not write; base copies are
  written as each document is.
- Removing a mirrored file does not revoke copies already made of it: anything
  that read the mirror before keeps what it read.

### Editing documents as files

A file `pull` wrote can be edited and pushed back: `push <file>` on a file in a
mirror folder edits the document it was pulled from instead of writing a
repository file.

```bash
npx @paca-ai/paca-mcp pull
$EDITOR .paca/docs/Plans/Roadmap.md
npx @paca-ai/paca-mcp push .paca/docs/Plans/Roadmap.md --note "move the launch to May"
```

- Only the blocks your edit reaches are rewritten. Every other block is sent
  back exactly as Paca stores it, with formatting Markdown cannot show
  (colours, alignment, mentions, underline, table cell colours and widths)
  intact. A block with such formatting can be edited in place; an edit that
  would move or rebuild it is refused with the line it is on, and nothing is
  sent. Make that change in smaller steps, or in the web editor.
- The push sends `If-Match` with the version you pulled. If the document
  changed in Paca since, the push stops (exit 2) with who changed it and when:
  run `pull`, which merges, then push again. Most such conflicts are seen
  before the write, from the document Paca returns, which carries no note;
  only when the change lands between that read and the write does Paca's
  refusal also give the writer's note, client and task.
- Refused before anything is sent (exit 1): a file `pull` did not write (`not
  a pulled document`), including another file whose name only differs by case
  or Unicode form. Any file under a folder that holds `.paca-sync.json` is
  taken for a mirror file, so a repository file there (after `pull --dir .`,
  say) is refused rather than pushed as a repository file: keep the mirror in
  a folder of its own (`pull --dir .paca/docs`), or move the file out of it; a managed copy (`this document is a copy of <path> in
  <repository>; edit that file and push it`); a document that was deleted; an empty file (a document is deleted
  in Paca, not by emptying its file); a file with conflict markers
  that its pulled version does not have: `<<<<<<<`, `|||||||` or `>>>>>>>`
  lines outside fenced code, and the lines `pull`'s merge writes
  (`<<<<<<< local`, `||||||| base`, `>>>>>>> Paca …`) anywhere, fenced code
  included); `--path`, `--lock` and `--force`. An unchanged file prints
  `unchanged`.
- A file an interrupted pull left unfinished is refused before anything is
  read (exit 2, `run pull first`): a document it had not finished recording,
  a file it left in the middle of a merge, or a file it wrote (or was about
  to write) Paca's version into before it stopped. Only `pull` can tell that
  text from your edits; push never guesses. Pull, then push.
- An edited file whose base copy (`.paca-base/<id>.md`) is gone or is not
  what the last pull or push wrote is refused (exit 2): the version it was
  edited from is not known. Save your edits elsewhere, then delete the file
  and pull, or run `pull --force`. A file that already says what Paca holds
  is recorded again, which writes the base copy back.
- Whether the document changed in Paca is asked of Paca on every push, never
  taken from what an earlier pull saw.
- `--dry-run` prints how many blocks would change and sends nothing. The
  count is the same the push prints: blocks edited or replaced, plus blocks
  added or removed, plus blocks moved (one each), so one edited paragraph is
  `1 block changed`.
- A push holds the mirror's lock (`.paca-pull.lock`), so a push and a pull of
  the same mirror never run at once.

**How the file is read.** The file is compared with Paca's Markdown line by
line, and these differences are not edits:

- a byte order mark, CRLF line ends, and the newlines at the end of the file;
- outside fenced code, spaces and tabs at the end of a line (other white
  space, such as a non-breaking space, is text);
- a run of blank lines outside fenced code (read as one blank line);
- outside fenced code, a `-` or `+` bullet (read as `*`), but not on a
  thematic break line (`- - -` is a divider, not a bullet);
- outside fenced code, blank lines between two list items (so `* three`
  added straight under `* two` is one new item, checklist items included);
- outside fenced code, how a list item is indented, as long as it nests the
  same: a nested item written with a tab or four spaces is read as Paca
  writes it (two spaces under `* `, three under `1. `), and one space under
  `* ` is a sibling, read as such. Where a line that is not an item would
  belong somewhere else under the item's own indent than under Paca's (text
  or code inside an item, or a line that continues an item without its
  indent), that list's indents are read as written;
- outside fenced code, the number of a numbered item after the first in its
  list: Markdown numbers a list from its first item, so `1.` on every item
  reads as Paca's `1.`, `2.`, `3.` (the first item's number is the list's
  start, and counts);
- outside fenced code, the padding of table cells, and a table's delimiter
  row (its second row, `| --- | :-: |`) apart from its alignment, for a row
  indented three spaces at most (four make it code).

A `-` or `+` bullet, an indent and a number are read this way only on a line
that starts a list item: not on a line that continues a paragraph, such as
`10. ten` straight after text (only a bullet or `1.` can start a list
there).

Inside fenced code only line ends are read loosely: trailing spaces there are
part of the code. These differences are read as no edit although they are
one; Paca's own Markdown never has them, so they only matter in a file
written by hand:

- a run of blank lines inside indented code (code indented four spaces, not
  fenced) is read as one blank line, like any other run; Paca writes code
  fenced, so a file with indented code is refused at that line anyway;
- a line that starts with `|` is read as a table row even outside a table, so
  `| a` and `| a |` on a line of text read the same, and changing one into
  the other is not sent;
- blank lines at the end of a fenced code block that is never closed are
  dropped, like the blank lines at the end of any file.

A refusal says what to write: for example that Paca writes a blank line
before a line, or that Paca keeps a paragraph on one line (join the line
with the one after it).

Anything else must be written as Paca writes it, or the push is refused with
the line and what Paca would save there (for example `__bold__` where Paca
writes `**bold**`). After a push that differed only by these rules (or an
`unchanged` one), the file is rewritten to Paca's Markdown and the push prints
`normalised <file>`, so the next `pull` finds nothing to do.

**Merging on pull.** When a file was edited here and its document changed in
Paca, `pull` runs `git merge-file --diff3` with the version you pulled as the
base (`.paca-base/<id>.md`, or the snapshot of that version when the base copy
is gone):

- A file that already says what Paca holds, but for the rules above (a push
  that stopped after its write, say), takes Paca's version; nothing is
  reported for it.
- A clean merge writes the merged file (`merged <file>`), and `push` then
  sends your part.
- A conflict writes the file with markers (`<<<<<<< local`, `||||||| base`,
  `=======`, `>>>>>>> Paca (<writer>, <time>)`), lists the file as conflicted
  and exits 2. Every line you wrote is in the file. Resolve the marked lines,
  then push; push refuses the file while the markers are there, and every
  pull reports it as conflicted (exit 2) and never merges it again until they
  are gone. `pull --force` replaces it with Paca's version, discarding your
  edits in it; deleting the file and pulling does the same for that file
  alone.
- The file is kept as it is (exit 2, `kept <file>: edited locally …`), with
  what to do next. Two kinds, never mixed:
  - The version it was edited from is known, but the merge cannot run now:
    `git` is not installed or fails (pull again once it works), or the file
    is a managed copy (edit it in its repository; `pull --force` replaces
    it). If the document goes back to the version you pulled, the file is
    simply edited locally again and `push` sends it.
  - The version it was edited from is not known: neither the base copy nor a
    snapshot of the pulled version is left (the server keeps one snapshot
    per 3 minutes of edits), or an interrupted pull may have written into the
    file before you edited it (a stopped merge included; see below). Paca's version is written next to the file
    as `<file>.remote.md` and follows Paca on later pulls. A file at that
    name that pull did not write (one of yours, or a copy you edited) is
    left alone, and the message then says so instead of pointing at it. Nothing settles this file but you: every pull keeps it,
    even when the document goes back to an earlier version, and `push`
    refuses it (exit 2), naming the `.remote.md` copy once a pull has
    written it. Compare the two and
    save your edits elsewhere, then delete the file and pull, or run
    `pull --force`; either replaces the file with Paca's version, and the
    `.remote.md` copy is then removed (unless you edited it).

  Instead of `pull --force`, which replaces every such file, you can delete
  one file and pull: that file alone is written again from Paca.
- A document that was moved or renamed while you edited its file moves first,
  then merges under its new name.
- A merge is journalled: Paca's version is written as
  `.paca-base/<id>.next.md` and recorded in the state, with the hashes of
  your file before the merge and of the merged file, before the merged file
  is written; then it becomes the base copy. A pull that stops anywhere is
  settled by the next one from what is on disk, in this order:
  - `.next.md` is gone and the base copy is Paca's version: the merge had
    finished; its record is completed;
  - `.next.md` is there and the file is as it was before the merge: the
    merge starts over;
  - the file is the merged file, or still has the merge's conflict markers:
    the merge had written it; it is completed (and reported as conflicted
    while markers are left);
  - anything else (you changed the file after the merge wrote it and
    before the next pull, or `.next.md` or the base copy was deleted or
    changed): which version the file was edited from cannot be told, so the
    file is kept with its base unknown, as above (Paca's version next to it
    as `<file>.remote.md`; delete the file and pull, or `pull --force`).

  A file is never merged twice, and markers never nest.

  The same holds for a pull that stops or fails after writing a file it was
  not merging: the next pull knows that file may hold Paca's newer text. If
  you edited the file in between, it is kept with its base unknown, even if
  the document has gone back to the version you pulled, so a push can never
  send a change that was taken back in Paca.

**Limits.** Formatting Markdown cannot show must never move to another block,
so these edits are refused, or can be, even when the text would be right
(make them in smaller steps or in the web editor):

- Moving blocks, when the document holds any block with formatting Markdown
  cannot show: a reorder anywhere in it is refused, not only next to the
  formatted block. That includes moving a section that holds formatted
  blocks. In a document without such blocks, a move is sent.
- Ids: a plain block keeps its id where it stays in place (edited or not). A
  moved plain block may get a new id: a move is often read as removing the
  block and adding it again elsewhere.
- Changes in several places that each pass alone but together could move
  formatting: deleting a formatted paragraph and adding one elsewhere,
  rewording a formatted paragraph and another one, or editing a formatted
  paragraph and adding one that reads like it.
- Two identical paragraphs where one is formatted: deleting or rewording one
  of them can be refused, since it cannot be told which one you meant.
- Two structural edits (an item added, removed or moved) in one list that has
  a formatted item can be refused.
- A numbered list item after one you edited can lose a start number it does
  not show (only a list's first item is numbered from it).

### `push`: write a repository file to a document

`push docs/plan.md` writes the file to a document by path (default
`Plans/<file name>`, or `Specifications/<file name>` when the file is under a
`specs` folder; later pushes reuse the recorded path; `--path` sets another).
The document records where it comes from: the repository (`owner/name` from the
`origin` remote, else the folder name), the file's path in it, and the commit
when the file has no uncommitted changes.

- An unchanged file is not sent (`unchanged`), unless `--path`, `--lock` or
  `--force` asks for something new. A push the server finds identical is also
  `unchanged`.
- Each push after the first sends `If-Match` with what the last push stored.
  If someone changed the document in Paca since, the push stops (exit 2) and
  prints who changed it, when, their note, client and task, and a diff from the
  last pushed version to the Paca copy. Merge that change into the file and
  push again, or use `--force` to overwrite it.
- `--note` and `--task` are stored with the change; without `--note`, the note
  is the subject of the file's last commit (when the file is committed).
- `--lock` makes the document read-only in Paca: only a push from the same
  repository can change it. A push to a document locked to another repository
  fails and names that repository.
- Two files never share a document: a push to a document path that
  `.paca/push.json` records for another file (same project and server) stops
  with exit 1 and names that file; pass `--path` to push to another document.
  `--force` does not override this, and `--dry-run` reports it too. If the
  other file is gone (it was moved, as with `git mv`, including a move that
  changes only case on a case-insensitive file system), the push takes over its
  entry instead and says so: `If-Match` and the conflict diff still use the
  last push from the old name, and the document records the new source path
  even when the content is unchanged. If several gone files claim the
  document, all their entries are dropped. Paths are compared as Paca
  resolves them: without case, with spaces around each segment and empty
  segments ignored (`Plans/plan`, ` plans / PLAN ` and `Plans//plan` are one
  document), and recorded as you typed them. If Paca still resolves a push to
  a document another file records, the push says so, records nothing and
  exits 1.
- `--dry-run` prints what would be sent and sends nothing.
- State: `.paca/push.json` at the repository root (per file: document path and
  id, file hash, ETag, and the project and server URL it was pushed to; an
  entry for another project or server is ignored) and `.paca/push-base/` (the
  last pushed text of each file as Paca stores it, used for the conflict
  diff). Outside a git repository, the working
  folder takes the place of the repository root. You may want `.paca/` in
  `.gitignore`.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Done, or nothing to do |
| 1 | Error (bad arguments, server error, server too old) |
| 2 | Conflict: the Paca copy changed since the last push or pull; `pull` merged with conflict markers or kept a file edited here that it could not merge; or `push` refused a mirror file until a pull settles it (an interrupted pull left it unfinished, or the version it was edited from is not known) |
| 3 | The server could not be reached; nothing was recorded |
| 4 | Not signed in, or the server refused the API key |

## Images in documents

A Paca document shows an image through an image block whose URL is
`docfile://<project>/<document>/<file>`: a file that belongs to the document,
which the web editor resolves to a short-lived download URL when it draws it.
`read_doc` and `pull` write that block as `![name](docfile://…)`.

**From a repository file.** `push` (and the `push_docs` tool) uploads the local
images a Markdown file shows and puts their `docfile://` URIs in the document:

```markdown
# Wireframes

![P1](png/P1.png)

![W12](png/W12.png)
```

```bash
npx @paca-ai/paca-mcp push docs/wireframes-visual/index.md --path "Design/Wireframes"
```

- An image is a line of its own, `![alt](path)`, with a path relative to the
  Markdown file (or absolute). `http(s):`, `data:` and `docfile:` targets are
  left as they are. An image inside a sentence is dropped by the Markdown
  conversion, as before, and is not uploaded; reference-style images
  (`![alt][ref]`) are not read.
- The Markdown file is never rewritten: it keeps `png/P1.png`, so it still
  reads on GitHub and in an editor.
- The same bytes are not uploaded twice. `.paca/push.json` records each image's
  sha256 and file id next to the document's; a second push of an unchanged file
  prints `unchanged` and sends nothing, and an image whose bytes changed is
  uploaded again.
- A new document is written twice in one push: first with a line of text in
  place of each image (a file can only belong to a document that exists), then,
  with `If-Match`, with the images.
- A missing or empty image, or one outside the current directory, the system
  temp folder and `PACA_MCP_FILE_ROOTS`, stops the push before anything is
  sent, naming the image and its line.
- `--dry-run` lists the images that would be uploaded and the ones already in
  Paca.
- An image an earlier push uploaded and the file no longer shows stays in Paca,
  and the push says so; `--prune-images` (`pruneImages`) deletes those.
- Paca's API sets no size limit on a document file, so `push` sets none either.
  Each image is read into memory to be hashed and sent.

**In a pull mirror.** `pull --images` (`images: true`) downloads the images of
the documents it writes to `.paca-assets/<document id>/<file name>` next to each
mirror file and names them by that path in the Markdown, so the file shows its
images in any Markdown viewer. The path does not depend on the document's title
or folder: a renamed document keeps its Markdown, and a moved one takes its
images along. Without the option nothing changes: images stay `docfile://` URIs
and existing mirrors are written byte for byte as before. It applies to the
documents that pull writes, so a document that did not change since the last
pull keeps its URIs until it does (a new `--dir` gets all of them).
`.paca-sync.json` records each path's file id and sha256 under `assets`; a push
of the mirror file maps the path back to the same file, uploading nothing.
An image the document no longer shows is removed from `.paca-assets` on the
pull that brings that change, unless its bytes were changed here or the mirror
file still names it (a file pull kept or left conflicted).

A mirror file can also show a new local image (`![New](pics/new.png)`, a path
relative to the file): `push` uploads it to the document, records it, and
leaves the line as written. Replacing such an image's bytes without changing
its Markdown line is not picked up from a mirror file; give the new image
another name.

**One image at a time.** `upload_doc_file` uploads a local file to a document
(`docId` or `path`) and returns its URI and a ready Markdown line to put in the
document with `write_doc`, `edit_doc` or `push_docs` (`insertMarkdown: true`
appends it for you). `read_doc_file` returns an image to the agent, and
`delete_doc_file` removes one.

Uploads and downloads go to the storage's public address
(`STORAGE_PUBLIC_URL`), not through the Paca API, so the machine running the
command or the server must be able to reach it. Presigned URLs are credentials
for 15 minutes and are never printed.

## Markdown/BlockNote Conversion

The MCP server automatically handles conversion between Markdown and BlockNote JSON format:

- **Reading**: Fetches content as BlockNote JSON and converts to Markdown for readability
- **Writing**: Accepts Markdown input and converts to BlockNote JSON for storage

This allows AI assistants to work with familiar Markdown format while the API stores content in BlockNote's rich text format.

## API Key Authentication

All tools authenticate via the `X-API-Key` header. Generate an API key in your Paca user settings and set it as `PACA_API_KEY` in your MCP client configuration.

## Examples

### Create a Task with Markdown Description

```
Tool: create_task
Arguments:
- projectId: "project-uuid"
- title: "Implement user authentication"
- description: "# Implementation Plan\n\n## Steps\n1. Create auth service\n2. Add login endpoint\n3. Implement JWT tokens"
- statusId: "status-uuid"
- importance: 5
- tags: ["auth", "backend"]
```

### Update Document Content

```
Tool: update_document
Arguments:
- projectId: "project-uuid"
- docId: "doc-uuid"
- content: "# System Design\n\n## Architecture\nThis document describes the..."
```

## Notes

- The server requires a running Paca API instance
- API keys can be created through the Paca web interface under user settings
- All descriptions and document contents are automatically converted between Markdown and BlockNote format
- Date fields should be provided in ISO 8601 format (e.g., `2024-01-01T00:00:00Z`)

## Contributing

Interested in contributing to the MCP server? Clone the repository and follow the steps below:

```bash
git clone https://github.com/paca-ai/paca.git
cd paca/apps/mcp
npm install
npm run build
```

For development with auto-rebuild:

```bash
npm run watch
```

To test with the MCP Inspector:

```bash
npm run inspector
```

For detailed information about the codebase structure, how to add new tools, and code style guidelines, see [DEVELOPMENT.md](./DEVELOPMENT.md).

## License

Apache License 2.0

