# HTTP API Design

This document defines the REST API design for `services/api`: the path layout, the function of each endpoint, and the conventions new endpoints should follow.

## Scope

This design combines two sources of truth:

- the currently implemented HTTP slice in `services/api`;
- the product/domain model described in [../architecture/database-schema.md](../architecture/database-schema.md).

Where the current implementation and the schema diverge, this document calls that out explicitly rather than hiding the mismatch.

## Design Goals

- Use resource-oriented paths under a versioned API prefix.
- Keep state-changing business logic in `services/api`.
- Separate public transport contracts from internal database structure.
- Make auth, project, and task workflows discoverable from predictable paths.
- Keep room for future realtime and AI integrations without overloading the core API.

## Base Conventions

### Base URL

- Health check: `/api/healthz`
- Versioned product API: `/api/v1`

### Resource naming

- Use plural nouns for top-level collections: `/users`, `/projects`, `/tasks`.
- Use nested resources only when the child has clear ownership: `/projects/:projectId/members`.
- Use path parameters for identifiers and query parameters for filtering, sorting, and pagination.

### Authentication

- Protected endpoints require `Authorization: Bearer <access-token>`.
- Access and refresh token lifecycle is handled under `/api/v1/auth`.
- Authorization is IAM-style and enforced in middleware for protected operations: each route names the action it needs (`domain:verb`, e.g. `tasks:write`) and the resource it applies to.
- What a caller may do comes only from the JSON policies of the roles attached to them (any number, platform-wide or per project; a `Deny` limits only the role it is in) — never from a role's name. See [authorization](../architecture/authorization.md), the [roles and policies guide](../guides/roles-and-policies.md) and the [roles and policies API](roles-and-policies.md).

### OAuth 2.1 authorization server (remote MCP)

