# Audit log API

The audit log records every attempt to change something through the administration API (`/api/v1/admin/*`): users, roles and who holds them, service accounts and their keys, global agents, instance settings, login security, SSO providers and plugins. Task and document changes are not here; they are in each project's activity feed.

## What is recorded

One entry per state-changing request (`POST`, `PUT`, `PATCH`, `DELETE`) by an authenticated caller, whatever the result:

- `success`: the request was carried out (2xx/3xx).
- `denied`: the caller was not allowed (403).
- `failed`: anything else (validation errors, conflicts, server errors).

Reads are not recorded, and neither are unauthenticated requests: they name nobody, and anyone on the network could fill the log with them.

Each entry holds the caller (account, kind, session or API key), the action, the id the route names, the route and status, the client IP, the user agent, the request id, and the JSON request body with secret-looking values replaced by `"[redacted]"` (passwords, tokens, secrets, API keys, MFA codes, and containers such as an agent's `env` or an MCP server's `headers`; an env var's `value` too). Bodies over 16 KB and non-JSON bodies are not kept.

`action` is `<resource>:<verb>`, derived from the route so new admin routes are covered without extra code. The resource is the static path segments after `/admin` joined by dots; the verb is `create` (POST), `replace` (PUT), `update` (PATCH) or `delete` (DELETE). `PUT /admin/users/{userId}/roles` is `users.roles:replace`.

The table is append-only: a database trigger refuses `UPDATE`, `DELETE` and `TRUNCATE`. The entry is written after the response, so a failed write cannot fail the request; it is logged at error level instead.

## Endpoints

Both need `settings.security:write`, the same root-equivalent action as the login policy, because the log shows who holds and uses administrative power.

| Method | Path | Description |
|---|---|---|
| `GET` | `/api/v1/admin/audit-log` | One page, newest first: `{items, page_size, next_cursor}`. Query: `page_size` (1-200, default 50), `cursor`, `actor_id`, `resource` (also matches sub-resources: `users` covers `users.roles`), `outcome` (`success`, `denied`, `failed`), `from` and `to` (RFC 3339; `from` inclusive, `to` exclusive). |
| `POST` | `/api/v1/admin/audit-log/export` | The filtered log as CSV (same filters as query parameters), newest first, at most 10,000 rows. A `POST` so that the export is itself recorded (`audit-log.export:create`). Cells that a spreadsheet would run as a formula are prefixed with `'`. |

## Entry

```json
{
  "id": "uuid",
  "occurred_at": "2026-12-01T10:00:00Z",
  "actor_account_id": "uuid",
  "actor_kind": "user",
  "actor_name": "Ada",
  "auth_method": "session",
  "action": "users.roles:replace",
  "resource": "users.roles",
  "target_id": "uuid",
  "http_method": "PUT",
  "route": "/api/v1/admin/users/{userId}/roles",
  "status": 200,
  "outcome": "success",
  "ip": "203.0.113.7",
  "user_agent": "...",
  "request_id": "...",
  "request": { "role_ids": ["uuid"] }
}
```

`actor_name` is read from the account when the log is listed, and still resolves for a deleted account.
