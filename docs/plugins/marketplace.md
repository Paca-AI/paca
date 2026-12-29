# Plugin Marketplace

This document defines the plugin marketplace used by Paca.

## Overview

Paca uses a public GitHub repository as the marketplace source of truth:

- Repository: `Paca-AI/paca-plugins`
- Catalog file: `catalog/plugins.json`
- Delivery model: plugin developers publish by opening pull requests to that repository.

The API fetches the catalog JSON, shows entries in the admin web UI, downloads selected plugin artifacts, installs them locally, runs migrations, and reloads plugin runtime modules.

## Catalog Schema

The catalog is a JSON document with this shape:

```json
{
  "schema_version": 1,
  "source": "https://github.com/Paca-AI/paca-plugins",
  "generated_at": "2026-05-08T00:00:00Z",
  "plugins": [
    {
      "name": "com.paca.checklist",
      "display_name": "Checklist",
      "description": "Adds named checklists with checkable items to tasks.",
      "version": "0.1.0",
      "avatar_url": "https://raw.githubusercontent.com/Paca-AI/paca-plugins/main/assets/checklist.png",
      "repository_url": "https://github.com/Paca-AI/paca-plugin-checklist",
      "artifacts": {
        "backend_tar_gz_url": "https://github.com/Paca-AI/paca-plugin-checklist/releases/download/v0.1.0/backend.tar.gz",
        "frontend_tar_gz_url": "https://github.com/Paca-AI/paca-plugin-checklist/releases/download/v0.1.0/frontend.tar.gz",
        "migrations_tar_gz_url": "https://github.com/Paca-AI/paca-plugin-checklist/releases/download/v0.1.0/migrations.tar.gz",
        "manifest_tar_gz_url": "https://github.com/Paca-AI/paca-plugin-checklist/releases/download/v0.1.0/manifest.tar.gz"
      }
    }
  ]
}
```

## Required Plugin Fields

Every plugin entry must include:

- `name` (reverse-DNS plugin identifier)
- `description`
- `version`
- `artifacts.backend_tar_gz_url`
- `artifacts.frontend_tar_gz_url`
- `artifacts.migrations_tar_gz_url`
- `artifacts.manifest_tar_gz_url`

Optional but recommended:

- `display_name`
- `avatar_url`
- `repository_url`
- `requested_config_keys`: the privileged permissions the plugin asks for (the identifiers under [Permissions](#permissions)), so the marketplace can show them before installing
- `artifacts.<name>_sha256`: the SHA-256 of each archive (see [Artifact checksums](#artifact-checksums))

## Permissions

Some things a `plugin.json` can ask for need an administrator's approval. Asking is not enough.

| Manifest asks for | Identifier to approve | What it allows |
|---|---|---|
| `ENCRYPTION_KEY` in `backend.allowedConfigKeys` | `ENCRYPTION_KEY` | Decrypting the secrets Paca stores |
| each `backend.requestedSensitiveFields` entry | `sensitive_field:<entry, lowercase>` | Reading and writing that secret column |
| `"*"` in `backend.allowedOutboundDomains` | `outbound:*` | Sending data to any public host |
| each `"*.example.com"` entry of `backend.allowedOutboundDomains` | `outbound:*.example.com` (lowercase) | Sending data to any public host under `example.com` |
| `email.send` in `permissions` | `email.send` | Sending mail through any server the plugin names |
| `users.password_set_token.issue` in `permissions` | `users.password_set_token.issue` | Creating tokens that set a user's password |

- Installing, upgrading or updating without approval fails with `PLUGIN_PERMISSION_APPROVAL_REQUIRED` before any file is written. `error_details.config_keys` lists the identifiers, separated by commas.
- To approve, send them as `"approved_config_keys"` with the install, upgrade or update request. The web app asks for confirmation and sends it.
- The approval is stored with the plugin. It carries over to later versions, is dropped when a version stops asking, and is deleted when the plugin is uninstalled.
- An installed plugin that asks for something it was not given is marked in the marketplace, where an administrator can approve it. Until then the host refuses that one capability; the rest of the plugin works.
- On upgrading Paca, the `com.paca.*` plugins already installed keep what their manifest asks for. Other installed plugins wait for approval.
- Operators can approve `ENCRYPTION_KEY` (only) for named plugins in advance with `PLUGINS_ENCRYPTION_KEY_ALLOWLIST` (empty by default).

Whatever the catalog says, the downloaded `plugin.json` decides what needs approval.

Hosts named in full in `allowedOutboundDomains` need no approval. Hosts a plugin [asks for after it is installed](backend-plugin-system.md#hosts-added-after-installation) are approved one by one.

## Artifact checksums

A catalog entry may give a digest for each archive: `backend_tar_gz_sha256`, `frontend_tar_gz_sha256`, `migrations_tar_gz_sha256`, `manifest_tar_gz_sha256`, `mcp_tar_gz_sha256` and `skills_tar_gz_sha256`, as 64 hexadecimal characters.

- Every archive is downloaded and checked before any installed file is changed. A mismatch fails the install or upgrade.
- An entry that gives any digest must give one for every archive it lists.
- An entry with no digests still installs, without this check.
- A digest protects against an archive being replaced where it is hosted. It does not protect against someone who can also change the catalog.

## Install Flow

When an admin clicks Install in the web app:

1. Web app calls `POST /api/v1/admin/plugins/marketplace/install`.
2. API resolves the plugin entry from catalog.
3. API downloads all tar.gz artifacts.
4. API extracts artifacts into the plugin store (`PLUGINS_STORE`, see [Plugin Storage](backend-plugin-system.md#plugin-storage-location)). With `local`:
   - Backend: `PLUGINS_WASM_DIR/<plugin-id>/backend.wasm`
   - Manifest: `PLUGINS_WASM_DIR/<plugin-id>/plugin.json`
   - Migrations: `PLUGINS_WASM_DIR/<plugin-id>/migrations/*.sql`
   - Frontend / MCP / skills: `PLUGINS_FRONTEND_DIR`, `PLUGINS_MCP_DIR`, `PLUGINS_SKILLS_DIR` `/<plugin-id>/...`

   With `s3` the same files are uploaded to `{PLUGINS_S3_PREFIX}/<plugin-id>/` in the storage bucket.
5. API registers plugin record in database (`plugins` table) — rejecting the install with `PLUGIN_INCOMPATIBLE_HOST_VERSION` if the downloaded manifest's `minCoreVersion` (see [backend-plugin-system.md](backend-plugin-system.md#minimum-host-version-mincoreversion)) is newer than the running Paca build.
6. API runs plugin migrations.
7. API loads/reloads runtime module.

If runtime load fails, DB registration is rolled back.

## API Endpoints

- `GET /api/v1/admin/plugins/marketplace`: list marketplace catalog entries.
- `POST /api/v1/admin/plugins/marketplace/install`: install one plugin by name.
- `POST /api/v1/admin/plugins/:pluginId/upgrade`: upgrade to the catalog's version.

Existing plugin endpoints remain unchanged:

- `GET /api/v1/plugins`
- `POST /api/v1/admin/plugins`
- `PATCH /api/v1/admin/plugins/:pluginId`
- `DELETE /api/v1/admin/plugins/:pluginId`

## Configuration

Environment variables:

- `PLUGINS_MARKETPLACE_CATALOG_URL`
- `PLUGINS_MARKETPLACE_TIMEOUT`
- `PLUGINS_STORE` (`local` or `s3`)
- `PLUGINS_S3_PREFIX` (s3 only)
- `PLUGINS_WASM_DIR`, `PLUGINS_FRONTEND_DIR`, `PLUGINS_MCP_DIR`, `PLUGINS_SKILLS_DIR` (local only)

Default catalog URL:

- `https://raw.githubusercontent.com/Paca-AI/paca-plugins/master/catalog/plugins.json`

## Publishing Via PR

Plugin developers publish through PRs to `Paca-AI/paca-plugins`:

1. Build and publish release artifacts in plugin repository.
2. Ensure four artifact tar.gz URLs are public and immutable.
3. Add or update plugin entry in `catalog/plugins.json`.
4. Open PR with version bump and release notes.
5. After merge, the plugin appears automatically in Paca marketplace UI.

## Operational Notes

- The installer writes to whichever store `PLUGINS_STORE` selects (`local` folders or the `s3` bucket).
- Gateway must serve frontend bundles from `/plugins/*` so remote entries are reachable. With `local` it reads the shared folders; with `s3` it forwards to the API. Set `PLUGINS_STORE` identically on the API and the gateway.
- In `local` mode the plugin folders must be writable by the API. In `s3` mode the API needs write access to the bucket.