The API is becoming the OAuth 2.1 authorization server for remote MCP clients (#906). This is unreleased: nothing below is mounted unless `OAUTH_ENABLED=true` (default `false`). Turning it on requires `PUBLIC_URL` to be an `https` origin (plain `http` is allowed only on `localhost` or a loopback IP), and startup fails otherwise. `PUBLIC_URL` is the issuer, and `PUBLIC_URL/mcp` is the protected resource.

These documents are served at the API root, not under `/api`, because RFC 9728 and RFC 8414 fix the well-known paths. They are public, static JSON:

| Method | Path | Function |
|---|---|---|
| `GET` | `/.well-known/oauth-protected-resource` (and `/.well-known/oauth-protected-resource/mcp`) | RFC 9728 metadata: `resource`, `authorization_servers`, `scopes_supported` (`mcp`, `offline_access`), `bearer_methods_supported` (`header`). |
| `GET` | `/.well-known/oauth-authorization-server` | RFC 8414 metadata: the issuer; the `/oauth/authorize`, `/oauth/token`, `/oauth/register` and `/oauth/revoke` endpoints; `code` response type only; `authorization_code` and `refresh_token` grants; PKCE `S256` only. |

The protocol endpoints live under `/oauth/`. Implemented so far:

| Method | Path | Function |
|---|---|---|
| `POST` | `/oauth/register` | Dynamic Client Registration (RFC 7591). Public, rate-limited like login (`AUTH_RATE_LIMIT_PER_MINUTE`), JSON body of at most 16 KiB. `redirect_uris` (1 to 10) must each be an exact entry of `OAUTH_REDIRECT_URI_ALLOWLIST` or a loopback `http`/`https` URI; no fragment, wildcard or userinfo. `grant_types` ⊆ {`authorization_code`, `refresh_token`} and must include `authorization_code`; `response_types` is `["code"]`; `token_endpoint_auth_method` is `none`, `client_secret_basic` (the RFC 7591 default) or `client_secret_post`; `scope` ⊆ {`mcp`, `offline_access`} (default both). Answers 201 with `client_id`, and for a confidential client a `client_secret` shown only this once (stored as a bcrypt hash). Errors are 400 `{"error":"invalid_redirect_uri"|"invalid_client_metadata","error_description":…}`. |
| `GET` | `/oauth/authorize` | Authorization endpoint (RFC 6749 3.1, OAuth 2.1). Public and stateless, rate-limited like login. Validates the client, the exact redirect URI, `response_type=code`, scopes and `state`, then requires a PKCE `code_challenge` with `code_challenge_method=S256` (`plain` or a missing method is refused) and exactly one `resource` equal to `PUBLIC_URL/mcp` (RFC 8707, else `invalid_target`). A valid request is redirected (302) to the web consent page `PUBLIC_URL/oauth/consent` with the query unchanged; nothing is stored and no code is issued here. An unknown client or unregistered redirect URI gets an error response and is never redirected to; any other error is returned to the registered redirect URI as `error`/`state`. |
| `GET` | `/api/v1/oauth/consent?<authorize query>` | Session-only (a signed-in human's web session; agents, service accounts, API keys and OAuth tokens get 403). Behind the web consent page `/oauth/consent`. Re-validates the forwarded authorize query exactly as `/oauth/authorize` does (400 `BAD_REQUEST` otherwise) and returns `{clientId, clientName, redirectHost, loopbackOnly, scopes}` in the usual envelope. |
| `POST` | `/api/v1/oauth/consent` | Session-only, JSON only (any other content type gets 415 `UNSUPPORTED_MEDIA_TYPE`; with the `SameSite=Lax` session cookie this is the CSRF defence). Body `{"query": "<authorize query>", "approve": true\|false}`, at most 16 KiB. Re-validates the query, then on approve issues the authorization code (scopes as requested, audience `PUBLIC_URL/mcp`, subject the caller) and on deny the `access_denied` error. Answers `{"redirectTo": "<registered redirect URI>?code=…&state=…"}`; the page navigates the browser there. `Cache-Control: no-store`. |
| `POST` | `/oauth/token` | Token endpoint (RFC 6749 3.2). Public, form-encoded (`application/x-www-form-urlencoded`), body at most 16 KiB, rate-limited at 3 times `AUTH_RATE_LIMIT_PER_MINUTE` per client IP like `/auth/refresh`. The client authenticates by its registered method: `none` (a public client proves itself with the PKCE verifier and sends `client_id`), `client_secret_basic` or `client_secret_post`. `grant_type=authorization_code` takes `code`, `redirect_uri`, `code_verifier` (always required) and optionally `resource`; `grant_type=refresh_token` takes `refresh_token` and optionally `resource`. A `resource` that is sent must be exactly one value equal to `PUBLIC_URL/mcp` (else 400 `invalid_target`); if it is absent the audience granted at consent carries over, so a token request can never widen the audience. Answers `{access_token, token_type: "bearer", expires_in, scope, refresh_token}`; `refresh_token` is present only when `offline_access` was granted. Errors use the RFC 6749 5.2 shape (`invalid_request`, `invalid_client` as 401, `invalid_grant`, `unsupported_grant_type`, `invalid_target`). Every response, errors included, sends `Cache-Control: no-store` and `Pragma: no-cache`. A reused authorization code answers `invalid_grant` and revokes the tokens already issued from it. Nothing about a request (code, verifier, tokens, secret) is logged, only the error name. |
| `POST` | `/oauth/revoke` | Token revocation (RFC 7009). Public, form-encoded, body at most 16 KiB, rate-limited at 3 times `AUTH_RATE_LIMIT_PER_MINUTE` like `/oauth/token`, client authentication as at the token endpoint. `token` is an access or a refresh token (`token_type_hint` is optional and may be wrong). Revoking either one deletes the whole grant: every access and refresh token of that authorization. An unknown, expired or already revoked token, and a token issued to another client (which is left alone), all answer `200`, so nothing is learned about tokens that are not the caller's. A malformed request is 400 `invalid_request`, a failed client authentication 401 `invalid_client`. |
| `GET` | `/api/v1/users/me/oauth-connectors` | Session-only (a signed-in human's web session; API keys, OAuth tokens, agents and service accounts get 403). Lists the caller's own grants, and the agent sign-ins the caller approved (`paca agent login`), that still hold a live token, newest first, in the usual envelope: `[{clientId, clientName, agentId?, agentName?, redirectHost, scopes, createdAt, lastUsedAt}]`. `agentId` and `agentName` are present for an agent sign-in only. `lastUsedAt` is `null` until a use is recorded. `Cache-Control: no-store`. |
| `DELETE` | `/api/v1/users/me/oauth-connectors/{clientId}` | Session-only, like the list. Deletes every token the caller granted to that client, for themselves or for an agent, so its access tokens get 401 `TOKEN_INVALID` at once and its refresh tokens answer `invalid_grant`, and disconnects the bridges of those agents. Answers `204`, and `204` again when there was nothing to revoke. It only ever touches the caller's own grants. |

Refresh tokens are single-use and rotate on every refresh. Submitting the same refresh token twice is handled in two ways. Requests that **overlap** (the second arrives before the first has finished rotating) are safe: exactly one rotates the token and the others get `400 {"error":"invalid_request"}` with a "retry" hint; nothing is revoked and the winner's new tokens work. A request that arrives **after** the token was rotated is a replay: it answers `invalid_grant` and revokes the whole grant (every access and refresh token of that authorization), because a rotated token showing up again may mean it leaked. The retry hint therefore applies to a client that lost a race and then refreshes with the token it was *given*; resending the already-rotated one is a replay. (Covered at the store level by `TestOAuthFlowPG_ConcurrentIdenticalRefreshTokensRotateOnce`, through `POST /oauth/token` by `TestOAuthTokenHTTPPG_ConcurrentIdenticalRefreshTokens`, and the replay test in `oauth_flow_pg_test.go`.)

`OAUTH_REDIRECT_URI_ALLOWLIST` is a comma-separated list of exact redirect URIs; it defaults to the Claude connector callbacks (`https://claude.ai/api/mcp/auth_callback`, `https://claude.com/api/mcp/auth_callback`). Loopback redirect URIs are always allowed. An instance admin can override the list at runtime from Admin → Settings → MCP OAuth clients (`GET`/`PUT`/`DELETE /api/v1/admin/settings/oauth-redirect-uri-allowlist`, `settings:write`): a stored value in `workspace_settings.oauth_redirect_uri_allowlist` wins over the env default, `PUT` with an empty list allows loopback clients only, and `DELETE` clears the override. Registration reads it per request, so a change applies without restarting the API.

Tokens are signed with `OAUTH_HMAC_SECRET`, which is required when `OAUTH_ENABLED=true` and must be at least 32 bytes (for example `openssl rand -base64 48`); startup fails otherwise. `OAUTH_HMAC_SECRET_PREVIOUS` (comma-separated, each at least 32 bytes) lists retired secrets that are still accepted, for rotation. Lifetimes: `OAUTH_ACCESS_TOKEN_TTL` (default `1h`) and `OAUTH_REFRESH_TOKEN_TTL` (default `720h`); authorization codes live 5 minutes.

**Using an access token.** A `Bearer ory_at_...` token is accepted by the API (and by `apps/mcp`, which forwards it) for the same account, with the same IAM checks as a web session, as long as it is a live access token for the audience `PUBLIC_URL/mcp` with the `mcp` scope. Expired, revoked, wrong-audience and refresh tokens, and tokens of a deleted user, all get 401 `TOKEN_INVALID`. Routes that need a web session (`RequireJWTAuth`: API key management, password change, the connector routes above) answer 403 to an OAuth token, so a connector cannot mint itself a permanent API key. `apps/mcp` answers a 401 with `WWW-Authenticate: Bearer realm="paca", resource_metadata="<url>"` when `PACA_MCP_RESOURCE_METADATA_URL` is set; set it to `PUBLIC_URL/.well-known/oauth-protected-resource/mcp` with `OAUTH_ENABLED=true`.

**Errors.** The `/oauth/*` endpoints answer in the RFC 6749 shape `{"error": <code>, "error_description": …}`: `invalid_request`, `invalid_client` (401), `invalid_grant`, `invalid_target`, `unsupported_grant_type`, `invalid_redirect_uri` and `invalid_client_metadata` (registration), `temporarily_unavailable`. The `/api/v1/...` routes (consent, connectors) use Paca's usual envelope (`{success: false, error_code, error}`).

**Cleanup.** When enabled, an hourly job (one replica per tick, guarded by a Redis lock like the other schedulers) deletes token rows more than 24 hours past their expiry and then clients registered more than 24 hours ago that hold no token rows, at most 1000 rows per statement and 20 statements per stage and tick. A client that comes back after that registers again (RFC 7591).

| Variable | Default | |
|---|---|---|
| `OAUTH_ENABLED` | `false` | Mounts every route above and starts the cleanup job. |
| `PUBLIC_URL` | | The issuer. Must be an `https` origin (loopback `http` allowed). |
| `OAUTH_HMAC_SECRET` | | At least 32 bytes; required when enabled. |
| `OAUTH_HMAC_SECRET_PREVIOUS` | | Retired secrets still accepted, for rotation. |
| `OAUTH_REDIRECT_URI_ALLOWLIST` | the two Claude callbacks | Exact non-loopback redirect URIs clients may register when no workspace override is stored. |
| `OAUTH_ACCESS_TOKEN_TTL` | `1h` | |
| `OAUTH_REFRESH_TOKEN_TTL` | `720h` | |
| `PACA_MCP_RESOURCE_METADATA_URL` (`apps/mcp`) | unset | Adds `resource_metadata` to the MCP 401. |

### Identifier strategy

- Current implementation uses UUIDs for user identifiers.
- New HTTP APIs should also use UUIDs for public identifiers unless there is a strong reason to expose another format.

### Response shape

Target response envelope:

```json
{
  "success": true,
  "data": {},
  "request_id": "9a1d7c2b-..."
}
```

Target error envelope:

```json
{
  "success": false,
  "error": "descriptive message",
  "request_id": "9a1d7c2b-..."
}
```

Current-state note:

- `/api/v1` success responses already use the envelope above.
- The `/api/healthz` endpoint intentionally returns a minimal `{ "status": "ok" }` body without this envelope.
- New `/api/v1` endpoints should use the standard envelope consistently, and existing endpoints should be normalized over time.

### Timestamps

- Return timestamps in RFC 3339 / ISO 8601 format.
- Prefer `created_at`, `updated_at`, and `deleted_at` field names.

### Pagination and filtering

For list endpoints, use query parameters in this shape:

- `page`: 1-based page number.
- `page_size`: number of items per page.
- `sort`: field name, optionally prefixed with `-` for descending order.
- resource-specific filters such as `status`, `assignee_id`, `sprint_id`, `project_id`.

Recommended paginated response shape:

```json
{
  "success": true,
  "data": {
    "items": [],
    "page": 1,
    "page_size": 20,
    "total": 0
  },
  "request_id": "9a1d7c2b-..."
}
```

## Current Implemented Endpoints

These routes already exist in the Go API service.

In the **Auth** column, actions joined by `+` are all required, and the action a route lists is the only thing that grants access: it is evaluated against the policies of the caller's attached roles, never inferred from a role's name. Where a route addresses one entity (a task, an agent, an environment, ...) the action is checked on that entity, so a `Deny` or condition on it applies; see [authorization](../architecture/authorization.md). Role, assignment, validate/simulate and "my permissions" endpoints are specified in [roles-and-policies.md](roles-and-policies.md).

| Method | Path | Auth | Function |
|---|---|---|---|
| `GET` | `/api/healthz` | No | Liveness/health probe for infrastructure, containers, and local development. |
| `POST` | `/api/v1/auth/login` | No | Validate user credentials and set access/refresh tokens as HttpOnly cookies. |
| `POST` | `/api/v1/auth/refresh` | No | Exchange refresh token cookie for rotated access/refresh token cookies. |
| `POST` | `/api/v1/auth/logout` | Access token | Revoke the current authenticated token/session and clear cookies. |
| `PATCH` | `/api/v1/users/me/password` | Access token | Change the authenticated user's own password. Allowed even when `must_change_password` is true. Revokes the current session after a successful change. |
| `GET` | `/api/v1/users/me` | Access token (fresh) | Return the authenticated caller's own profile. |
| `PATCH` | `/api/v1/users/me` | Access token (fresh) | Update mutable profile fields (`full_name`) for the caller. |
| `GET` | `/api/v1/users/me/global-permissions` | Access token (fresh) | Return the authenticated caller's effective platform-level actions, `{"actions": [...]}`. |
| `GET` | `/api/v1/users/me/project-shortlist` | Access token (fresh) | The caller's starred and recently opened projects. See [Project groups](#project-groups). |
| `GET` | `/api/v1/admin/users` | Access token (fresh) + `users:read` | List users with pagination, optional `search` and `role` filters. |
| `POST` | `/api/v1/admin/users` | Access token (fresh) + `users:write` | Create a new user account with the default role attached (the one marked `is_default`, `USER` unless changed). Sets `must_change_password = true`. A `role` in the body is rejected with `400`. Fails with `409 ROLE_NO_DEFAULT` if no role is the default. The caller must also hold, or be able to assign, the default role (`403` otherwise). |
| `GET` | `/api/v1/admin/users/:userId` | Access token (fresh) + `users:read` | Get a user profile by ID. |
| `PATCH` | `/api/v1/admin/users/:userId` | Access token (fresh) + `users:write` | Update a user's `full_name` or `email`. A `role` in the body is rejected with `400`; change roles with `PUT .../roles`. A request that sends `email` also needs the caller to hold, or be able to assign, every role the user holds (`403` otherwise). |
| `PATCH` | `/api/v1/admin/users/:userId/password` | Access token (fresh) + `users:write` | Admin password reset. Sets `must_change_password = true`. The caller must also hold, or be able to assign, every role the user holds (`403` otherwise). |
| `DELETE` | `/api/v1/admin/users/:userId` | Access token (fresh) + `users:delete` | Soft-delete a user account. The id must be a user's (`404 USER_NOT_FOUND` for an agent, a service account or an unknown or already deleted id). Deleting the last user with full access answers `409 ROLE_LAST_FULL_ACCESS`. |
| `GET` | `/api/v1/admin/roles` | Access token (fresh) + `roles:read` | List platform roles with their policy documents. Exactly one carries `is_default = true`. |
| `POST` | `/api/v1/admin/roles` | Access token (fresh) + `roles:write` | Create a platform role from a policy document. Root-equivalent: see [authorization](../architecture/authorization.md). |
| `GET` | `/api/v1/admin/roles/:roleId` | Access token (fresh) + `roles:read` | Get a platform role. |
| `PUT` | `/api/v1/admin/roles/:roleId` | Access token (fresh) + `roles:write` | Replace a platform role's name, description and policy. System roles can be edited. |
| `DELETE` | `/api/v1/admin/roles/:roleId` | Access token (fresh) + `roles:write` | Delete a role and its attachments. `409 ROLE_IS_DEFAULT` for the default role, `409 ROLE_IS_SYSTEM` for system roles. |
| `PUT` | `/api/v1/admin/roles/:roleId/default` | Access token (fresh) + `roles:write` | Make a role the default that new users and new global agents start with, clearing the flag on the previous default. Returns the role. Root-equivalent. |
| `GET` | `/api/v1/admin/users/:userId/roles` | Access token (fresh) + `roles:read` | A user's platform-wide roles. |
| `PUT` | `/api/v1/admin/users/:userId/roles` | Access token (fresh) + `roles:assign` | Replace the user's platform-wide roles with `role_ids`. The only route that changes a user's roles. Root-equivalent. |
| `GET` | `/api/v1/admin/agents/:agentId/roles` | Access token (fresh) + `roles:read` + `agents:read` | A global agent's roles. |
| `PUT` | `/api/v1/admin/agents/:agentId/roles` | Access token (fresh) + `agents:write` + `roles:assign` | Replace a global agent's roles with `role_ids`. The only route that sets them. Root-equivalent. |
| `GET` | `/api/v1/roles/actions`, `/api/v1/roles/attribute-schema` | Access token (fresh) | Action catalogue and condition-attribute schema for the role editor. |
| `POST` | `/api/v1/roles/validate`, `/api/v1/roles/simulate` | Access token (fresh); `simulate` naming a `principal` also needs `roles:read` | Validate a policy; evaluate a request against it. |
| `GET` | `/api/v1/agents` | Access token (fresh) | List the global agents, with only what is needed to pick one. Needs no permission. `chattable=true` lists only the agents the caller may chat with (`conversations:write`). |
| `POST` | `/api/v1/agents/resolve-auto` | Access token (fresh) + `conversations:write` | Pick a global agent for a message, among those the caller may chat with. |
| `GET` | `/api/v1/agents/:agentId/chat-sessions` | Access token (fresh) + `conversations:read` on the agent | List the caller's chat sessions with a global agent. |
| `POST` | `/api/v1/agents/:agentId/chat-sessions` | Access token (fresh) + `conversations:write` on the agent | Start a chat with a global agent. |
| `POST` | `/api/v1/agents/chat-sessions/:sessionId/messages` | Access token (fresh) + `conversations:write` on the session's agent | Send a message in one of the caller's global chat sessions. |
| `GET` | `/api/v1/agents/conversations` | Access token (fresh) + `conversations:read` | List the caller's own global conversations, limited to the agents they may read conversations on. |
| `GET` | `/api/v1/agents/conversations/:conversationId`, `.../events` | Access token (fresh) + `conversations:read` on its agent | Read one of the caller's global conversations. |
| `POST` | `/api/v1/agents/conversations/:conversationId/heartbeat` | Access token (fresh) + `conversations:read` on its agent | Keep an open global conversation from going idle. |
| `POST` | `/api/v1/agents/conversations/:conversationId/stop`, `.../pause`, `.../messages` | Access token (fresh) + `conversations:write` on its agent | Control, or send a message to, one of the caller's global conversations. |
| `POST` | `/api/v1/agents/conversations/:conversationId/permission-requests/:requestId/answer` | Session (no API key or OAuth token) + `conversations:write` on its agent | Answer an ACP agent's permission request in one of the caller's global conversations. |
| `PATCH`, `DELETE` | `/api/v1/agents/conversations/:conversationId` | Access token (fresh) + `conversations:write` on its agent | Rename or delete one of the caller's global conversations. |
| `GET` | `/api/v1/projects/workspace-stats` | Access token (fresh) | Workspace counts: `open_task_count` and `ai_agent_count` cover the tasks and agents the caller may read in the projects they can see (an agent in several projects counts once); `team_member_count` is every user. |
| `GET` | `/api/v1/projects` | Access token (fresh) | List projects visible to the caller. `sort=group` orders them by group; `include=open_task_count` adds the number of open tasks. See [Project groups](#project-groups). |
| `POST` | `/api/v1/projects` | Access token (fresh) + `projects:create`, on the group when `project_group_id` is given | Create a new project, optionally in a group (`project_group_id`). An optional `settings` object is validated as on update; see [Project settings](#project-settings). |
| `GET` | `/api/v1/projects/:projectId` | Access token (fresh) + `projects:read` | Get project details. |
| `PATCH` | `/api/v1/projects/:projectId` | Access token (fresh) + `projects:write` | Update the project's `name`, `description`, `task_id_prefix` or `settings`. Omitted fields are left unchanged; an empty `description` clears it. A `settings` object replaces the stored one as a whole. Its `pages.hidden` key is validated (`400 PROJECT_SETTINGS_INVALID`); other keys are stored as sent. See [Project settings](#project-settings). |
| `DELETE` | `/api/v1/projects/:projectId` | Access token (fresh) + `projects:delete` | Delete a project. |
| `PUT` | `/api/v1/projects/:projectId/group` | Access token (fresh) + `projects:write` + `roles:assign` on every role in the project + `projects:create` on the target group | Move a project into a group, or out of its group. |
| `PUT` | `/api/v1/projects/:projectId/star` | Access token (fresh) + `projects:read` | Star or unstar a project for the caller, `{"starred": true}`. |
| `PUT` | `/api/v1/projects/:projectId/opened` | Access token (fresh) + `projects:read` | Record that the caller opened the project. No body. |
| `GET` | `/api/v1/project-groups` | Access token (fresh) | List the project groups visible to the caller. |
| `POST` | `/api/v1/project-groups` | Access token (fresh) + `project_groups:write` | Create a project group. |
| `PATCH` | `/api/v1/project-groups/:groupId` | Access token (fresh) + `project_groups:write` on the group | Rename a project group. |
| `DELETE` | `/api/v1/project-groups/:groupId` | Access token (fresh) + `project_groups:write` on the group | Delete a project group. Its projects stay, without a group. `409 PROJECT_GROUP_HAS_MEMBERS` while it has members. |
| `GET` | `/api/v1/project-groups/:groupId/members` | Access token (fresh) + `project_groups:read` on the group | List the members of a project group, cursor-paginated. |
| `PUT` | `/api/v1/project-groups/:groupId/members/:accountId` | Access token (fresh) + `project_groups:read` and `project_groups:write` on the group + `roles:assign` on `project_group/:groupId/role/:roleId` for each role added or removed | Add a member, replace their roles, or remove them with an empty `role_ids`. |
| `POST` | `/api/v1/projects/:projectId/exports` | Access token (fresh) + `project:export` | Queue an export of the project: tasks, task comments and activities as CSV files, and the documentation as Markdown files, zipped together. Answers `202` with the queued export; returns `409 PROJECT_EXPORT_IN_PROGRESS` while another is queued or running. See [Project Export Contracts](#project-export-contracts). |
| `GET` | `/api/v1/projects/:projectId/exports` | Access token (fresh) + `project:export` | List the project's exports, newest first, by page: `{items, page, page_size, total_count}` (`page` default 1, `page_size` default 20, max 100). |
| `GET` | `/api/v1/projects/:projectId/exports/:exportId` | Access token (fresh) + `project:export` | Get one export's status and file metadata. |
| `GET` | `/api/v1/projects/:projectId/exports/:exportId/download` | Access token (fresh) + `project:export` | Get a short-lived presigned URL for a completed export's zip. `409 PROJECT_EXPORT_NOT_READY` until it is `completed`; `410 PROJECT_EXPORT_EXPIRED` after the retention window. |
| `POST` | `/api/v1/imports/jira/preview` | Access token (fresh) + `projects:create` + `projects:import` | Connect to a Jira Cloud site with `site`, `email` and `api_token`, and describe the project `project_key`: name, issue types, statuses, the task prefix the new project would get, and the people who can be assigned issues there (`people`, at most 2000), each with the user the import would match by email. `people_unavailable` is set when Jira won't list them to this account. Creates nothing. See [Project Import Contracts](#project-import-contracts). |
| `POST` | `/api/v1/imports/jira` | Access token (fresh) + `projects:create` + `projects:import` | Create a new project from a Jira Cloud project and queue the import into it. Answers `202` with the queued import. |
| `GET` | `/api/v1/projects/:projectId/imports` | Access token (fresh) + `projects:read` | List the imports into the project, newest first: `{items}`. |
| `GET` | `/api/v1/projects/:projectId/imports/:importId` | Access token (fresh) + `projects:read` | Get one import's status, progress and report. |
| `POST` | `/api/v1/projects/:projectId/imports/:importId/retry` | Access token (fresh) + `projects:write` + `projects:import` | Queue a `failed` import again; it continues where it stopped. `409 PROJECT_IMPORT_NOT_RETRYABLE` otherwise. |
| `GET` | `/api/v1/projects/:projectId/members` | Access token (fresh) + `project.members:read` | List project members, cursor-paginated: `{items, page_size, next_cursor, total_count}` (`total_count` on the first page only, i.e. when no `cursor` is sent). Query: `page_size` (1-100, default 20), `cursor`, `search` (every word must match username, name or handle), `role_id`, `member_type` (`human`, `agent`, `service_account`), `ids` (up to 100 membership or account ids — a batch lookup). `roles` are the roles given in the project; `group_roles` (always present) are those held through the project's group. `role_id` matches both. |
| `POST` | `/api/v1/projects/:projectId/members` | Access token (fresh) + `project.members:write` | Add a user (`user_id`) or invite a global agent (`agent_id`) to a project with `role_ids` (at least one, else `400 ROLE_REQUIRED`; each role must be one the caller could grant). |
| `PATCH` | `/api/v1/projects/:projectId/members/:memberId` | Access token (fresh) + `project.members:write` | Update a member's `description`. Roles are changed with `PUT .../roles`. |
| `DELETE` | `/api/v1/projects/:projectId/members/:memberId` | Access token (fresh) + `project.members:write` | Remove a member from a project. `409 PROJECT_MEMBER_FROM_GROUP` for somebody who has a role through the project's group. |
| `POST` | `/api/v1/projects/:projectId/access-requests` | Access token (fresh) | Ask to be let into a project, with an optional `message` (at most 500 characters). Tells the members who may add members. Always answers `204`: also when the project does not exist, and when the caller is a member or has asked already, which both change nothing. |
| `GET` | `/api/v1/projects/:projectId/access-requests` | Access token (fresh) + `project.members:write` | List who asks to be let in, oldest first, at most 100: `{"items": [{user_id, username, full_name, avatar_thumb_url, message, created_at}]}`. To approve a request, add the person with `POST .../members`; that also tells them, as does letting them in through a project group. |
| `DELETE` | `/api/v1/projects/:projectId/access-requests/:userId` | Access token (fresh) + `project.members:write` | Decline a request and tell the person, without naming the project or who declined. `204` also when there is none. They may ask again. |
| `GET` | `/api/v1/projects/:projectId/members/:memberId/roles` | Access token (fresh) + `project.members:read` | The roles given to a member in the project, without those through its group. |
| `PUT` | `/api/v1/projects/:projectId/members/:memberId/roles` | Access token (fresh) + `roles:assign` on `project/:projectId/role/:roleId` for each role added or removed (no `project.members:write`) | Replace the member's roles in the project with `role_ids`. Roles held through the project's group do not change. |
| `GET` | `/api/v1/projects/:projectId/members/me/permissions` | Access token (fresh) | The caller's effective actions in the project and whether the caller is a member, `{"actions": [...], "member": bool}`. |
| `POST` | `/api/v1/projects/:projectId/members/me/permissions/check` | Access token (fresh) | Batch access probe for services/realtime. Body `{"checks": [{"action", "resource"}, ...]}` (1-200 pairs, each resource inside the project); returns `{"allowed": [bool, ...]}` in order, judged as the caller by the IAM engine. Gates nothing. |
| `GET` | `/api/v1/projects/:projectId/roles` | Access token (fresh) + `roles:read` | List the project's own roles (by name) followed by the platform roles already attached inside the project, cursor-paginated like `GET /admin/roles` (`cursor`, `page_size`, `search`, `ids`). |
| `POST` | `/api/v1/projects/:projectId/roles` | Access token (fresh) + `roles:write` | Create a role owned by the project, from a policy document. |
| `GET` | `/api/v1/projects/:projectId/roles/:roleId` | Access token (fresh) + `roles:read` | Get a project role. |
| `PUT` | `/api/v1/projects/:projectId/roles/:roleId` | Access token (fresh) + `roles:write` | Replace a project role's name, description and policy. |
| `DELETE` | `/api/v1/projects/:projectId/roles/:roleId` | Access token (fresh) + `roles:write` | Delete a project role. |
| `GET` | `/api/v1/projects/:projectId/task-types` | Access token (fresh) + `tasks:read` | List task type definitions. System types (`is_system = true`) are included in the response but are marked as non-editable. |
| `POST` | `/api/v1/projects/:projectId/task-types` | Access token (fresh) + `project.settings.task_types:write` | Create a task type (e.g. story, bug, chore). Cannot be used to create system types (Epic, Subtask) — returns `400 TASK_TYPE_SYSTEM_TYPE_NOT_ALLOWED`. |
| `PATCH` | `/api/v1/projects/:projectId/task-types/:typeId` | Access token (fresh) + `project.settings.task_types:write` | Update a task type. Returns `409 TASK_TYPE_IS_SYSTEM` if the target type is a system type. |
| `DELETE` | `/api/v1/projects/:projectId/task-types/:typeId` | Access token (fresh) + `project.settings.task_types:write` | Delete a task type. Returns `409 TASK_TYPE_IS_SYSTEM` if the target type is a system type, and `409 TASK_TYPE_IS_DEFAULT` if it is the project's default type. |
| `PUT` | `/api/v1/projects/:projectId/task-types/:typeId/set-default` | Access token (fresh) + `project.settings.task_types:write` | Make a task type the default that new tasks get, clearing the flag on the previous default. |
| `GET` | `/api/v1/projects/:projectId/task-statuses` | Access token (fresh) + `tasks:read` | List workflow statuses in board order. |
| `POST` | `/api/v1/projects/:projectId/task-statuses` | Access token (fresh) + `project.settings.task_statuses:write` | Create a workflow status. |
| `PATCH` | `/api/v1/projects/:projectId/task-statuses/:statusId` | Access token (fresh) + `project.settings.task_statuses:write` | Update a workflow status. |
| `DELETE` | `/api/v1/projects/:projectId/task-statuses/:statusId` | Access token (fresh) + `project.settings.task_statuses:write` | Delete a workflow status. Returns `409 TASK_STATUS_IS_DEFAULT` if it is the project's default status. |
| `PUT` | `/api/v1/projects/:projectId/task-statuses/:statusId/set-default` | Access token (fresh) + `project.settings.task_statuses:write` | Make a status the default that new tasks start in, clearing the flag on the previous default. |
| `GET` | `/api/v1/projects/:projectId/sprints` | Access token (fresh) + `sprints:read` | List sprints for a project, cursor-paginated: `{items, page_size, next_cursor, total_count}` (`cursor`, `page_size` ≤ 100). Filters: `status` (comma-separated `planned,active,completed`), `search` (name words), `ids` (≤ 100, batch lookup). `sort=name` (default, case-insensitive name) or `sort=recent` (last updated first). |
| `POST` | `/api/v1/projects/:projectId/sprints` | Access token (fresh) + `sprints:write` | Quick-create a sprint with a system-generated default name ("Sprint N"). No request body required. The sprint is created with `status = planned`. |
| `GET` | `/api/v1/projects/:projectId/sprints/:sprintId` | Access token (fresh) + `sprints:read` | Get sprint details (goal, dates, status). |
| `PATCH` | `/api/v1/projects/:projectId/sprints/:sprintId` | Access token (fresh) + `sprints:write` | Update sprint metadata (name, goal, start_date, end_date). Cannot be used to change `status`; use the dedicated lifecycle actions instead. |
| `DELETE` | `/api/v1/projects/:projectId/sprints/:sprintId` | Access token (fresh) + `sprints:write` | Delete a sprint, whatever its status. All its tasks go to no sprint, and each gets a `task.updated` activity with its `sprint` change, so "field changed: sprint" automations run for it. The change has the deleted sprint's name in `old_name`. |
| `POST` | `/api/v1/projects/:projectId/sprints/:sprintId/start` | Access token (fresh) + `sprints:write` | Start a planned sprint: set name, goal, start date, and due date, then transition `status` to `active`. Multiple sprints may be active simultaneously. Fails with `409 SPRINT_NOT_PLANNED` if the sprint is not in `planned` state. |
| `POST` | `/api/v1/projects/:projectId/sprints/:sprintId/complete` | Access token (fresh) + `sprints:write` | Complete an active sprint: transition `status` to `completed` and move all incomplete tasks to the specified sprint (or back to no-sprint if `move_to_sprint_id` is `null`). Fails with `409 SPRINT_NOT_ACTIVE` if the sprint is not in `active` state. |
| `GET` | `/api/v1/projects/:projectId/views?context=sprint&sprint_id=:sprintId` | Access token (fresh) + `views:read` | List saved view configurations. `context` must be `sprint`, `backlog`, or `timeline`; the `sprint` context requires `sprint_id`. |
| `POST` | `/api/v1/projects/:projectId/views?context=sprint&sprint_id=:sprintId` | Access token (fresh) + `views:write` | Create a saved view configuration. `context` must be `sprint`, `backlog`, or `timeline`; the `sprint` context requires `sprint_id`. Sprint creation seeds one Board and one Table view with `column_by = status`, the current sprint selected, and non-system task types. Project creation seeds one backlog Table view with `column_by = sprint` plus one timeline Gantt view filtered to Epics. `view_type` is `table`, `board`, `gantt`, `calendar`, `plugin` or `note`; the former name `roadmap` is still accepted for one release and stored as `gantt`. A `calendar` view lays tasks out on a grid of days (see [Calendar view](../architecture/interaction-views.md#calendar-view)). A `note` view holds documents instead of tasks (see [Note view](../architecture/interaction-views.md#note-view)). |
| `GET` | `/api/v1/projects/:projectId/views/:viewId` | Access token (fresh) + `views:read` | Get a single view configuration. |
| `PATCH` | `/api/v1/projects/:projectId/views/:viewId` | Access token (fresh) + `views:write` | Update a view's name or config. A note view keeps its type, and no other view can become one: `400 VIEW_NOTE_TYPE_CHANGE`. |
| `DELETE` | `/api/v1/projects/:projectId/views/:viewId` | Access token (fresh) + `views:write` | Delete a view. Fails with `409 VIEW_IS_LAST_VIEW` if it is the only remaining view. Deleting a note view soft-deletes its notes. |
| `PUT` | `/api/v1/projects/:projectId/views/positions?context=sprint&sprint_id=:sprintId` | Access token (fresh) + `sprints:write` | Reorder all views for the given context. `context` must be `sprint` (with `sprint_id`), `backlog`, or `timeline`. Body: `{ "view_ids": ["<uuid>", ...] }` — must include every view ID in the desired tab order. Returns `400 VIEW_REORDER_INVALID` if the list is missing or contains unknown IDs. |
| `GET` | `/api/v1/projects/:projectId/views/:viewId/task-positions` | Access token (fresh) + `tasks:read` | List manual task ordering positions within a view. |
| `PUT` | `/api/v1/projects/:projectId/views/:viewId/task-positions/:taskId` | Access token (fresh) + `tasks:write` | Set or update the manual position of a task within a view. |
| `PUT` | `/api/v1/projects/:projectId/views/:viewId/task-positions` | Access token (fresh) + `tasks:write` | Bulk-upsert manual positions of multiple tasks within a view. |
| `GET` | `/api/v1/projects/:projectId/tasks` | Access token (fresh) + `tasks:read` | List tasks through one shared endpoint. Supported filters include `sprint_id`, `sprint_ids`, `status_id`, `status_ids`, `assignee_id`, `assignee_ids`, `reporter_ids`, `task_type_ids`, and `parent_task_id`. `sprint_id=null` is still supported for unscheduled-only backlog queries. Timeline pages should use `task_type_ids` to request Epic tasks, and manual ordering should be read from `/views/:viewId/task-positions`. `include=assignees,reporter` embeds the people behind `assignee_ids` / `reporter_id` in each task as `assignees` / `reporter` (identity only: names, avatar, kind — no roles). `scheduled_from` / `scheduled_to` (inclusive `YYYY-MM-DD`) keep the tasks a calendar places on at least one day of that window, and `unscheduled=true` the tasks it places nowhere; `scheduled_by` (`start_and_due`, the default, `start_date` or `due_date`) picks the dates that place a task. `GET /tasks/count` takes the same filters and returns `{"total_count": n}`. |
| `POST` | `/api/v1/projects/:projectId/tasks` | Access token (fresh) + `tasks:write` | Create a task. |
| `GET` | `/api/v1/projects/:projectId/tasks/:taskId` | Access token (fresh) + `tasks:read` | Get task detail. |
| `PATCH` | `/api/v1/projects/:projectId/tasks/:taskId` | Access token (fresh) + `tasks:write` | Update a task. |
| `DELETE` | `/api/v1/projects/:projectId/tasks/:taskId` | Access token (fresh) + `tasks:delete` | Soft-delete a task. |
| `GET` | `/api/v1/projects/:projectId/task-links?link_type=blocks` | Access token (fresh) + `tasks:read` | List the project's task links of one `link_type` (`blocks`, `relates_to` or `duplicates`, required), oldest first, cursor-paginated: `{items, page_size, next_cursor}` (`cursor`, `page_size` ≤ 500, default 100). Each item is `{id, source_task_id, target_task_id, link_type, created_at}`. A link is listed only when both of its tasks are live and readable by the caller. Backs the Gantt view's dependency arrows. |
| `GET` | `/api/v1/projects/:projectId/custom-fields` | Access token (fresh) + `tasks:read` | List custom field definitions for a project. |
| `POST` | `/api/v1/projects/:projectId/custom-fields` | Access token (fresh) + `project.settings.custom_fields:write` | Create a custom field definition. |
| `GET` | `/api/v1/projects/:projectId/custom-fields/:fieldId` | Access token (fresh) + `tasks:read` | Get a custom field definition by ID. |
| `PATCH` | `/api/v1/projects/:projectId/custom-fields/:fieldId` | Access token (fresh) + `project.settings.custom_fields:write` | Update a custom field definition. |
| `DELETE` | `/api/v1/projects/:projectId/custom-fields/:fieldId` | Access token (fresh) + `project.settings.custom_fields:write` | Delete a custom field definition. |
| `GET` | `/api/v1/projects/:projectId/github` | Access token (fresh) + `projects:write` | Get the GitHub integration for a project (token presence only — the PAT value is never returned). Returns `404 GITHUB_INTEGRATION_NOT_FOUND` when no integration is configured. |
| `PUT` | `/api/v1/projects/:projectId/github/token` | Access token (fresh) + `projects:write` | Validate and store (or replace) a GitHub personal access token. The token is validated against the GitHub API before being encrypted at rest. Returns `422 GITHUB_INVALID_TOKEN` if the token is rejected. |
| `DELETE` | `/api/v1/projects/:projectId/github/token` | Access token (fresh) + `projects:write` | Remove the stored GitHub integration and delete all linked repositories and their webhooks. |
| `GET` | `/api/v1/projects/:projectId/github/repositories` | Access token (fresh) + `projects:write` | List all repositories accessible with the project's GitHub PAT. Proxies the GitHub API. |
| `GET` | `/api/v1/projects/:projectId/github/linked-repositories` | Access token (fresh) + `projects:write` | List the repositories currently linked to the project. |
| `POST` | `/api/v1/projects/:projectId/github/linked-repositories` | Access token (fresh) + `projects:write` | Link a repository to the project. Automatically registers a webhook on the GitHub repository using the `PUBLIC_URL` base. |
| `DELETE` | `/api/v1/projects/:projectId/github/linked-repositories/:repoId` | Access token (fresh) + `projects:write` | Unlink a specific linked repository from the project and delete its webhook. |
| `GET` | `/api/v1/projects/:projectId/tasks/:taskId/github/pull-requests` | Access token (fresh) + `tasks:read` | List pull requests linked to a task. |
| `POST` | `/api/v1/projects/:projectId/tasks/:taskId/github/pull-requests` | Access token (fresh) + `tasks:write` | Link a pull request to a task by PR number. Fetches and caches the PR metadata from GitHub. |
| `DELETE` | `/api/v1/projects/:projectId/tasks/:taskId/github/pull-requests/:prId` | Access token (fresh) + `tasks:write` | Unlink a pull request from a task. |
| `POST` | `/api/v1/projects/:projectId/tasks/:taskId/github/branches` | Access token (fresh) + `tasks:write` | Create a new git branch in the linked repository from an optional source branch (defaults to `default_branch`). |
| `POST` | `/api/v1/github/webhook` | No (HMAC signature verified) | Receive GitHub webhook events (push, pull_request, check_run, etc.). Signature is verified with the per-repo HMAC-SHA256 secret. Always responds `204`. |

**Blocking links.** A `blocks` link that would close a loop (A blocks B … blocks A) is refused with `409 TASK_LINK_CYCLE`; the check runs under a per-project lock, so concurrent requests cannot form a cycle together. When the project setting `settings.enforce_blocking_links` is `true` (off by default), moving a task into a done-category status while a task that blocks it is still open is refused with `409 TASK_BLOCKED_BY_OPEN_TASKS`, and `error_details.blocking_task_numbers` lists the open blockers (for example `"12,15"`). The check sits in the task update path, so it applies equally to the API, the board, automations and MCP. Other status moves are never checked.

> **"fresh" access token**: an access token whose `must_change_password` claim is `false`. If the claim is `true`, the request is rejected with `403 AUTH_PASSWORD_CHANGE_REQUIRED` and the user must call `PATCH /api/v1/users/me/password` first.

## Current Request and Response Contracts

### `POST /api/v1/auth/login`

Function:

- authenticate a user with username and password;
- set access and refresh tokens as HttpOnly cookies;
- the access token embeds `must_change_password` in the JWT payload so clients can prompt immediately on login.

Request body:

```json
{
  "username": "alice",
  "password": "secret123",
  "remember_me": false
}
```

Success response:

```json
{
  "success": true,
  "data": {
    "message": "logged in"
  },
  "request_id": "..."
}
```

### `POST /api/v1/auth/refresh`

Function:

- read refresh token from HttpOnly cookie;
- issue a rotated access and refresh token pair as HttpOnly cookies.

Request body: (empty - token read from cookie)

Success response:

```json
{
  "success": true,
  "data": {
    "message": "token refreshed"
  },
  "request_id": "..."
}
```

### `POST /api/v1/auth/logout`

Function:

- revoke the authenticated token identified by the current JWT claims;
- terminate the current logical session.

Headers:

```text
Authorization: Bearer <access-token>
```

Success response:

```json
{
  "success": true,
  "data": {
    "message": "logged out"
  },
  "request_id": "..."
}
```

### `GET /api/v1/users/me`

Function:

- read the profile of the authenticated user;
- resolve the user from the JWT subject claim.

Success response data:

```json
{
  "id": "uuid",
  "username": "alice",
  "full_name": "Alice",
  "role": "USER",
  "must_change_password": false,
  "created_at": "2026-03-24T00:00:00Z"
}
```

### `PATCH /api/v1/users/me`

Function:

- update mutable user profile fields;
- current implementation supports `full_name` only.

Request body:

```json
{
  "full_name": "Updated Name"
}
```

### `PATCH /api/v1/users/me/password`

Function:

- change the authenticated user's own password;
- verify `current_password` against the stored bcrypt hash;
- set the new password and clear `must_change_password`;
- revoke the current session (the user must re-authenticate with the new password).

This endpoint is explicitly **not** gated by the `RequireFreshPassword` middleware, so users with `must_change_password = true` can reach it to fulfil the force-change requirement.

Request body:

```json
{
  "current_password": "old-password",
  "new_password": "new-password-min-8"
}
```

Success response: `204 No Content`

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `USER_INVALID_CURRENT_PASSWORD` | 422 | Supplied `current_password` does not match the stored hash. |

### `GET /api/v1/users/me/global-permissions`

Function:

- return the authenticated caller's effective platform-level IAM actions, exactly what the authorizer would allow them on the platform roots (`user/*`, `role/*`, `settings`, ...);
- the list is not padded with defaults keyed on a role name, so the UI never offers what the API would refuse.

Success response:

```json
{
  "success": true,
  "data": {
    "actions": [
      "users:read",
      "roles:read"
    ]
  },
  "request_id": "..."
}
```

See [roles-and-policies.md](roles-and-policies.md#my-permissions) for the project and agent variants.

## Implemented Administration API

### `GET /api/v1/admin/users`

Function:

- list all non-deleted users sorted by name (full name, falling back to username), optionally narrowed by `search` and `role`;
- paginated via `page` and `page_size` query parameters.

Query parameters:

| Parameter | Default | Description |
|---|---|---|
| `page` | `1` | 1-based page number |
| `page_size` | `20` | Items per page (max 100) |
| `search` | _(none)_ | Case-insensitive; split on whitespace and every word must appear in the username, full name or email. `%` and `_` match literally. |
| `role` | _(none)_ | Exact name of a platform role attached to the user |

`total` counts the users matching the filters, not all users.

Success response data:

```json
{
  "items": [
    {
      "id": "uuid",
      "username": "alice",
      "full_name": "Alice",
      "role": "USER",
      "must_change_password": true,
      "created_at": "2026-03-24T00:00:00Z"
    }
  ],
  "total": 1,
  "page": 1,
  "page_size": 20
}
```

### `POST /api/v1/admin/users`

Function:

- create a new user account with the default role (see `PUT /api/v1/admin/roles/:roleId/default`; `USER` until another role is made the default);
- return `409 ROLE_NO_DEFAULT` if no role is the default, rather than guessing one;
- hash password before persistence;
- set `must_change_password = true` so the user is required to change their password on first login.

Assigning a role is a separate privilege (`roles:assign`) with its own route, so this body has no `role`: sending one is rejected with `400`. The account always starts with the default role, whatever the caller may assign. To give it another role, create the account and then call `PUT /api/v1/admin/users/:userId/roles`.

Request body:

```json
{
  "username": "alice",
  "password": "secret123",
  "full_name": "Alice"
}
```

Success response: `201 Created` with user response data (see `GET /api/v1/users/me` shape).

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `USER_USERNAME_TAKEN` | 409 | Username already in use. |

### `GET /api/v1/admin/users/:userId`

Function:

- get a user profile by UUID;
- returns full user data including `must_change_password` flag.

### `PATCH /api/v1/admin/users/:userId`

Function:

- update a user's profile: `full_name` and `email`;
- a user's role is not part of the profile — a `role` in the body is rejected with `400`; change it with `PUT /api/v1/admin/users/:userId/roles`, which requires `roles:assign`.

Request body:

```json
{
  "full_name": "New Name"
}
```

### `PATCH /api/v1/admin/users/:userId/password`

Function:

- reset a user's password without knowing the current password (admin privilege);
- set `must_change_password = true` so the user is forced to set a personal password on next login.

Request body:

```json
{
  "new_password": "new-password-min-8"
}
```

Success response: `204 No Content`

### `DELETE /api/v1/admin/users/:userId`

Function:

- soft-delete a user account (sets `deleted_at`);
- restricted to callers holding the `users:delete` action.

Success response: `204 No Content`

### Roles and role assignment

Roles are IAM policy documents. The endpoints below are summarized here and specified in full in [roles-and-policies.md](roles-and-policies.md) (request and response bodies, project roles, validate/simulate, error codes).

### `GET /api/v1/admin/roles`

- list platform roles, cursor-paginated (`{items, page_size, next_cursor, total_count}`; `cursor`, or `page` for numbered paging (then `page` is echoed and `next_cursor` is null), `page_size` ≤ 100, `search` over name and description, `ids` ≤ 100 for batch lookup), sorted by name; each carries its `policy` document (`{"version": ..., "statements": [...]}`), `is_system`, `is_default` and `attachment_count`.

### `POST /api/v1/admin/roles` and `PUT /api/v1/admin/roles/:roleId`

Request body:

```json
{
  "name": "Security admin",
  "description": "Reads roles and deletes users",
  "policy": {
    "version": "2026-10-01",
    "statements": [
      { "effect": "Allow", "actions": ["roles:read", "users:delete"], "resources": ["role/*", "user/*"] }
    ]
  }
}
```

- the policy is validated against the action registry and the attribute schema; a role owned by a project may only name resources inside that project (`project/<id>` and below); problems return `422 ROLE_POLICY_INVALID` with `issues: [{ "path", "message" }]`;
- the caller may only save a policy that grants what they hold themselves (`403 FORBIDDEN` otherwise).

### `DELETE /api/v1/admin/roles/:roleId`

- removes the role together with its attachments;
- `409 ROLE_IS_DEFAULT` for the default role (new users and global agents start with it; make another role the default first);
- `409 ROLE_IS_SYSTEM` for system roles (they can be edited, not deleted);
- `409 ROLE_USED_BY_PROJECT_GROUP` while a member of a project group holds the role;
- `409 ROLE_LAST_FULL_ACCESS` if it would leave no platform-wide `*` on `*` assignment.

### `PUT /api/v1/admin/roles/:roleId/default`

- makes the role the default: the one every new user and every new global agent starts with;
- clears the flag on the previous default in the same transaction, so exactly one role is the default at any moment (a partial unique index on `roles.is_default` enforces it);
- existing users and agents keep the roles they have;
- no request body. `200 OK` with the role; `404 ROLE_NOT_FOUND` if it does not exist or is project-owned.

### `PUT /api/v1/admin/users/:userId/roles`

- replaces the user's platform-wide roles (a user may hold several);
- requires `roles:assign` on `role/:roleId` for each role added to or removed from the user (like `iam:PassRole`: the caller need not hold what the role grants). It is a privilege separate from `users:write`: no other route changes a user's roles;
- unchanged roles need no permission; an unknown id is answered with `422`.

Request body:

```json
{
  "role_ids": [
    "uuid"
  ]
}
```

### `PUT /api/v1/admin/agents/:agentId/roles`

- replaces a global agent's platform-wide roles;
- requires `agents:write` on the agent and `roles:assign` on `role/:roleId` for each role added or removed;
- the only route that sets an agent's roles: `POST /api/v1/admin/agents` and `PATCH /api/v1/admin/agents/:agentId` take no role. Creating one needs the caller to hold, or be able to assign, the default role. A new global agent starts with the default role, or none when none is the default (creating an agent never fails for lack of one);
- same body as for users. Detach everything with `{"role_ids": []}`.

## Project Groups

A project group is a name that projects are filed under. A project is in at most one group, and only the members of a group get access through it. See [project groups](../architecture/project-groups.md).

### `GET /api/v1/project-groups`

Every group visible to the caller, by name. There are no pages.

```json
{
  "success": true,
  "data": {
    "items": [
      {
        "id": "uuid",
        "name": "Aurora Health",
        "project_count": 3,
        "actions": ["project_groups:read", "project_groups:write", "projects:create", "roles:assign"]
      }
    ]
  },
  "request_id": "..."
}
```

- `project_count` counts only projects the caller can see.
- `actions` lists what the caller may do with this group, any of the four above. `roles:assign` means that there is at least one role they may give in it; which ones is decided for each role when the members are changed. The three others make a group visible, `roles:assign` does not. `GET /users/me/global-permissions` cannot show a right on a single group.

`POST` (201) and `PATCH` (200) take `{"name": "Aurora Health"}` and answer with one such object. The name is trimmed and must have 1 to 100 characters. Two groups may have the same name. `DELETE` answers 204, or `409 PROJECT_GROUP_HAS_MEMBERS` while the group has members.

### `GET /api/v1/project-groups/:groupId/members`

The people, agents and service accounts who have access through the group. Query: `page_size` (1 to 100, default 20), `cursor`, `search` (name, username or handle). `next_cursor` is `null` on the last page. There is no `total_count`.

```json
{
  "success": true,
  "data": {
    "items": [
      {
        "account_id": "uuid",
        "type": "human",
        "name": "Nora Lind",
        "username": "nora",
        "roles": [{ "id": "uuid", "name": "Project Viewer" }],
        "limited_by_allowlist": false,
        "deleted": false
      }
    ],
    "next_cursor": null
  },
  "request_id": "..."
}
```

- `type` is `human`, `agent` or `service_account`.
- `username` is the login name of a person, the handle of an agent, and empty for a service account.
- `limited_by_allowlist` is true when an agent's allow-list keeps it out of at least one project that is in the group now.
- `deleted` is true for a deleted user. They stay in the list, without access, until taken out with `role_ids: []`, the only change accepted for them, and do not become members of projects that come into the group later. Deleted agents and service accounts leave their groups.

### `PUT /api/v1/project-groups/:groupId/members/:accountId`

```json
{ "role_ids": ["uuid"] }
```

Replaces the roles the account has in the group, and adds the account when it is not a member yet. Answers with the member. `[]` removes the member and answers 204, also when there was none; there is no `DELETE` route. A missing or `null` `role_ids` answers `400`, so a forgotten field takes nobody's access away.

Errors: `404 PROJECT_GROUP_NOT_FOUND`; `404 USER_NOT_FOUND` for an unknown or deleted account of any type; `409 PROJECT_AGENT_NOT_INVITABLE` for an agent that belongs to one project; `422 ROLE_NOT_ATTACHABLE` for a role that is unknown or belongs to a project.

### Projects in groups

- Every project carries `project_group_id`, or `null`. The name comes only from `GET /project-groups`.
- `GET /api/v1/projects?sort=group` lists projects in groups first, by group name and then project name, and projects without a group last. The groups come in the order of `GET /project-groups`. Without `sort` the order is unchanged. Unknown values of `sort` and `include` are ignored.
- `include=open_task_count` adds the number of tasks whose status is not in a done category. The field is left out for a project whose tasks the caller may not all read.

### `PUT /api/v1/projects/:projectId/group`

```json
{ "project_group_id": "uuid" }
```

`null` takes the project out of its group. Answers with the project. Permissions are checked before the group is looked up, so someone without rights gets `403` for an unknown group too.

### `GET /api/v1/users/me/project-shortlist`

`{"starred": [project, ...], "recent": [project, ...]}`. `starred` is ordered by name. `recent` holds at most three other projects, last opened first. A project the caller can no longer see is left out. Accepts `include=open_task_count` like the project list.

## Project Export Contracts

Exporting a project is asynchronous so a large project never holds an HTTP request open or makes the web app loop over the task API:

1. `POST .../exports` records a `pending` export and appends a message to the `paca.project_exports` Valkey stream, then returns `202`.
2. `worker.ProjectExportConsumer` (a stream consumer inside the API service) claims the export (`processing`), reads every task with the keyset cursor, builds the zip, uploads it to object storage (RustFS or S3, the same bucket attachments use) and marks it `completed` — or `failed`.
3. The client polls `GET .../exports` until the export settles, then calls `GET .../exports/:exportId/download` for a presigned URL (valid for 10 minutes, `Content-Disposition: attachment`).

All four routes require the dedicated `project:export` action, including list/get/download: an export is the whole project in one file, so it is not implied by `tasks:read`. By design it is not narrowed by any `Deny` statements or conditions: the archive always holds every task, comment, activity and document of the project, so `project:export` is equivalent to full read of the project (see [Project export](../guides/iam-authorization.md#project-export)). The project `Admin` role holds it through `*`; grant it to other roles by adding `project:export` to their policy.

Only one export per project may be queued or running at a time. Files are kept for 7 days (`expires_at`), after which the consumer's hourly sweep deletes the object and the row; a failed export is kept (without a file) for the same 7 days so the failure stays visible, then swept too. Requests are serialized per project, so concurrent requests cannot queue two exports. An export stuck `pending`/`processing` for 30 minutes (its worker died) is failed by the same sweep and stops blocking new requests.

### Export response

```json
{
  "id": "0b1c...",
  "project_id": "7d2e...",
  "requested_by": "a3f4...",
  "kind": "project_archive",
  "status": "completed",
  "file_name": "Paca-export-2026-10-03.zip",
  "file_size": 18234,
  "row_count": 120,
  "created_at": "2026-10-03T10:00:00Z",
  "completed_at": "2026-10-03T10:00:05Z",
  "expires_at": "2026-10-10T10:00:05Z",
  "expired": false
}
```

`status` is one of `pending`, `processing`, `completed`, `failed`. A `failed` export carries a generic `error_message`; the underlying cause is only logged server-side. The storage key is never exposed.

### Archive contents

`<project>-export-<date>.zip` contains:

| Entry | Contents |
| --- | --- |
| `tasks.csv` | One row per task, oldest first. |
| `task-comments.csv` | Every task comment, newest first: `Task ID`, `Task Title`, `Author`, `Origin`, `Comment` (plain text), `Created At`, `Edited At`. |
| `task-activities.csv` | Every other task activity (status changes, field edits, assignments, ...), newest first: `Task ID`, `Task Title`, `Event` (the event topic, e.g. `task.updated`), `Actor`, `Origin`, `Details`, `Created At`. `Details` is the entry's own JSON as stored; its shape depends on the event. |
| `docs/**.md` | Each document as a Markdown file, in the same folder tree as in the app, starting with a `# <title>` heading. |

Comments and activities of a since-deleted task keep their title but have an empty `Task ID`. Task comments and activities are exported; doc comments are not.

#### `tasks.csv`

Columns: `ID` (e.g. `PAC-12`), `Title`, `Description` (plain text), `Type`, `Status`, `Status Category`, `Sprint`, `Parent` (parent task's ID), `Assignees`, `Reporter`, `Priority`, `Story Points`, `Start Date`, `Due Date`, `Tags`, `Created At`, `Updated At`, then one column per custom field (its display name). IDs are resolved to names; multi-valued cells are joined with `; `.

#### CSV conventions

All three CSVs are UTF-8 with a BOM (so Excel opens them correctly). Cells beginning with `=`, `+`, `-`, `@`, tab or CR are prefixed with `'` so spreadsheet apps cannot evaluate user-controlled text as a formula.

#### Markdown conversion

Documents are stored as BlockNote JSON and converted to Markdown by [`github.com/Paca-AI/go-blocknote2md`](https://github.com/Paca-AI/go-blocknote2md), a Go port of BlockNote's own `blocksToMarkdownLossy`. The output is byte-identical to what the editor's "Copy as Markdown" produces, so BlockNote's quirks are intentional: ordinary text is not escaped (except `|` in table cells, see below), bullets use `*`, lists with paragraphs are loose, tables get an empty header row unless they have header rows/columns, image captions become a separate paragraph, and mentions export as their plain name. The library's README describes how that equivalence is verified against the real BlockNote.

The one difference is a `|` in a table cell's text, link text or mention, which is exported as `\|`. BlockNote leaves it bare, which ends the cell: the table gains a column, and importing the file back drops the last one.

The converter is given the app's public URL (`PUBLIC_URL`) so annotation cards export as a working link. Folder and document titles are sanitized into path segments (no separators or `..`) and de-duplicated, so an extracted archive can never write outside its own folder.

When the web app upgrades BlockNote or its Markdown dependencies, upgrade the library's pinned versions with it (see its README, "Pinned versions").


## Project Import Contracts

An import reads a project from another tool into a **new** Paca project. Jira Cloud is the only source so far: an Atlassian account's email address and an [API token](https://id.atlassian.com/manage-profile/security/api-tokens), classic or with scopes, are enough.

1. `POST /imports/jira` checks the credentials and the project, creates the project (named after the Jira project unless `name` is given, with the Jira key as task prefix unless `task_id_prefix` is given), records a `pending` import with the credentials encrypted, appends a message to the `paca.project_imports` Valkey stream and returns `202`.
2. `worker.ProjectImportConsumer` claims the import (`processing`) and runs it in phases, saving its progress after each step: `schema` (statuses and task types), `listing` (every issue, each given its task id), `issues` (tasks, comments, attachments and sprints, up to 100 issues per transaction, fewer once 256 MiB of attachments are copied), `relations` (parents and links), then `done`.
3. The client polls `GET .../imports/:importId` until the import settles.

What is imported:

- **Issues** become tasks with the same number (`OPS-12` is task 12; a number a task made in the project meanwhile already has is replaced by a new one, `issue_renumbered`), title, description, type, status, priority (as importance), assignee, reporter, labels (as tags), story points, start and due dates, sprint, parent and links. Created and updated times are Jira's. Rich text goes through the Atlassian Document Format converter.
- **Comments** keep their author and times. Comments restricted to a group or role, and internal service desk notes, are left out.
- **Statuses and types** map by name onto the project's own (`To Do` is `Todo`); the others are created. Jira's epics become Paca epics.
- **People** are matched to Paca users: first by the `people` map in the request (Jira account id to user id), then by email address where Jira shows it. Matched users are added to the project with the `Editor` role. The others are listed in the report; their assignments are left empty and their comments are posted by whoever started the import, starting with their name.
- **Attachments** are copied to the file storage and attached to their task, with their name, author and time. Images and files shown in a description or comment point at the copies. Files over 5 GiB, and those Jira will not give out, are left out and counted in the report.
- **Custom fields** are created when the first issue with a value for them is read, so fields the project never uses are not. Text, paragraph, URL, number, date, select, cascading select (`Parent / Child`), multi-select, checkboxes, labels, people, group, project, version and team fields are imported, and so are Jira's own components, fix versions, affects versions, resolution and environment. Select options are added as they come up. Dates lose their time and rich text becomes Markdown (`field_simplified`); a value with no matching type, such as an SLA, is left out (`field_skipped`).
- **Counted in the report, not imported:** estimates and logged work, watchers, votes, security levels and issue restrictions (the task is visible to the whole project), and every sprint of an issue but the current one.
- **Not read at all:** change history, web links, linked branches and pull requests, boards, filters, workflows and automation rules, and Confluence.

The [import guide](../guides/import-from-jira.md) says the same for the people who run an import.

Imported tasks and comments are written directly, not through the task service, so no notification, plugin event or automation fires for them.

An import whose worker stops is handed back (`pending`) and picked up again; one that makes no progress for 15 minutes is queued again by the consumer's sweep. A failed import keeps its credentials so it can be retried; they are deleted when it completes. Imports need `ENCRYPTION_KEY`: without it they answer `503 PROJECT_IMPORT_UNAVAILABLE`.

Errors from Jira answer `422` with `IMPORT_SOURCE_INVALID` (not a Jira Cloud site, or no email or token), `IMPORT_SOURCE_UNAUTHORIZED` (credentials refused, or no access to the project) or `IMPORT_SOURCE_NOT_FOUND` (no such project key), and `502 IMPORT_SOURCE_UNAVAILABLE` when Jira cannot be reached.

### Import response

```json
{
  "id": "4c5d...",
  "project_id": "7d2e...",
  "requested_by": "a3f4...",
  "source": "jira",
  "source_site": "acme.atlassian.net",
  "source_key": "OPS",
  "status": "completed",
  "phase": "done",
  "progress": {"issues_total": 120, "issues_done": 120, "comments": 340, "sprints": 6, "links": 41, "attachments": 58, "fields": 7, "members": 5},
  "report": {
    "notes": [
      {"code": "restricted_comment", "count": 2},
      {"code": "link_outside_project", "detail": "Blocks", "count": 3},
      {"code": "content_simplified", "detail": "layoutSection", "count": 1}
    ],
    "unmatched_people": [{"account_id": "5b10...", "name": "Cy Twombly"}]
  },
  "created_at": "2026-12-20T10:00:00Z",
  "updated_at": "2026-12-20T10:04:12Z",
  "completed_at": "2026-12-20T10:04:12Z"
}
```

`status` is one of `pending`, `processing`, `completed`, `failed`. A `failed` import carries an `error_message` that says what to do next; the underlying cause is only logged. The credentials are never returned. Note codes: `content_unsupported`, `content_simplified`, `content_unresolved`, `restricted_comment`, `issue_unavailable`, `issue_failed`, `issue_renumbered`, `link_outside_project`, `parent_outside_project`, `epic_parent_dropped`, `link_type_mapped`, `attachment_too_large`, `attachment_unavailable`, `attachments_skipped`, `field_skipped`, `field_simplified`, `story_points_rounded`, `earlier_sprints`, `security_dropped`, `time_tracking_skipped`, `watchers_skipped`, `votes_skipped`.

## Sprint Lifecycle Contracts

### `POST /api/v1/projects/:projectId/sprints` (quick create)

Function:

- create a new sprint with a system-generated default name ("Sprint N" where N is the next sprint number for the project);
- set `status = planned`;
- no request body required.

Request body: (empty)

Success response: `201 Created`

```json
{
  "success": true,
  "data": {
    "id": "uuid",
    "project_id": "uuid",
    "name": "Sprint 1",
    "goal": null,
    "start_date": null,
    "end_date": null,
    "status": "planned",
    "created_at": "2026-04-13T00:00:00Z"
  },
  "request_id": "..."
}
```

### `POST /api/v1/projects/:projectId/sprints/:sprintId/start`

Function:

- transition a `planned` sprint to `active`;
- accept name, goal, start date, and due date to set or confirm before starting;
- multiple sprints may be active simultaneously within the same project.

Request body:

```json
{
  "name": "Sprint 1",
  "goal": "Ship the login flow",
  "start_date": "2026-04-14",
  "end_date": "2026-04-27"
}
```

All fields are optional. Fields omitted from the body retain their current values.

Success response: `200 OK`

```json
{
  "success": true,
  "data": {
    "id": "uuid",
    "project_id": "uuid",
    "name": "Sprint 1",
    "goal": "Ship the login flow",
    "start_date": "2026-04-14",
    "end_date": "2026-04-27",
    "status": "active",
    "created_at": "2026-04-13T00:00:00Z"
  },
  "request_id": "..."
}
```

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `SPRINT_NOT_PLANNED` | 409 | The sprint is not in `planned` state and cannot be started. |

### `POST /api/v1/projects/:projectId/sprints/:sprintId/complete`

Function:

- transition an `active` sprint to `completed`;
- move all tasks in this sprint whose status category is not `done` to the sprint identified by `move_to_sprint_id`, or to no sprint if `move_to_sprint_id` is `null`;
- tasks whose status category is `done` remain on the completed sprint for record-keeping;
- each moved task gets a `task.updated` activity with its `sprint` change, as if it was moved on its own, so "field changed: sprint" automations run for it (not when an automation completed the sprint).

Request body:

```json
{
  "move_to_sprint_id": "uuid-or-null"
}
```

`move_to_sprint_id` is required. Pass `null` to return incomplete tasks to the product backlog (no sprint assigned).

Success response: `200 OK`

```json
{
  "success": true,
  "data": {
    "id": "uuid",
    "project_id": "uuid",
    "name": "Sprint 1",
    "status": "completed",
    "moved_task_count": 3,
    "move_to_sprint_id": "uuid-or-null"
  },
  "request_id": "..."
}
```

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `SPRINT_NOT_ACTIVE` | 409 | The sprint is not in `active` state and cannot be completed. |
| `SPRINT_MOVE_TARGET_NOT_FOUND` | 404 | The `move_to_sprint_id` does not refer to a valid sprint in this project. |
| `SPRINT_MOVE_TARGET_COMPLETED` | 409 | The target sprint is already `completed` and cannot receive new tasks. |

---

## Sprint View Contracts

Plugin view config identifier note:

- In view `config`, `plugin_manifest_id` is the canonical plugin identifier for
  `view_type = "plugin"`; it uses the manifest reverse-DNS format (for example
  `com.paca.checklist`).
- `plugin_component` identifies the frontend component export to render.
- This is distinct from plugin-extension-settings APIs where `plugin_id` means
  the plugin UUID.

### `GET /api/v1/projects/:projectId/sprints/:sprintId/views`

Function:

- list all saved view configurations for the sprint ordered by `position`;
- sprint creation automatically seeds a Board view (position 0) and a Table view (position 1).

Success response data:

```json
{
  "items": [
    {
      "id": "uuid",
      "sprint_id": "uuid",
      "name": "Board",
      "view_type": "board",
      "position": 0,
      "config": {},
      "created_at": "2026-03-24T00:00:00Z",
      "updated_at": "2026-03-24T00:00:00Z"
    }
  ]
}
```

### `POST /api/v1/projects/:projectId/sprints/:sprintId/views`

Function:

- create a new sprint view;
- `view_type` must be one of `board`, `table`, `gantt`, `calendar`, `plugin`, or `note` (`roadmap`, the former name of `gantt`, is still accepted for one release);
- `position` defaults to the next available slot.

Request body:

```json
{
  "name": "My Kanban",
  "view_type": "board",
  "position": 2,
  "config": {
    "column_by": "status",
    "sort_by": "manual"
  }
}
```

Success response: `201 Created` with view data.

### `GET /api/v1/projects/:projectId/sprints/:sprintId/views/:viewId`

Function:

- get a sprint view by ID including its full `config` map.

### `PATCH /api/v1/projects/:projectId/sprints/:sprintId/views/:viewId`

Function:

- update a sprint view's `name`, `position`, or `config`;
- only supplied fields are changed.

Request body:

```json
{
  "name": "Renamed Board",
  "config": {
    "sort_by": "manual"
  }
}
```

Success response: `200 OK` with updated view data.

### `DELETE /api/v1/projects/:projectId/sprints/:sprintId/views/:viewId`

Function:

- delete a sprint view;
- returns `409 VIEW_IS_LAST_VIEW` if this is the only remaining view on the sprint.

Success response: `204 No Content`

### `GET /api/v1/projects/:projectId/sprints/:sprintId/views/:viewId/task-positions`

Function:

- return the manual task ordering positions stored for this view;
- positions are scoped per `group_key` (e.g. a status column ID) and ordered by `position`.

Success response data:

```json
{
  "items": [
    {
      "view_id": "uuid",
      "task_id": "uuid",
      "group_key": "status-uuid",
      "position": 0
    }
  ]
}
```

### `PUT /api/v1/projects/:projectId/sprints/:sprintId/views/:viewId/task-positions/:taskId`

Function:

- upsert the manual position of a task within a view;
- used when `sort_by` is `"manual"` and the user reorders tasks via drag-and-drop.

Request body:

```json
{
  "group_key": "status-uuid",
  "position": 2
}
```

Success response: `204 No Content`

---

## Product Backlog View Contracts

Product-backlog views are identical in structure to sprint views, but they are scoped to a project rather than a sprint. The `sprint_id` field is omitted (or `null`) in all responses; `project_id` is always present.

### `GET /api/v1/projects/:projectId/product-backlog/views`

Function:

- list all saved view configurations for the product backlog ordered by `position`;
- project creation automatically seeds a Table view (position 0, `config.column_by = "sprint"`) as the default, and a Board view (position 1).

Success response data:

```json
{
  "items": [
    {
      "id": "uuid",
      "project_id": "uuid",
      "name": "Board",
      "view_type": "board",
      "position": 0,
      "config": {},
      "created_at": "2026-03-24T00:00:00Z",
      "updated_at": "2026-03-24T00:00:00Z"
    }
  ]
}
```

### `POST /api/v1/projects/:projectId/product-backlog/views`

Function:

- create a new product-backlog view;
- `view_type` must be one of `board`, `table`, `gantt`, `calendar`, `plugin`, or `note` (`roadmap`, the former name of `gantt`, is still accepted for one release);
- `position` defaults to the next available slot.

Request body:

```json
{
  "name": "My Table",
  "view_type": "table",
  "position": 2,
  "config": {
    "sort_by": "manual"
  }
}
```

Success response: `201 Created` with view data.

### `GET /api/v1/projects/:projectId/product-backlog/views/:viewId`

Function:

- get a product-backlog view by ID including its full `config` map.

### `PATCH /api/v1/projects/:projectId/product-backlog/views/:viewId`

Function:

- update a product-backlog view's `name`, `position`, or `config`;
- only supplied fields are changed.

Request body:

```json
{
  "name": "Renamed Board",
  "config": {
    "sort_by": "manual"
  }
}
```

Success response: `200 OK` with updated view data.

### `DELETE /api/v1/projects/:projectId/product-backlog/views/:viewId`

Function:

- delete a product-backlog view;
- returns `409 VIEW_IS_LAST_VIEW` if this is the only remaining view on the project's backlog.

Success response: `204 No Content`

### `GET /api/v1/projects/:projectId/product-backlog/views/:viewId/task-positions`

Function:

- return the manual task ordering positions stored for this view;
- positions are scoped per `group_key` (e.g. a status column ID) and ordered by `position`.

Success response data:

```json
{
  "items": [
    {
      "view_id": "uuid",
      "task_id": "uuid",
      "group_key": "status-uuid",
      "position": 0
    }
  ]
}
```

### `PUT /api/v1/projects/:projectId/product-backlog/views/:viewId/task-positions/:taskId`

Function:

- upsert the manual position of a task within a product-backlog view;
- used when `sort_by` is `"manual"` and the user reorders tasks via drag-and-drop.

Request body:

```json
{
  "group_key": "status-uuid",
  "position": 2
}
```

Success response: `204 No Content`

---

## Timeline View Contracts

The Timeline interaction surfaces **Epics only** — tasks whose type has `is_system = true AND name = 'Epic'`. Timeline views are stored in `sprint_views` with `view_context = 'timeline'` and `sprint_id = NULL`. The API surface mirrors the Product Backlog contracts.

### `GET /api/v1/projects/:projectId/timeline`

Function:

- list Epics for a project (tasks whose type has `is_system = true AND name = 'Epic'`);
- supports `status_id`, `assignee_id`, and `view_id` query parameters;
- when `view_id` is supplied, each task includes its manual `view_position` and `view_group_key`.

Success response data: same envelope as the product-backlog task list.

### `GET /api/v1/projects/:projectId/timeline/views`

Function:

- list all saved view configurations for the timeline ordered by `position`;
- project creation automatically seeds a single Gantt view (position 0) as the default.

Success response data: same envelope as the product-backlog views list.

### `POST /api/v1/projects/:projectId/timeline/views`

Function:

- create a new timeline view;
- `view_type` must be one of `board`, `table`, `gantt`, `calendar`, `plugin`, or `note` (`roadmap`, the former name of `gantt`, is still accepted for one release);
- `position` defaults to the next available slot.

Success response: `201 Created` with view data.

### `GET /api/v1/projects/:projectId/timeline/views/:viewId`

Function:

- get a timeline view by ID.

### `PATCH /api/v1/projects/:projectId/timeline/views/:viewId`

Function:

- update a timeline view's `name`, `position`, or `config`;
- only supplied fields are changed.

Success response: `200 OK` with updated view data.

### `DELETE /api/v1/projects/:projectId/timeline/views/:viewId`

Function:

- delete a timeline view;
- returns `409 VIEW_IS_LAST_VIEW` if this is the only remaining view.

Success response: `204 No Content`

### `PUT /api/v1/projects/:projectId/timeline/views/positions`

Function:

- reorder all timeline views for a project;
- body must contain every timeline view ID for the project in the desired tab order.

Request body:

```json
{ "view_ids": ["<uuid>", "..."] }
```

Success response: `204 No Content`

### `GET /api/v1/projects/:projectId/timeline/views/:viewId/task-positions`

Function:

- return the manual task (Epic) ordering positions stored for this view.

Success response data: same envelope as the product-backlog task-positions list.

### `PUT /api/v1/projects/:projectId/timeline/views/:viewId/task-positions/:taskId`

Function:

- upsert the manual position of an Epic within a timeline view;
- used when `sort_by` is `"manual"`.

Request body:

```json
{
  "group_key": "status-uuid",
  "position": 2
}
```

Success response: `204 No Content`

### `PUT /api/v1/projects/:projectId/timeline/views/:viewId/task-positions`

Function:

- bulk-upsert the manual positions of multiple Epics within a timeline view in a single request.

Request body:

```json
{
  "items": [
    { "task_id": "<uuid>", "position": 65536, "group_key": "status-uuid" }
  ]
}
```

Success response: `204 No Content`

---

## Task Management API

### `POST /api/v1/projects/:projectId/tasks`

Creates a new task in a project. The `description` field is a **JSON array of BlockNote block objects** — not a stringified JSON string.

**Request body:**

```json
{
  "title": "Implement login",
  "description": [
    {
      "id": "1",
      "type": "paragraph",
      "props": { "textColor": "default", "backgroundColor": "default", "textAlignment": "left" },
      "content": [{ "type": "text", "text": "Implement OAuth2 flow", "styles": {} }],
      "children": []
    }
  ],
  "importance": 3,
  "sprint_id": "uuid-or-null",
  "status_id": "uuid-or-null",
  "task_type_id": "uuid-or-null",
  "assignee_ids": ["uuid"],
  "tags": ["backend", "auth"]
}
```

Success response: `201 Created` — task object (see task response shape below).

---

### `GET /api/v1/projects/:projectId/tasks/:taskId`

Returns a single task by its UUID.

Success response: `200 OK`

```json
{
  "data": {
    "id": "uuid",
    "project_id": "uuid",
    "task_number": 1,
    "title": "Implement login",
    "description": [
      {
        "id": "1",
        "type": "paragraph",
        "content": [{ "type": "text", "text": "Implement OAuth2 flow", "styles": {} }],
        "children": []
      }
    ],
    "importance": 3,
    "sprint_id": null,
    "status_id": null,
    "task_type_id": null,
    "assignee_ids": [],
    "reporter_id": null,
    "tags": [],
    "custom_fields": {},
    "created_at": "2024-01-01T00:00:00Z",
    "updated_at": "2024-01-01T00:00:00Z"
  }
}
```

---

### `PATCH /api/v1/projects/:projectId/tasks/:taskId`

Partially updates a task. Only fields present in the request body are updated. Sending `null` for a nullable field explicitly clears it. The `description` field follows the same JSON array format as the create endpoint.

**Three-state patch semantics:**

| Request body         | Effect                             |
|----------------------|------------------------------------|
| Field absent         | Field is not changed               |
| `"description": null`| Description is cleared             |
| `"description": [...]`| Description is set to new value   |

**Example — update title only (description is preserved):**

```json
{ "title": "Updated title" }
```

**Example — update description:**

```json
{
  "description": [
    {
      "type": "paragraph",
      "content": [{ "type": "text", "text": "New content", "styles": {} }],
      "children": []
    }
  ]
}
```

**Example — clear description:**

```json
{ "description": null }
```

Success response: `200 OK` — updated task object.

---

### `DELETE /api/v1/projects/:projectId/tasks/:taskId`

Soft-deletes a task.

Success response: `204 No Content`

---

## Task List API

### `GET /api/v1/projects/:projectId/tasks`

Function:

- list all non-deleted tasks for a project, with optional filtering and pagination;
- when `view_id` is supplied, each task in the response includes its manual `view_position` and `view_group_key` from that view's ordering (these fields are omitted when the task has no recorded position in the requested view);
- each task in the response carries `subtask_count` and `subtask_done_count` (live direct children, and how many are in a status of category `done`); both are omitted when zero. Pass `parent_task_id` to list one task's children — it overrides sprint filters, while status/assignee/type/sort filters still apply;
- tasks with system task types (`is_system = true`, i.e. Epic and Subtask) are **included** in this general list endpoint and are distinguished by the `is_system_type` flag in the response; use `exclude_system_types=true` to omit them (default behaviour of the product-backlog and sprint-specific task list endpoints).

Query parameters:

| Parameter | Default | Description |
|---|---|---|
| `page` | `1` | 1-based page number |
| `page_size` | `20` | Items per page (max 100) |
| `sprint_id` | – | Filter to tasks assigned to a specific sprint |
| `status_id` | – | Filter to tasks with a specific status |
| `assignee_id` | – | Filter to tasks assigned to a specific user |
| `reporter_ids` | – | Comma-separated project member ids. Keep the tasks reported by any of them |
| `view_id` | – | UUID of a view; enriches each task with its manual position in that view |
| `include` | – | `assignees`, `reporter` or both (comma-separated): embed the people behind `assignee_ids` / `reporter_id` in each task as `assignees` / `reporter` |
| `exclude_subtasks` | `false` | When `true`, omit tasks whose parent is a live, non-Epic task in the same sprint (or both in the backlog); they are listed under that parent instead. Tasks that only belong to an Epic, or whose parent is in another sprint, stay. Ignored when `parent_task_id` is set |
| `epic_ids` | – | Comma-separated task ids. Keep the tasks that descend from any of them through `parent_task_id`, at most `epic_depth` levels down; the epics themselves are not returned. Unlike `parent_task_id`, it combines with `sprint_id` / `sprint_ids` and every other filter |
| `epic_id` | – | A single task id, or `null` for the tasks with no Epic among their ancestors within `epic_depth` levels. `epic_id=null` together with `epic_ids` keeps a task matching either |
| `epic_depth` | `3` | Levels of the hierarchy the epic filters walk, from 1 to 5: 1 is an epic's direct children, 2 adds their subtasks, and so on |
| `exclude_system_types` | `false` | When `true`, omit tasks whose type has `is_system = true` (Epic, Subtask) |
| `scheduled_from` | – | `YYYY-MM-DD`, inclusive. Keep the tasks placed on this day or later (see `scheduled_by`): with both dates, a task whose span from start to due date reaches it |
| `scheduled_to` | – | `YYYY-MM-DD`, inclusive. Keep the tasks placed on this day or earlier; with `scheduled_from` it is a window, and a task spanning the whole window matches even when neither of its dates is inside. Must not be before `scheduled_from` |
| `unscheduled` | `false` | When `true`, keep only the tasks placed nowhere: no start or due date with `start_and_due`, or no value for the one date `scheduled_by` names. Cannot be combined with `scheduled_from` / `scheduled_to` |
| `scheduled_by` | `start_and_due` | The dates that place a task for the three filters above: `start_and_due` (every day from the start date to the due date; a task with one of them sits on that day), `start_date` or `due_date`. Alone it filters nothing |

Success response data (without `view_id`):

```json
{
  "items": [
    {
      "id": "uuid",
      "project_id": "uuid",
      "title": "Implement feature X",
      "importance": 3,
      "custom_fields": {},
      "created_at": "2026-04-01T00:00:00Z",
      "updated_at": "2026-04-01T00:00:00Z"
    }
  ],
  "total": 1,
  "page": 1,
  "page_size": 20
}
```

Success response data (with `view_id`):

```json
{
  "items": [
    {
      "id": "uuid",
      "project_id": "uuid",
      "title": "Implement feature X",
      "importance": 3,
      "custom_fields": {},
      "view_position": 2,
      "view_group_key": "status-uuid",
      "created_at": "2026-04-01T00:00:00Z",
      "updated_at": "2026-04-01T00:00:00Z"
    }
  ],
  "total": 1,
  "page": 1,
  "page_size": 20
}
```

Notes:

- `view_position` and `view_group_key` are omitted (`omitempty`) when the task has no recorded position in the requested view, or when `view_id` is not provided.
- If `view_id` refers to a view that has no stored positions, tasks are returned without position fields (200 OK, no error).
- An invalid UUID supplied as `view_id` returns `400 BAD_REQUEST`.

---

## Custom Field Definition Contracts

Custom field definitions describe extra metadata fields that can be attached to tasks within a project. Each definition is scoped to a project and has an immutable `field_key` that uniquely identifies it within the project.

**Supported `field_type` values:** `text`, `number`, `date`, `select`, `multi_select`, `boolean`, `url`, `long_text`

### `GET /api/v1/projects/:projectId/custom-fields`

Function:

- list all custom field definitions for the project in creation order.

Success response data:

```json
{
  "items": [
    {
      "id": "uuid",
      "project_id": "uuid",
      "field_key": "priority_level",
      "display_name": "Priority Level",
      "field_type": "text",
      "options": [],
      "is_required": false,
      "created_at": "2026-04-01T00:00:00Z",
      "updated_at": "2026-04-01T00:00:00Z"
    }
  ]
}
```

### `POST /api/v1/projects/:projectId/custom-fields`

Function:

- create a new custom field definition;
- `field_key` must be unique within the project and is immutable after creation;
- `options` is required (and used) only for `select` and `multi_select` types.
- `rows` (2–20, default 3) sets the visible line count of a `long_text` field and is ignored by other types.

Request body:

```json
{
  "field_key": "priority_level",
  "display_name": "Priority Level",
  "field_type": "select",
  "options": ["low", "medium", "high"],
  "is_required": false
}
```

Success response: `201 Created` with the created custom field definition.

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `CUSTOM_FIELD_KEY_INVALID` | 400 | `field_key` is empty or invalid. |
| `CUSTOM_FIELD_NAME_INVALID` | 400 | `display_name` is empty or invalid. |
| `CUSTOM_FIELD_TYPE_INVALID` | 400 | `field_type` is not one of the allowed values. |
| `CUSTOM_FIELD_KEY_TAKEN` | 409 | A field with that `field_key` already exists in this project. |

### `GET /api/v1/projects/:projectId/custom-fields/:fieldId`

Function:

- return a single custom field definition by ID.

Success response data: same shape as a single item in `GET /custom-fields`.

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `CUSTOM_FIELD_NOT_FOUND` | 404 | No custom field with the given ID exists. |

### `PATCH /api/v1/projects/:projectId/custom-fields/:fieldId`

Function:

- update mutable fields: `display_name`, `field_type`, `options`, `is_required`, `use_in_search`;
- `field_key` is **immutable** and cannot be changed after creation;
- only supplied fields are updated (partial update).

Request body:

```json
{
  "display_name": "Priority Level (Updated)",
  "options": ["low", "medium", "high", "critical"]
}
```

Success response: `200 OK` with the updated custom field definition.

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `CUSTOM_FIELD_NOT_FOUND` | 404 | No custom field with the given ID exists. |
| `CUSTOM_FIELD_NAME_INVALID` | 400 | `display_name` is empty or invalid. |
| `CUSTOM_FIELD_TYPE_INVALID` | 400 | `field_type` is not one of the allowed values. |

### `DELETE /api/v1/projects/:projectId/custom-fields/:fieldId`

Function:

- permanently delete a custom field definition;
- existing task data referencing this field key in `tasks.custom_fields` is not automatically cleaned up.

Success response: `200 OK`

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `CUSTOM_FIELD_NOT_FOUND` | 404 | No custom field with the given ID exists. |

---

## GitHub Integration Contracts

### `PUT /api/v1/projects/:projectId/github/token`

Function:

- validate the supplied GitHub personal access token against the GitHub API;
- encrypt the token with AES-256-GCM and store it for the project;
- replace any previously stored integration.

Request body:

```json
{
  "token": "ghp_xxxxxxxxxxxxxxxxxxxx"
}
```

Success response (`200 OK`):

```json
{
  "success": true,
  "data": {
    "id": "<uuid>",
    "project_id": "<uuid>",
    "created_at": "2026-04-22T10:00:00Z",
    "updated_at": "2026-04-22T10:00:00Z"
  },
  "request_id": "..."
}
```

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `GITHUB_INVALID_TOKEN` | 422 | Token was rejected by the GitHub API (401/403). |

### `GET /api/v1/projects/:projectId/github`

Function: return confirmation that a GitHub integration exists (PAT is never returned).

Success response (`200 OK`): same shape as `PUT /github/token`.

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `GITHUB_INTEGRATION_NOT_FOUND` | 404 | No integration has been configured for this project. |

### `DELETE /api/v1/projects/:projectId/github/token`

Function: remove the stored PAT. Also removes the linked repository record and attempts to delete the webhook from GitHub. Success response: `204 No Content`.

### `GET /api/v1/projects/:projectId/github/repositories`

Function: proxy the GitHub API and return all repositories accessible with the project's PAT.

Success response (`200 OK`):

```json
{
  "success": true,
  "data": [
    {
      "full_name": "owner/repo",
      "owner": "owner",
      "repo_name": "repo",
      "default_branch": "main",
      "private": false,
      "description": "A repository"
    }
  ],
  "request_id": "..."
}
```

### `PUT /api/v1/projects/:projectId/github/repository`

Function:

- link the specified repository to the project;
- fetch repository metadata from GitHub;
- generate an HMAC secret and register a webhook on the GitHub repository using `PUBLIC_URL` as the base;
- store encrypted webhook secret.

Request body:

```json
{
  "owner": "my-org",
  "repo_name": "my-repo"
}
```

Success response (`200 OK`):

```json
{
  "success": true,
  "data": {
    "id": "<uuid>",
    "project_id": "<uuid>",
    "integration_id": "<uuid>",
    "owner": "my-org",
    "repo_name": "my-repo",
    "full_name": "my-org/my-repo",
    "default_branch": "main",
    "webhook_id": 12345678,
    "created_at": "2026-04-22T10:00:00Z",
    "updated_at": "2026-04-22T10:00:00Z"
  },
  "request_id": "..."
}
```

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `GITHUB_INTEGRATION_NOT_FOUND` | 404 | No PAT has been configured; call `PUT /github/token` first. |
| `GITHUB_WEBHOOK_URL_REQUIRED` | 500 | `PUBLIC_URL` env var is not set; automatic webhook creation is unavailable. |

### `DELETE /api/v1/projects/:projectId/github/repository`

Function: unlink the repository and attempt to delete the GitHub webhook. Success response: `204 No Content`.

### `GET /api/v1/projects/:projectId/tasks/:taskId/github/pull-requests`

Function: return pull requests linked to the task.

Success response (`200 OK`):

```json
{
  "success": true,
  "data": [
    {
      "id": "<uuid>",
      "project_id": "<uuid>",
      "repo_id": "<uuid>",
      "pr_number": 42,
      "github_pr_id": 999999,
      "title": "feat: add dark mode",
      "state": "open",
      "html_url": "https://github.com/owner/repo/pull/42",
      "head_branch": "feature/dark-mode",
      "base_branch": "main",
      "author": "alice",
      "merged_at": null,
      "created_at": "2026-04-22T10:00:00Z",
      "updated_at": "2026-04-22T10:00:00Z"
    }
  ],
  "request_id": "..."
}
```

### `POST /api/v1/projects/:projectId/tasks/:taskId/github/pull-requests`

Function:

- fetch the specified PR from the GitHub API and cache it;
- create a link between the task and the PR.

Request body:

```json
{
  "pr_number": 42
}
```

Success response: `201 Created` with the same PR object shape.

Error codes:

| Code | HTTP | Meaning |
|---|---|---|
| `GITHUB_INTEGRATION_NOT_FOUND` | 404 | No PAT configured for the project. |
| `GITHUB_REPOSITORY_NOT_FOUND` | 404 | No repository linked to the project. |
| `GITHUB_PR_NOT_FOUND` | 404 | PR with the given number does not exist in the linked repository. |
| `GITHUB_PR_ALREADY_LINKED` | 409 | PR is already linked to this task. |

### `DELETE /api/v1/projects/:projectId/tasks/:taskId/github/pull-requests/:prId`

Function: remove the link between the task and the pull request (does not affect the PR on GitHub). Success response: `204 No Content`.

### `POST /api/v1/projects/:projectId/tasks/:taskId/github/branches`

Function: create a new branch in the linked GitHub repository.

Request body:

```json
{
  "branch_name": "feature/PACA-42-dark-mode",
  "source_branch": "main"
}
```

`source_branch` is optional; defaults to the repository's `default_branch` when omitted.

Success response (`201 Created`):

```json
{
  "success": true,
  "data": {
    "branch_name": "feature/PACA-42-dark-mode"
  },
  "request_id": "..."
}
```

### `POST /api/v1/github/webhook`

Function:

- receive a GitHub webhook event (push, pull_request, check_run, etc.);
- look up the repository by `repository.full_name` in the payload;
- verify the `X-Hub-Signature-256` HMAC-SHA256 signature against the stored per-repo secret;
- handle `pull_request` events by upserting cached PR metadata.

This endpoint is **public** (no bearer token required). Signature verification is mandatory; mismatched signatures are silently ignored.

Always responds `204 No Content` regardless of outcome so GitHub does not retry on application errors.

---

## Planned Resource API

The following endpoints are not yet implemented. They are the recommended path design for the next API slices based on the domain model.

## Task Extras

Sub-resources of tasks that are not yet implemented.

| Method | Path | Function |
|---|---|---|
| `GET` | `/api/v1/projects/:projectId/tasks/:taskId/children` | List child tasks under a parent task. |
| `POST` | `/api/v1/projects/:projectId/tasks/:taskId/children` | Create a child task under the specified parent task. |
| `GET` | `/api/v1/projects/:projectId/tasks/:taskId/activities` | Access token (fresh) + `tasks:read` |
| `POST` | `/api/v1/projects/:projectId/tasks/:taskId/activities` | Add a task activity entry such as comment, status change note, or system event. |
| `GET` | `/api/v1/projects/:projectId/tasks/:taskId/time-logs` | List time logs recorded against a task. |
| `POST` | `/api/v1/projects/:projectId/tasks/:taskId/time-logs` | Record time spent on a task. |
| `PATCH` | `/api/v1/projects/:projectId/tasks/:taskId/time-logs/:timeLogId` | Update a time log entry. |
| `DELETE` | `/api/v1/projects/:projectId/tasks/:taskId/time-logs/:timeLogId` | Delete a time log entry. |

## Project Configuration Extras

Custom field definition endpoints are implemented. See [Custom Field Definition Contracts](#custom-field-definition-contracts) below.

## Sprint Extras

No additional sprint sub-resources are planned at this time.

## Knowledge and Reporting

| Method | Path | Function |
|---|---|---|
| `GET` | `/api/v1/projects/:projectId/documents` | List project documents. |
| `POST` | `/api/v1/projects/:projectId/documents` | Create a project document. |
| `GET` | `/api/v1/projects/:projectId/documents/:documentId` | Get document content and metadata. |
| `PATCH` | `/api/v1/projects/:projectId/documents/:documentId` | Update a document title or content. |
| `DELETE` | `/api/v1/projects/:projectId/documents/:documentId` | Delete a document. |
| `GET` | `/api/v1/projects/:projectId/dashboards` | List saved dashboards. |
| `POST` | `/api/v1/projects/:projectId/dashboards` | Create a dashboard layout. |
| `GET` | `/api/v1/projects/:projectId/dashboards/:dashboardId` | Get a dashboard definition. |
| `PATCH` | `/api/v1/projects/:projectId/dashboards/:dashboardId` | Update dashboard name or layout. |
| `DELETE` | `/api/v1/projects/:projectId/dashboards/:dashboardId` | Delete a dashboard. |

## Recommended Delivery Order

To keep the API coherent and aligned with the current codebase, implement the next slices in this order:

1. ~~Normalize the existing auth and user error contracts.~~ ✅ Done
2. ~~Add complete admin user management: list, create, update, delete, reset-password.~~ ✅ Done
3. ~~Force password change after admin create/reset.~~ ✅ Done
4. ~~Add project and project-member endpoints.~~ ✅ Done
5. ~~Add task configuration endpoints: statuses and types.~~ ✅ Done
6. ~~Add task CRUD endpoints.~~ ✅ Done
7. ~~Add sprint CRUD, sprint backlog view (`GET /sprints/:id/tasks`), and product-backlog view (`GET /product-backlog`).~~ ✅ Done
8. ~~Add sprint saved views: board, table, roadmap with manual task ordering.~~ ✅ Done
9. Add task sub-resource endpoints: child tasks, activities, and time logs.
10. ~~Add custom field definitions.~~ ✅ Done
11. ~~Add documents (CRUD, folders, snapshots, activities).~~ ✅ Done
12. Add dashboards (planned).

## Known Model Gaps

The auth/user implementation is aligned with the database schema:

- Users are identified by `username` (unique, required) and stored with `full_name`.
- Authentication uses `username` + password; there is no email field.
- UUIDs are used for all public resource identifiers.
- A user's roles are `role_attachments` rows (platform-wide, `project_id` NULL) pointing to `roles`; user responses carry them as `roles: [{id, name}]`. The legacy `users.role_id` column is no longer used for authorization.
- `must_change_password` is persisted in `users` and embedded in access tokens so middleware can enforce the force-change requirement without a DB round-trip.

The schema and HTTP contract are consistent. Before adding the next slice (projects/tasks), update [../architecture/database-schema.md](../architecture/database-schema.md) first so the storage model and HTTP contract continue to move together.

## Error Codes Reference

| Code | HTTP | Meaning |
|---|---|---|
| `AUTH_INVALID_CREDENTIALS` | 401 | Username or password incorrect. |
| `AUTH_MISSING_TOKEN` | 401 | Request has no access token. |
| `AUTH_TOKEN_INVALID` | 401 | Token is malformed, expired, or of the wrong kind. |
| `AUTH_UNAUTHENTICATED` | 401 | Generic unauthenticated access. |
| `AUTH_PASSWORD_CHANGE_REQUIRED` | 403 | User must call `PATCH /users/me/password` before accessing this resource. |
| `USER_NOT_FOUND` | 404 | User with the given ID does not exist. |
| `USER_USERNAME_TAKEN` | 409 | Username already in use. |
| `USER_INVALID_CURRENT_PASSWORD` | 422 | Supplied `current_password` does not match the stored hash. |
| `FORBIDDEN` | 403 | Caller lacks the required action (or the `roles:assign` resource of a role the request adds or removes). |
| `ROLE_NOT_FOUND` | 404 | Role with the given ID does not exist in the addressed scope. |
| `ROLE_NAME_TAKEN` | 409 | A role with that name already exists in the same scope (platform, or the project). |
| `ROLE_NAME_INVALID` | 400 | Role name is empty or over 100 characters. |
| `ROLE_POLICY_INVALID` | 422 | The policy document is invalid; `issues` lists `{path, message}` problems. A role owned by a project that names a resource outside that project (`*`, `project/*`, another project) is rejected with an issue at `statements[i].resources[j]`. |
| `ROLE_IS_SYSTEM` | 409 | System roles cannot be deleted (they can be edited). |
| `ROLE_IS_DEFAULT` | 409 | The default role cannot be deleted; make another role the default first. |
| `ROLE_USED_BY_PROJECT_GROUP` | 409 | A member of a project group holds the role, so it cannot be deleted. |
| `ROLE_NO_DEFAULT` | 409 | No role is the default, so a new user cannot be given one. Creating a global agent does not fail: it is created without a role. |
| `ROLE_LAST_FULL_ACCESS` | 409 | The change would leave no platform-wide full-access (`*` on `*`) assignment. |
| `ROLE_NOT_ATTACHABLE` | 422 | A role id is unknown or cannot be attached in this scope, including a project-role template (every resource has a wildcard project segment, e.g. `project/*`) attached platform-wide or made the default. |
| `ROLE_REQUIRED` | 400 | Adding a project member or project agent needs at least one entry in `role_ids`. |
| `PROJECT_NOT_FOUND` | 404 | Project with the given ID does not exist. |
| `PROJECT_NAME_TAKEN` | 409 | A project with that name already exists. |
| `PROJECT_NAME_INVALID` | 400 | Project name is empty or does not meet naming requirements. |
| `PROJECT_GROUP_NOT_FOUND` | 404 | Project group with the given ID does not exist. |
| `PROJECT_GROUP_NAME_INVALID` | 400 | Project group name is empty or longer than 100 characters. |
| `PROJECT_GROUP_HAS_MEMBERS` | 409 | A project group with members cannot be deleted; remove the members first. |
| `PROJECT_MEMBER_FROM_GROUP` | 409 | The member has access through the project's group and cannot be removed in the project. |
| `PROJECT_SETTINGS_INVALID` | 400 | A validated key of the project `settings` has the wrong shape or value, for example an unknown or repeated page ID in `pages.hidden`. The message names the offending path. See [Project settings](#project-settings). |
| `PROJECT_MEMBER_NOT_FOUND` | 404 | Membership record for the given user in this project does not exist. |
| `PROJECT_MEMBER_ALREADY_ADDED` | 409 | User is already a member of the project. |
| `PROJECT_MEMBERSHIP_REQUIRED` | 403 | Caller holds the action's permission but is not an active member of the project, and the action records a member identity: chat sessions, conversations, task and doc comments, assignees. A workspace-wide role such as `SUPER_ADMIN` reaches this without being a member; add the account to the project. |
| `TASK_NOT_FOUND` | 404 | Task with the given ID does not exist. |
| `TASK_TITLE_INVALID` | 400 | Task title is empty or invalid. |
| `TASK_TYPE_NOT_FOUND` | 404 | Task type with the given ID does not exist. |
| `TASK_TYPE_NAME_INVALID` | 400 | Task type name is empty or invalid. |
| `TASK_TYPE_IS_DEFAULT` | 409 | The project's default task type cannot be deleted; make another type the default first. |
| `TASK_STATUS_NOT_FOUND` | 404 | Task status with the given ID does not exist. |
| `TASK_STATUS_NAME_INVALID` | 400 | Task status name is empty or invalid. |
| `TASK_STATUS_IS_DEFAULT` | 409 | The project's default status cannot be deleted; make another status the default first. |
| `TASK_STATUS_CATEGORY_INVALID` | 400 | Task status category value is not one of the allowed values. |
| `SPRINT_NOT_FOUND` | 404 | Sprint with the given ID does not exist. |
| `SPRINT_NAME_INVALID` | 400 | Sprint name is empty or invalid. |
| `SPRINT_STATUS_INVALID` | 400 | Sprint status value is not one of the allowed values. |
| `SPRINT_DATE_RANGE_INVALID` | 400 | Sprint end date is before its start date. |
| `VIEW_NOT_FOUND` | 404 | Sprint view with the given ID does not exist. |
| `VIEW_NAME_INVALID` | 400 | View name is empty or invalid. |
| `VIEW_TYPE_INVALID` | 400 | View type is not one of `board`, `table`, `gantt`, `calendar`, `plugin`, or `note`. |
| `VIEW_NOTE_TYPE_CHANGE` | 400 | An update would turn a note view into another type, or another view into a note view. |
| `DOC_LOCKED` | 409 | The document is a locked managed copy and the write changes its content or title without naming the repository it is pushed from. |
| `DOC_LOCK_FORBIDDEN` | 403 | The document is locked and the caller is neither the account that locked it nor holds `docs:lock`, on an unlock or on a content or title edit. `details.locked_by` is the locker's account id (absent only for a lock whose last editor was unknown when migration 000111 assigned existing locks to their last editor; only `docs:lock` acts on that one). |
| `DOC_NOTE_VIEW_TAKEN` | 409 | A note view already has its document: it holds exactly one. |
| `VIEW_IS_LAST_VIEW` | 409 | View cannot be deleted because it is the only remaining view on the sprint. |
| `CUSTOM_FIELD_NOT_FOUND` | 404 | Custom field definition with the given ID does not exist. |
| `CUSTOM_FIELD_KEY_INVALID` | 400 | `field_key` is empty or contains invalid characters. |
| `CUSTOM_FIELD_KEY_TAKEN` | 409 | A field with that `field_key` already exists within the project. |
| `CUSTOM_FIELD_TYPE_INVALID` | 400 | `field_type` is not one of the allowed values. |
| `CUSTOM_FIELD_NAME_INVALID` | 400 | `display_name` is empty or invalid. |
| `NOTIFICATION_NOT_FOUND` | 404 | Notification with the given ID does not exist or belongs to another user. |
| `GITHUB_INTEGRATION_NOT_FOUND` | 404 | No GitHub integration configured for the project. |
| `GITHUB_REPOSITORY_NOT_FOUND` | 404 | No GitHub repository linked to the project. |
| `GITHUB_PR_NOT_FOUND` | 404 | Pull request with the given ID does not exist. |
| `GITHUB_PR_LINK_NOT_FOUND` | 404 | Task-PR link with the given ID does not exist. |
| `GITHUB_PR_ALREADY_LINKED` | 409 | This pull request is already linked to the task. |
| `GITHUB_INVALID_TOKEN` | 422 | The GitHub personal access token was rejected by the GitHub API. |
| `GITHUB_WEBHOOK_URL_REQUIRED` | 500 | `PUBLIC_URL` is not configured; automatic webhook creation is unavailable. |
| `BAD_REQUEST` | 400 | Malformed or invalid request body. |
| `UNSUPPORTED_MEDIA_TYPE` | 415 | The request body has a content type the endpoint does not accept (the OAuth consent decision accepts only `application/json`). |
| `INTERNAL_ERROR` | 500 | Unexpected server error. |

Deleting a locked document, or trashing or purging a folder that holds one, needs the same account or `docs:lock`; without it the route answers a plain `403 FORBIDDEN`.

### Project settings

`settings` is a free-form JSON object stored in `projects.settings`. Most keys
are stored as sent. Create and update validate these keys:

- `pages`: `{"hidden": ["timeline", "sprints"]}` lists the pages the web app
  hides from navigation for everyone in the project. The allowed page IDs are
  `timeline`, `backlog`, `sprints`, `docs` and `files`. `pages` must be an
  object whose only key is `hidden`; `hidden`, if present, must be an array
  of allowed page IDs with no duplicates. An empty array, or no `pages` key,
  hides nothing. Any other value is rejected with `400
  PROJECT_SETTINGS_INVALID`. The setting only changes navigation in the web
  app: the API does not deny requests to a hidden page's data, and roles
  still decide what someone can read.

### Project task ID prefixes

A non-empty `task_id_prefix` identifies one active project, case-insensitively.
Create and update return HTTP 409 with `PROJECT_PREFIX_TAKEN` when an explicit
prefix is already used; `PROJECT_NAME_TAKEN` remains a distinct error. On
create, an omitted or empty prefix is generated from the name, with a numeric
suffix if necessary. Automatic suggestions use ASCII word initials or the first
four characters of a single word, falling back to `PROJ` for names without
ASCII letters or digits. An empty update still leaves the prefix unchanged.
Existing empty prefixes remain allowed in storage and are not task-key lookup
targets. Soft deletion releases a prefix for reuse.

Short task URLs resolve using the current prefix. Prefix changes and reuse can
change their target; UUID-based URLs remain stable. See the [migration
notes](../guides/local-development.md#project-prefix-uniqueness-000093) for the
impact on existing duplicate prefixes.
