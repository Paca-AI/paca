-- 000104_admin_role_all_but_users_roles.sql
-- The built-in platform role ADMIN now holds everything except managing users
-- and workspace roles (docs/guides/iam-authorization.md, "Built-in roles"):
--
--   * "*" on every project ("project", "project/*"), global agents, plugins,
--     workspace settings, git identities and general files;
--   * read-only on users, service accounts and workspace roles.
--
-- It no longer holds users:write or users:delete, and it still does not hold
-- roles:write / roles:assign on the platform roots or the root-equivalent
-- service_accounts:write, settings.sso:write and settings.security:write.
-- Startup seeding reconciles system roles to the shipped policy as well; this
-- migration keeps the migrated policy equal to the shipped one
-- (bootstrap/defaultroles/policies/admin.json), which
-- TestShippedPlatformRolesMatchMigrationOutput checks.

UPDATE roles
   SET policy = '{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "AllProjects",
      "effect": "Allow",
      "actions": [
        "*"
      ],
      "resources": [
        "project",
        "project/*"
      ]
    },
    {
      "sid": "GlobalAgents",
      "effect": "Allow",
      "actions": [
        "*"
      ],
      "resources": [
        "agent",
        "agent/*"
      ]
    },
    {
      "sid": "Plugins",
      "effect": "Allow",
      "actions": [
        "*"
      ],
      "resources": [
        "plugin",
        "plugin/*"
      ]
    },
    {
      "sid": "WorkspaceSettings",
      "effect": "Allow",
      "actions": [
        "*"
      ],
      "resources": [
        "settings"
      ]
    },
    {
      "sid": "GitIdentities",
      "effect": "Allow",
      "actions": [
        "*"
      ],
      "resources": [
        "git_identity",
        "git_identity/*"
      ]
    },
    {
      "sid": "GeneralFiles",
      "effect": "Allow",
      "actions": [
        "*"
      ],
      "resources": [
        "file",
        "file/*"
      ]
    },
    {
      "sid": "ReadUsers",
      "effect": "Allow",
      "actions": [
        "users:read"
      ],
      "resources": [
        "user",
        "user/*"
      ]
    },
    {
      "sid": "ReadServiceAccounts",
      "effect": "Allow",
      "actions": [
        "service_accounts:read"
      ],
      "resources": [
        "service_account",
        "service_account/*"
      ]
    },
    {
      "sid": "ReadRoles",
      "effect": "Allow",
      "actions": [
        "roles:read"
      ],
      "resources": [
        "role",
        "role/*",
        "user/*",
        "agent/*",
        "service_account/*"
      ]
    }
  ]
}'::jsonb,
       description = 'Full access to the workspace and every project, except managing users, workspace roles, service accounts, SSO and security settings, which it can only view or not at all.',
       updated_at = NOW()
 WHERE project_id IS NULL
   AND name = 'ADMIN';
