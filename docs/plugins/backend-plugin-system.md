# Backend Plugin System

## Overview

Backend plugins run as **WebAssembly (WASM) modules** inside the `services/api` Go process. The host uses [wazero](https://github.com/tetratelabs/wazero) — a pure-Go, zero-CGo WASM runtime — to load and execute plugin modules in a sandboxed environment.

Each plugin:
- Is a single `.wasm` binary compiled from Go (via TinyGo), Rust, AssemblyScript, or any other language with a WASM target.
- Declares the host functions it needs in its `plugin.json` manifest (capability-based permission model).
- Communicates with the host exclusively through a well-defined **host function bridge** — it cannot read host memory, access the filesystem, or make raw network calls.

## Host Function Bridge

The host function bridge exposes a set of typed functions that WASM modules can import from the `env` module. All host functions use a **linear memory protocol**: the plugin writes a request payload (Protocol Buffers) into shared linear memory and calls the host function with a pointer and length. The host reads the request, executes it, writes the response back into a plugin-provided buffer, and returns the response length.

### Protobuf Message Transport

```
Plugin memory layout for a host call:
  [req_ptr, req_len] → plugin writes serialised proto request
  host function called → host reads request, executes, writes response
  [resp_ptr, resp_len] → plugin reads serialised proto response
```

The SDK (see [sdk-reference.md](sdk-reference.md)) hides this transport entirely behind idiomatic Go or Rust function calls.

### Available Host Functions

All host functions are imported from the `paca` module namespace.

#### Database Access

| Function | Description |
|---|---|
| `paca.db_query(req_ptr, req_len, resp_ptr, max_len) → resp_len` | Execute a typed read query. Results are filtered to the plugin's authorised scope. |
| `paca.db_exec(req_ptr, req_len, resp_ptr, max_len) → resp_len` | Execute a write (insert/update/delete) against plugin-owned tables. See [what a plugin may write](#what-a-plugin-may-write). |
| `paca.db_tx_begin() → tx_id` | Begin a database transaction. |
| `paca.db_tx_commit(tx_id)` | Commit a transaction. |
| `paca.db_tx_rollback(tx_id)` | Roll back a transaction. |

Plugins **cannot** issue arbitrary SQL. They use typed query builders exposed by the SDK, which map to pre-approved query templates validated by the host bridge.

A query that reads a table with sensitive columns the plugin has not requested (`users.password_hash`, or another plugin's `sensitiveFields`) gets those columns back as `***`, and is rejected unless each value keeps its column name:

- A sensitive column or `*` may only be a plain item of the outermost `SELECT` (`AS` may rename a column).
- A qualified name must be a column: `u.username` is allowed, `u.to_jsonb` is not, as PostgreSQL reads it as `to_jsonb(u)`.
- The table or its alias cannot be used as a whole row (`to_jsonb(u)`, `SELECT u`).
- `WITH`, `UNION`, `INTERSECT`, `EXCEPT`, `TABLE`, `NATURAL JOIN`, subqueries other than `IN`/`EXISTS`/`ANY`/`ALL`/`SOME` operands, column alias lists and aliases on parenthesized joins are not allowed.

#### Plugin-Owned Storage

Each plugin gets a dedicated namespace in the database (`plugin_data_{pluginId}`) for its own tables. Schema migrations for plugin-owned tables are declared in the plugin manifest and run by the host during plugin installation/upgrade using a restricted migration runner.

| Function | Description |
|---|---|
| `paca.storage_get(key_ptr, key_len, resp_ptr, max_len) → resp_len` | Get a value from the plugin's key-value store (backed by a PostgreSQL JSONB column). |
| `paca.storage_set(key_ptr, key_len, val_ptr, val_len) → ok` | Set a value in the plugin's key-value store. |
| `paca.storage_delete(key_ptr, key_len) → ok` | Delete a key from the plugin's key-value store. |

#### What a Plugin May Write

A plugin's SQL may modify only tables in its own `plugin_data_{pluginId}` schema. A write to a core table or to another plugin's schema is refused, whether it names the table directly, through a `WITH` clause or through a view, and no manifest setting unlocks it. A `db_query` `SELECT` runs in a read-only transaction, and core SQL functions that write are refused by name.

This limits writes only. What a plugin may read is unchanged: core tables remain readable, with sensitive columns redacted.

#### Plugin Cache (TTL, Valkey/Redis-backed)

Backed by the host's shared Valkey/Redis instance, keyed under a per-plugin namespace so plugins can't read or overwrite each other's entries. Unlike Plugin-Owned Storage above, entries can expire and there is no durability guarantee — treat the cache as recomputable data only. If the host has no cache backend configured, `cache_get` always misses and `cache_set`/`cache_delete` are no-ops, so plugins should always be able to fall back to recomputing a value on a miss.

| Function | Description |
|---|---|
| `paca.cache_get(key_ptr, key_len, value_ptr_ptr, value_len_ptr)` | Get a value from the plugin's cache. A zero-length response means a miss (never cached, expired, or no cache backend configured). |
| `paca.cache_set(key_ptr, key_len, val_ptr, val_len, ttl_seconds) → ok` | Set a value in the plugin's cache with the given TTL in seconds. `ttl_seconds = 0` stores the value with no expiry; negative values are rejected (`ok = 0`). |
| `paca.cache_delete(key_ptr, key_len) → ok` | Delete a key from the plugin's cache. |

#### Core Data Access (Read-Only, Scoped)

| Function | Description |
|---|---|
| `paca.tasks_list(req_ptr, req_len, resp_ptr, max_len) → resp_len` | List a project's tasks. |
| `paca.task_get(req_ptr, req_len, resp_ptr, max_len) → resp_len` | Get a single task by ID. |
| `paca.project_get(req_ptr, req_len, resp_ptr, max_len) → resp_len` | Get project metadata. |
| `paca.members_list(req_ptr, req_len, resp_ptr, max_len) → resp_len` | List project members. |

While a plugin serves a request on a route with a project-scoped `requireActions` gate, these four return that project's data only. Elsewhere (event handlers, automation nodes, global routes) the plugin names the project: plugins are trusted with data across projects.

#### Event System

| Function | Description |
|---|---|
| `paca.event_subscribe(event_ptr, event_len) → ok` | Subscribe to a named core domain event (e.g., `task.created`, `sprint.closed`). Events are delivered at plugin startup based on manifest declarations. |
| `paca.event_emit(req_ptr, req_len) → ok` | Emit a plugin-namespaced event (e.g., `com.paca.bdd.scenario_created`) to the realtime channel and, when it is an automation trigger's `eventTopic`, to the automation engine. |
| `paca.activity_record(payload_ptr, payload_len) → ok` | Record an activity on a task of the request's project, attributed to the caller. |

What a plugin may emit or record is limited; a refused call returns `ok = 0` and is logged:

- An event topic starts with the plugin's ID (`com.paca.example.`) or its short namespace, the ID's last segment in snake_case (`time_logging.` for `com.paca.time-logging`). The first segment cannot be one the core uses (`task`, `doc`, `notification`, `iam`, `agent`, `git`, ...), and a plugin cannot emit another plugin's trigger topic.
- In a project request, a `project_id` in the event payload must be that project.
- An activity type is either a topic of the plugin's own or a `task.` type the core does not use, such as `task.checklist.created`. `task.created`, `task.updated`, `task.comment.*`, `task.link.*`, `task.attachment.*` and `comment` are refused.

#### HTTP Response (used inside route handlers)

| Function | Description |
|---|---|
| `paca.http_respond(req_ptr, req_len)` | Write an HTTP response from within a registered route handler. Includes status code, headers, and body. |
| `paca.http_request_body(resp_ptr, max_len) → resp_len` | Read the incoming HTTP request body inside a route handler. |
| `paca.http_request_headers(resp_ptr, max_len) → resp_len` | Read incoming request headers. |
| `paca.http_caller_identity(resp_ptr, max_len) → resp_len` | Read the authenticated caller's user ID and project membership (JWT claims, validated by the host). |

#### Logging

| Function | Description |
|---|---|
| `paca.log(level, msg_ptr, msg_len)` | Write a structured log entry at the given level. Entries are tagged with the plugin ID. |

### Capability Permissions

Each host function group maps to a permission in `plugin.json`:

```json
{
  "permissions": [
    "db:read:tasks",
    "db:read:members",
    "db:write:plugin_data",
    "http:register_routes",
    "events:subscribe:task.*",
    "events:emit"
  ]
}
```

The host validates the requested permissions at install time against the allowlist for the installation tier (self-hosted installations can grant all permissions; future SaaS tiers may restrict).

## Plugin Manifest (`plugin.json`)

```json
{
  "id": "com.paca.bdd",
  "name": "BDD Scenarios",
  "version": "1.0.0",
  "description": "Adds Given/When/Then acceptance criteria to tasks.",
  "author": "Paca Core Team",
  "license": "MIT",
  "minCoreVersion": "0.5.0",

  "frontend": {
    "remoteEntryUrl": "https://plugins.paca.app/bdd/1.0.0/remoteEntry.js",
    "extensionPoints": [
      {
        "point": "task.detail.section",
        "component": "TaskDetailSection",
        "label": "BDD Scenarios",
        "order": 10
      },
      {
        "point": "project.settings.tab",
        "component": "ProjectSettingsTab",
        "label": "BDD",
        "order": 20
      }
    ]
  },

  "backend": {
    "wasm": "bdd.wasm",
    "permissions": [
      "db:read:tasks",
      "db:write:plugin_data",
      "http:register_routes",
      "events:subscribe:task.deleted",
      "events:emit"
    ],
    "routes": [
      {
        "method": "GET",
        "path": "/tasks/:taskId/bdd-scenarios"
      },
      {
        "method": "POST",
        "path": "/tasks/:taskId/bdd-scenarios",
        "middlewares": [
          { "name": "authn" },
          { "name": "requireFreshPassword" },
          {
            "name": "requireActions",
            "scope": "project",
            "actions": ["tasks:write"]
          }
        ]
      },
      {
        "method": "POST",
        "path": "/webhook",
        "middlewares": [
          { "name": "optionalAuthn" }
        ]
      }
    ],
    "migrations": [
      "0001_create_bdd_scenarios.sql"
    ],
    "eventSubscriptions": [
      "task.deleted"
    ]
  }
}
```

All routes declared under `backend.routes` are automatically mounted at `/api/v1/plugins/{pluginId}/projects/:projectId/{path}`.

### Minimum Host Version (`minCoreVersion`)

A manifest may declare `minCoreVersion` as a strict `X.Y.Z` (or `vX.Y.Z`) semver string — the lowest Paca (host) build the plugin is compatible with. The host enforces this on every path that persists a manifest:

- `POST /api/v1/admin/plugins` (direct install)
- `POST /api/v1/admin/plugins/marketplace/install` (marketplace install)
- `PATCH /api/v1/admin/plugins/:pluginId` and `POST /api/v1/admin/plugins/:pluginId/upgrade` (manifest updates/upgrades)

If the running build's version is older than `minCoreVersion`, the request fails with `PLUGIN_INCOMPATIBLE_HOST_VERSION` before any migrations run or the new manifest is loaded into the runtime, and nothing is persisted. Omitting the field means the plugin has no minimum. A host not built from a tagged release (`PACA_VERSION` unset, reporting `"dev"`) is treated as unconstrained, since there's no release version to compare against.

The error response's `error` field is an English-only message meant for logs/CLI use. Clients that need to render a localized message should instead use `error_details`, an `{"error_details": {...}}` object included alongside `error_code`/`error` for this code, carrying `plugin_id`, `required_version`, and `host_version` as plain (non-localized) strings to interpolate into their own translated copy.

### Route Middleware Policy

Each backend route can declare a host-enforced middleware chain in `backend.routes[].middlewares`.

Supported middleware names:
- `authn`
- `optionalAuthn`
- `requireFreshPassword`
- `requireJWTAuth`
- `requireActions`

`requireActions` options:
- `scope`: `global` or `project` (default: `global`)
- `projectParam`: route param name for project scope (default: `projectId`)
- `actions`: IAM actions the caller must ALL be allowed, each of the form
  `<domain>:<verb>` — built-in (for example `projects:read`, `tasks:write`)
  or plugin-declared (for example `time_logging:manage_all`). The same migration converted every
`customPermissions[].key` and `requiredPermission` to an action.

Each action is decided by the host's IAM engine on a resource:
- `project` scope, with the project id present in the path: `project/<projectId>`
  for a built-in action, and `project/<projectId>/plugin/<plugin row id>` for
  one of the plugin's own actions, so a role can grant a plugin's permission in
  one project only. Grants on `project/<projectId>/*` cover both.
- otherwise: the action's platform root (`users:*` → `user/*`, `roles:*` →
  `role/*`, `plugins:*` → `plugin/*`, `settings:*` → `settings`,
  `settings.sso:*` → `sso`, `agents:*` and `conversations:*` → `agent/*`,
  `projects:*` → `project`),
  or — for a plugin's own or any other non-platform action — the plugin's own
  resource `plugin/<plugin row id>` (covered by grants on `plugin/*` or `*`).

### Declaring permissions

A plugin declares the permissions it adds in `customPermissions`. Each `key` is
an IAM action of the form `<namespace>:<verb>`, where the namespace is the last
segment of the plugin id with `-` replaced by `_` (`com.paca.time-logging` →
`time_logging:manage_all`). Declared actions are known to the host while the
plugin is installed: role policies may name them, the role editor lists them,
and `requireActions`/`paca.permission_check` can check them. The `label` and
`description` shown in the role editor
[can be translated](frontend-plugin-system.md#translating-labels-and-descriptions). `scope` decides which role editor lists the permission: `project` (default), `global`, or `both` for an action checked inside a project and across projects (plugins that used `both` must be reinstalled to pick up the manifest). Two plugins cannot
declare the same action. A nav item's or extension point's `requiredPermission` is
an action too, built-in or the plugin's own, and must have the form
`<domain>:<verb>`: a malformed value (such as `settings.write`) would lock the
page for every user, so install/update rejects it. The web app hides nav items,
settings tabs, extension points, slots and view types the caller lacks
`requiredPermission` for (inside a project, the project's effective actions
decide); the backend still enforces every route.

The legacy `requirePermissions` middleware (dotted permission keys) is no
longer supported: installing or updating a manifest that declares it fails
with "requirePermissions is no longer supported; use requireActions with IAM
actions", and a stored manifest still declaring it fails closed (500) at
request time. Migration `000065_plugin_manifest_actions.sql` rewrote every
installed manifest (`requirePermissions` → `requireActions`, each key's last
`.` replaced by `:`, e.g. `time_logging.manage_all` →
`time_logging:manage_all`).

**Legacy permissions warning.** The migration rewrites the *stored* manifest, but a plugin package on disk may still ship a `plugin.json` that declares `requirePermissions`. `GET /api/v1/plugins` flags such an installed plugin with `"legacy_permissions": true` (only for plugins with a backend). Administrators who can write plugins (`plugins:write`) then see a dismissible banner on the home page listing the affected plugins, and a "legacy permissions" badge on the plugin's card in the marketplace panel. The plugin keeps working with its converted manifest, but reinstalling or updating that build is rejected until its author ships a version that uses `requireActions`.

The backend's `paca.permission_check` host function (SDK:
`ctx.Permissions().Check(action)`) takes an IAM action too and is decided
on the same resource rule, with the request's project (if any) as the project.

If `middlewares` is omitted, the host applies the authenticated-only default
policy:
- `authn`
- `requireFreshPassword`

(no action check — declare `requireActions` explicitly; an anonymous caller is
refused, any authenticated caller is admitted).

For legacy manifests, `backend.routes[].public: true` is still supported and means "no host auth middleware" for that route.

## Plugin Runtime Lifecycle

### Startup

1. At `services/api` startup, the host reads the list of enabled plugins from the `plugins` table.
2. For each plugin, it loads the `.wasm` binary from the plugin store (local disk path or object storage URL).
3. A `wazero` module instance is created per plugin with its declared host function imports (several, if the manifest sets `backend.concurrency`; see [Concurrent calls](#concurrent-calls-backendconcurrency)).
4. The host calls the plugin's exported `Init()` function on each instance, passing a `PluginContext` proto with the plugin's ID, granted permissions, and config.
5. The plugin registers its route handlers by calling `paca.http_register_route` (or the SDK equivalent) during `Init()`.
6. Route registrations are applied to the Gin router under the plugin's namespace.

### Request Handling

When an HTTP request matches a plugin-registered route:
1. Gin invokes the host's plugin dispatch handler.
2. The host serialises the request context (method, path params, body) into a proto and writes it to shared memory.
3. The host calls the plugin's exported `HandleRequest(route_id)` function.
4. The plugin reads the request, executes its logic (calling host functions as needed), and calls `paca.http_respond` with the response.
5. The host reads the response from shared memory and writes it to the `gin.Context`.

### Event Delivery

1. When a subscribed core event fires (e.g., `task.deleted`), the host serialises the event payload.
2. The host calls the plugin's exported `HandleEvent(event_id)` function in the plugin's WASM instance.
3. The plugin processes the event (e.g., deleting orphan BDD scenarios when a task is deleted).

#### Notification events

These events are addressed to one person: core publishes one per recipient, next to the notification in that person's inbox. Subscribe to them to deliver notifications somewhere else, such as email or a chat app.

| Topic | Published when | `entity_title` | `link_url` opens | `message` |
|---|---|---|---|---|
| `notification.assigned` | A task is assigned to the recipient | Task title | The task | - |
| `notification.mentioned` | The recipient is @mentioned in a task comment | Task title | The task | - |
| `notification.task_description_mentioned` | The recipient is @mentioned in a task's description | Task title | The task | - |
| `notification.doc_mentioned` | The recipient is @mentioned in a document or a document comment | Document title | The document | - |
| `notification.question` | An agent asks the recipient a question in their conversation, or for permission to do something | Conversation title | The conversation | The question, or what the agent wants to do (this can be a command, cut at 200 characters) |
| `notification.automation` | An automation's notify action messages the recipient | Task title | The task | The automation's message |
| `notification.access_requested` | Someone asks to be let into a project the recipient may add members to | Project name | The project's Team page | What they wrote, if anything |
| `notification.access_approved` | The recipient asked to be let into a project and became a member, directly or through a project group | Project name | The project | - |
| `notification.access_declined` | The recipient asked to be let into a project and was turned down | Empty: they may not know the project's name | The project | - |

Every payload has these string fields:

| Field | Value |
|---|---|
| `recipient_account_id` | The recipient's account ID |
| `recipient_email` | The recipient's email address, empty when they have none |
| `recipient_name` | The recipient's full name |
| `actor_name` | The person or agent behind the notification. Empty for `notification.automation` and `notification.access_declined`, and when the name can't be resolved |
| `link_url` | A direct link, built from the instance's public URL |
| `entity_title` | See the table above. Empty when the title can't be resolved, or when a conversation has no title yet |

`notification.question`, `notification.automation` and `notification.access_requested` also carry `message`. The key is missing when a question's text can't be read, or when someone asked for access without a message, so handle that case. The question comes from a private conversation and the other two are free text: send them only to the recipient.

### Shutdown / Cleanup

The host calls the plugin's `Shutdown()` export before unloading. Plugins should flush any buffered state and release resources.

## Plugin-Owned Database Migrations

Plugins declare SQL migration files in their bundle. Each run of pending migrations connects as a temporary database role that owns the `plugin_data_{pluginId}` schema and nothing else (see [what a migration may do](#what-a-migration-may-do)). The runner uses the same sequential migration pattern as the core (`000001_name.sql`, `000002_name.sql`, ...).

### What a migration may do

- Create, alter and fill tables, sequences, indexes and types in the plugin's own schema.
- Declare foreign keys to `public.projects`, `public.tasks` and `public.project_members`. It cannot read or change their rows, or touch any other core table.
- It may not create functions, operators, triggers (including ones that call a built-in function), row level security policies, views, materialized views or rules.
- Column and domain defaults, constraints, indexes and extended statistics may not use server functions such as `pg_read_file`, change settings with `set_config`, or call functions that run a SQL string such as `ts_rewrite`.

A migration that does any of this fails and those objects are removed. The same applies to such objects left on the plugin's tables, domains or statistics by an earlier migration.

The official GitHub and GitLab plugins additionally get `SELECT` and `INSERT` on the core `git_*` tables their data moves into.

The database user in `DATABASE_URL` needs the `CREATEROLE` attribute, and the server must let the temporary role log in with a password. The bundled PostgreSQL does both.

Migrations are run:
- On first plugin installation.
- On plugin upgrade, running only new migration files.
- On plugin uninstall (optional `down` migrations if provided).

## Resource Limits

Each WASM module instance is constrained by `wazero`'s resource controls:

| Resource | Default Limit |
|---|---|
| Memory | 64 MB per module instance |
| CPU (via instruction counting) | Configurable; default prevents runaway loops |
| Concurrent goroutines | N/A — WASM is single-threaded per instance |
| Concurrent calls | One per instance; a plugin runs one instance unless its manifest sets `backend.concurrency` (see below) |
| DB connections | Plugins use the host's connection pool; max 5 concurrent queries per plugin |
| Inbound HTTP request body | 10 MB per request to a plugin route; larger requests are rejected with `413` before reaching the plugin |

Limits are configurable via environment variables (see `services/api/.env.example`):

| Variable | Default | Controls |
|---|---|---|
| `PLUGINS_MAX_CALL_DURATION` | `5s` | Max time for a single plugin function call |
| `PLUGINS_MAX_MEMORY_PAGES` | `1024` (64 MiB) | Max WASM linear-memory pages per module instance |
| `PLUGINS_MAX_REQUEST_BODY_BYTES` | `1048576` (1 MiB) | Max inbound HTTP request body / event payload size |
| `PLUGINS_MAX_INSTANCES` | `4` | Max WASM instances per plugin, capping `backend.concurrency`; `1` turns concurrent plugin calls off |
| `PLUGINS_CACHE_MAX_BYTES` | `67108864` (64 MiB) | Max bytes of keys and values one plugin holds in the cache; `0` removes the limit |
| `PLUGINS_CACHE_MAX_KEYS` | `10000` | Max entries one plugin holds in the cache; `0` removes the limit |
| `PLUGINS_STORAGE_MAX_BYTES` | `104857600` (100 MiB) | Max bytes one plugin keeps in key-value storage; `0` removes the limit |
| `PLUGINS_LOG_MAX_LINES_PER_SECOND` | `100` | Max log lines per plugin per second, with a burst of ten seconds' worth; `0` removes the limit |

Some bounds are fixed: a cache or storage key is at most 1 KiB and a value at most 1 MiB; a cache entry lives at most 30 days (also when the plugin asks for no expiry); a log line is cut at 8 KiB. A `cache_set` or `storage_set` over a limit returns `0`, and a refused `cache_set` also drops the key's older value. The storage quota covers `storage_set` only, not the tables a plugin creates in its own schema.

### Concurrent calls (`backend.concurrency`)

A call into a plugin — an HTTP request, an automation node, an event — holds one WASM instance for its whole duration, including the time the plugin waits on `paca.fetch`. With a single instance every call into that plugin queues behind the one in progress, so a plugin that talks to a slow remote API (a Git provider, for example) serialises all of its users' requests behind network round trips.

A plugin can opt in to several instances of the same compiled module:

```json
{ "backend": { "concurrency": 4 } }
```

The host then starts `min(concurrency, PLUGINS_MAX_INSTANCES)` instances, and up to that many calls run at once. A call that finds every instance busy waits for one to be released, and stops waiting when its request is cancelled or its deadline passes. `concurrency` must be between 0 and 16; 0 and 1 mean one instance.

Opt in only if the plugin is safe to run as several copies:

- **No state in WASM memory that later calls rely on.** Each instance has its own linear memory and globals. Per-process caches (compiled regexps, lookup tables) are fine; anything another call must see belongs in `paca.cache`, the plugin's database schema or the config store.
- **`Init` is idempotent.** It runs once per instance.
- **No reliance on call order.** Two calls into the plugin can now run at the same time. (With one instance the order was already not guaranteed: concurrent callers took the instance in no particular order.)

Memory is budgeted per instance, so a plugin's worst case is `instances × PLUGINS_MAX_MEMORY_PAGES × 64 KiB`; size the API's memory limit for that.

A call terminated at `PLUGINS_MAX_CALL_DURATION` closes only its own instance; the host replaces that instance (running `Init` again) before handing it out, so the plugin keeps its full concurrency.

`PLUGINS_MAX_CALL_DURATION` is enforced inside WASM as well, not only while the plugin waits on a host function: a call that is still running when the limit passes, or whose caller goes away, is terminated and returns an error. Terminating a call closes the plugin's module instance, so the host creates a fresh one (and runs `Init` again) before the next call. Anything the plugin kept only in WASM memory is lost at that point; keep state another call relies on in `paca.cache`, the plugin's database schema or the config store.

## Plugin Storage Location

`PLUGINS_STORE` chooses where installed plugins live: backend WASM, `plugin.json`, migrations, and the frontend, MCP and skills bundles. One setting covers all of it.

| | `local` (default) | `s3` |
|---|---|---|
| Where | folders: `PLUGINS_WASM_DIR`, `PLUGINS_FRONTEND_DIR`, `PLUGINS_MCP_DIR`, `PLUGINS_SKILLS_DIR` | the `STORAGE_*` bucket (same credentials and endpoint as attachments), under `PLUGINS_S3_PREFIX` (default `plugins`) |
| Install / uninstall | copy into / delete from the folders | upload to / delete from `{prefix}/<plugin-id>/` |
| Shared volumes between API and gateway | required | not needed |
| Gateway serves `/plugins/*`, `/plugins-mcp/*`, `/plugins-skills/*` | from the mounted folders | by forwarding to the API (`/api/v1/plugin-assets/...`), so the bucket stays private |

Bucket layout in `s3` mode:

```
{prefix}/<plugin-id>/backend.wasm | plugin.json | migrations/*.sql
{prefix}/<plugin-id>/frontend/... | mcp/... | skills/<skill>/SKILL.md
```

Only `frontend/`, `mcp/` and `skills/` are ever reachable over HTTP; the WASM, manifest and migrations are not.

Set `PLUGINS_STORE` to the same value on the API **and** the gateway (compose and Helm pass it to both; Helm: `api.plugins.store`). Changing the value does not move already-installed plugins by itself. To switch an existing install from `local` to `s3`:

1. Keep the plugin folders mounted and `PLUGINS_STORE=local` until the copy is done.
2. Run the migration inside the API container, which has the folder settings and the `STORAGE_*` settings it needs. `--dry-run` only lists what would be copied:

   ```bash
   docker compose exec api /app/api migrate-plugins --dry-run
   docker compose exec api /app/api migrate-plugins
   ```

   (Use the API binary's path in your image; Kubernetes: `kubectl exec deploy/<release>-api -- <binary> migrate-plugins`.) It copies backend, migrations, frontend, MCP and skills for every plugin, reads each `backend.wasm` back from the bucket to check it, and prints one line per plugin. It never changes the local folders, so it is safe to re-run, and a plugin that fails does not stop the others.
3. Set `PLUGINS_STORE=s3` on the API and the gateway and restart them. To roll back, set it to `local` again; the folders are untouched.

With Helm, step 2 needs the plugins volume still mounted, so run it before setting `api.plugins.store=s3` (which removes the volume), from a Pod that still has `store: local`, and then upgrade.

## Outbound Requests

`paca.fetch` checks the request URL against `backend.allowedOutboundDomains`. Matching is exact and case-insensitive; a `"*.example.com"` entry covers every subdomain of `example.com` (not `example.com` itself), and the literal entry `"*"` allows any host, both once an administrator approves them (see [Permissions](marketplace.md#permissions), which also covers `requestedSensitiveFields`, `email.send` and `users.password_set_token.issue`). Whatever the manifest says, the URL must be `https` and the host must not resolve to a private or internal address. The address check runs before the request, and again at dial time on the address actually connected to, so a DNS answer that changes in between (rebinding) is still refused.

Redirects are held to the same rules: every hop must be an `https` URL whose host the manifest allows, or the request fails. Declare each host an API redirects between. The one exception is log downloads that an API serves from separate storage through a signed URL: a `GET` or `HEAD` answered by `api.github.com` with a redirect to `productionresultssa*.blob.core.windows.net`, or by `api.bitbucket.org` with a redirect to `*.amazonaws.com` S3, is followed with only the `Accept` and `Range` headers.

`paca.fetch` connects directly and ignores `HTTP_PROXY` and `HTTPS_PROXY`: through a proxy, the address check would apply to the proxy and not to the target.

A wildcard must be the whole first label of a name with at least one dot, and not a registry suffix such as `*.co.uk`. Use one only when the host names vary, and name the narrowest suffix: `*.blob.core.windows.net` lets the plugin send data to anyone's storage account.

### Hosts added after installation

Some hosts are only known once a plugin is set up, such as a self-hosted GitLab. A plugin asks for one with the `paca.outbound_host_request` host function (`plugin.RequestOutboundHost` in the Go SDK):

```go
status, err := plugin.RequestOutboundHost("gitlab.example.com", "Your GitLab server")
// status is "pending" until an administrator approves the host, then "approved".
```

The request grants nothing. Administrators approve or reject it under the **Access** tab of the plugin's page under **Admin → Plugins**, where they can also add a host the plugin never asked for, so a plugin that does not call the function can still be given one. The API is `GET /api/v1/admin/plugins/outbound-hosts`, and `PUT` or `DELETE /api/v1/admin/plugins/{pluginId}/outbound-hosts/{host}`.

An approved host counts as one the manifest names, including for [private network](#hosts-on-a-private-network) access. It is an exact host name (no wildcard, IP literal or port), applies at once on every API replica, is kept across upgrades and is removed with the plugin. A plugin can have 20 requests waiting at a time. A plugin that imports the function does not load on an older Paca, so set `minPacaVersion`.

### Hosts on a private network

A self-hosted service on the same LAN or VPN as Paca, such as a GitLab at `gitlab.internal` → `10.0.0.5`, is blocked by that rule. An operator can open it with `PLUGIN_FETCH_PRIVATE_HOSTS` on the API service, a comma-separated list of hostnames. It is empty by default.

```bash
PLUGIN_FETCH_PRIVATE_HOSTS=gitlab.internal,git.corp.example
```

A request to a private address then needs all of the following:

- The hostname is in `PLUGIN_FETCH_PRIVATE_HOSTS`. Entries are exact ASCII names: IP literals, wildcards, URLs, `host:port` values, names with a leading or trailing dot and non-ASCII names are ignored, with a warning in the API log at startup. Write an internationalized name in its punycode form (`xn--...`).
- The plugin's manifest names the host in `allowedOutboundDomains`, or an administrator [approved it](#hosts-added-after-installation) for that plugin. A wildcard or `"*"` does not count, because plugins that use it call user-supplied URLs. A plugin whose manifest does not name a listed host cannot call it at all, whatever it resolves to, and the dialer checks the manifest again on new connections. So neither a DNS answer that changes after the first check nor a pooled connection opened for another plugin opens a listed host to a `"*"` plugin.
- The URL is `https`, and the certificate is trusted by the API container. For an internal CA, mount a bundle holding the system roots and your CA into the `api` service and set `SSL_CERT_FILE` to its path, in a Compose override or the Helm chart's pod spec.
- The address is in `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, or `fc00::/7` — or in `100.64.0.0/10` (CGNAT, e.g. Tailscale) if `PLUGIN_FETCH_ALLOW_CGNAT=true` is also set (`false` by default).

Redirects must meet the same conditions. Hostnames are compared in the IDNA (punycode) form that is actually dialed, so a Unicode spelling of a listed name counts as that name. The connection stays pinned to the checked address. Everything else stays blocked even for a listed host: loopback, link-local (including `169.254.169.254` and other cloud metadata endpoints), the CGNAT range `100.64.0.0/10` unless `PLUGIN_FETCH_ALLOW_CGNAT=true` is set, and IPv6 transition addresses, whatever IPv4 address they carry.

> **Security:** listing a host lets the plugins that name it reach that internal service, and the API sends them its responses. List only hosts those plugins are meant to talk to, keep the list short, and treat a change to it like a firewall change. The list also trusts whoever controls the DNS records of those names: they can point a listed name at any other private address, so use names from DNS you control. `PLUGIN_FETCH_ALLOW_CGNAT=true` only opens `100.64.0.0/10` for hosts already in `PLUGIN_FETCH_PRIVATE_HOSTS`, and stays off by default because some cloud metadata endpoints live in that range.

## Outbound Mail

`paca.send_email` opens an SMTP connection to the host and port in the plugin's request, for plugins that declare the `email.send` permission. Loopback, link-local and private addresses are blocked, and the port must be 25, 465, 587 or 2525. An operator can replace that list with `PLUGIN_SMTP_ALLOWED_PORTS` (comma-separated) on the API service. The host is not restricted: a plugin with this permission can send to any public mail server.

## Security Considerations

- **Route responses are never active content.** They share the app's origin, so the host adds `Content-Security-Policy: sandbox; default-src 'none'; frame-ancestors 'none'` and `X-Content-Type-Options: nosniff` to every response, serves JavaScript content types as `text/plain`, and drops a plugin's own CSP, `Service-Worker-Allowed` and `Clear-Site-Data` headers. JSON and file downloads work as before; an HTML response renders without scripts, styles or images. Ship UI in the frontend bundle instead.

- WASM modules have **no filesystem access** (wazero's WASI filesystem is not mounted).
- WASM modules have **no raw network access**; all external communication must go through host functions.
- All DB host functions enforce **project-scope isolation** — a plugin enabled for project A cannot query project B data.
- Plugin WASM binaries should be **signed** by the publisher. The host verifies the signature against a public key stored in the plugin manifest before loading. (v1: signature check is enforced for third-party plugins; first-party plugins bypass in dev mode.)
- WASM execution errors are caught by wazero and converted to 500 responses; the host never panics due to a plugin crash.
- Inbound request bodies are capped (see Resource Limits) before being handed to a plugin. Plugin SDK allocators are simple bump allocators with no bounds checking of their own, so an oversized payload would otherwise advance a plugin's allocator cursor past the end of its memory; the host always resets a plugin's allocator after each call, including on failure, so a single bad request cannot leave an instance unable to serve later ones.
- Secrets (e.g., API keys the plugin needs) are stored encrypted in the host's secrets store and passed to the plugin through `paca.config_get` — never baked into the WASM binary.
- `config_get` returns `ENCRYPTION_KEY` only to a plugin that lists it in `backend.allowedConfigKeys` **and** that an administrator approved (see [Permissions](marketplace.md#permissions)).
