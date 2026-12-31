# Authorization

How the API decides whether a caller may do something, and how to keep it that way as routes are added.

The rule in one sentence: **a route declares the action it needs, and on which resource, in `router.go`; what a caller may do is exactly what the policies of their attached roles say. Nothing else grants access, and no handler decides.**

For the user-facing view (writing policies, worked examples, the web editor) see [Roles and policies](../guides/roles-and-policies.md). For the endpoints see [Roles and policies API](../api/roles-and-policies.md). For a single end-to-end overview aimed at users and operators see [IAM authorization](../guides/iam-authorization.md). To change the code, read [Adding or changing a route](#adding-or-changing-a-route). The design rationale is in [Design notes](#design-notes) and the gaps in [Known limits](#known-limits).

## The model

Paca uses AWS-IAM-style JSON policies. The engine lives in `internal/platform/authz/iam` (pure: no database, no HTTP).

**Role.** A named policy document (`roles.policy`). One role type serves what used to be global roles and project roles. A role is either a *platform role* (no owner project) or owned by one project (`roles.project_id`), and only that project can attach it.

**Policy.** A document with a `version` and a list of `statements`:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "ReadTasks", "effect": "Allow",
      "actions": ["tasks:read", "sprints:read"],
      "resources": ["project/7c1e.../*"] },
    { "effect": "Deny", "actions": ["environments:connect"],
      "resources": ["project/*/environment/*"],
      "conditions": { "StringEquals": { "environment.type": "kubernetes" } } }
  ]
}
```

Each statement has an `effect` (`Allow` or `Deny`), `actions`, `resources` and optional `conditions`. `ParsePolicy` is strict: unknown fields, an effect other than `Allow`/`Deny` and trailing data are errors. A stored policy that fails to parse grants nothing.

**Evaluation (`iam.Evaluate`).**

1. Collect the principal's role attachments. A platform-wide attachment applies everywhere; a project-scoped attachment applies only to resources inside its project (`project/<id>` and below), whatever the role's own resources say. A role that names `project/*` or another project therefore never reaches a project other than the attachment's through a project-scoped attachment.
2. A statement matches when one of its actions matches the requested action, one of its resources matches the requested resource and every condition holds.
3. **One role at a time.** A role allows the request when one of its `Allow` statements matches and none of its `Deny` statements does. The request is allowed when any attached role allows it, and refused otherwise (default deny). A `Deny` narrows only the role it is written in, so it is a boundary on that role, never a veto over another.
4. **Fail closed.** An unknown condition operator never grants and, in a `Deny`, always applies. A store error, a malformed stored policy, an unknown principal or a missing attribute loader denies.
5. Role names confer nothing. The `role` claim in a JWT is a display value and an inert hint, never an authorization input. Editing a role takes effect on the next request (compiled policies are cached per role id and invalidated when a role or attachment changes).

### Actions

`domain:verb`, for example `tasks:write` or `environments:connect`. The domain may contain dots (`project.members:read`, `project.settings.task_types:write`). Wildcards are `*` (everything) and `domain:*` (every action of the domain); no other wildcard form exists. The registry (`iam.Registry`) is seeded from `iam.BuiltinActions()` in `actions.go`; plugins add their own (below). A policy that names an action not in the registry is rejected when saved (`422 ROLE_POLICY_INVALID`). Use `GET /roles/actions` for the live list.

Built-in actions:

| Domain | Actions |
|---|---|
| `users` | `read`, `write`, `delete` |
| `roles` | `read`, `write`, `assign` |
| `projects` | `read`, `write`, `create`, `delete` |
| `project_groups` | `read`, `write` |
| `project.members` | `read`, `write` |
| `project.activities` | `read` |
| `project` | `export` |
| `tasks` | `read`, `write` |
| `project.settings.task_types` / `.task_statuses` / `.custom_fields` | `write` |
| `sprints`, `views`, `docs`, `workflows`, `annotations` | `read`, `write` (`annotations` also `resolve`) |
| `agents` | `read`, `write` |
| `conversations` | `read`, `write` |
| `environments` | `read`, `write`, `connect` |
| `settings` | `write` |
| `settings.sso` | `write` |
| `settings.security` | `write` |
| `plugins` | `read`, `write` |

### Resources

Path-style names. A mid-path `*` matches exactly one segment; a trailing `*` matches zero or more remaining segments, so `project/p1/*` also covers `project/p1` itself.

```
*                                   everything
project                             the project collection (list, create)
project/<id>                        a project
project/<id>/<kind>/<id>            a project child; kinds: task, sprint, doc, view,
                                    workflow, annotation, conversation, agent,
                                    environment, role, plugin
project_group/<id>                  a project group
user/<id>  role/<id>  agent/<id>  plugin/<id>  settings  sso     platform level, outside any project
service_account/<id>  git_identity/<id>  initiative/<id>
```

`iam.ParseResource` splits a name into kind, id and project. Anything with an empty segment, or whose root is not one of `project`, `project_group`, `user`, `role`, `plugin`, `agent`, `settings`, `sso`, is rejected on save.

Project-level actions (`tasks:read`, `docs:write`, ...) are checked on `project/<id>` for a collection-level request (list, create) and on `project/<id>/<kind>/<id>` for a request about one entity. Platform actions are checked on their *platform root* (`iam.PlatformRootFor`): `users` on `user/*`, `roles` on `role/*`, `plugins` on `plugin/*`, `agents` and `conversations` (chat with a global agent) on `agent/*`, `settings` on `settings`, `settings.sso` on `sso`, `projects` on `project`, `project_groups` on `project_group/*`, `files` on `file/*`, `initiatives` on `initiative/*`. An action with no platform root is checked on `*`, so only a `*` holder passes (fail closed).

A platform route that names one entity is checked on that entity (`user/<id>`, `agent/<id>`, `plugin/<id>`, ...), not on the root, so a `Deny` on it and a role limited to it apply. Use `require.PlatformEntity` (or `require.PluginInBody` when the body names the plugin), never `require.Global`, on such a route. The exception is a user's login-security settings, which are checked on `sso`.

A statement on `*` or a platform root applies at platform level. A *named* action granted on a platform root does not open a project (this is the fix for GHSA-hjcj-373w-vq8m): only `*` on `*`, or a grant on `project/...`, reaches inside projects.

`projects:create` is checked on two roots: on `project` for a project without a group, and on `project_group/<id>` for one that is created in a group or moved into it. A grant on `project` alone does not reach into a group. A grant on `project_group/...` gives nothing inside the projects of the group. `roles:assign` is checked there too, on `project_group/<id>/role/<roleId>`, for the roles that [members of a group](project-groups.md#members) get.

### Conditions

Operators: `StringEquals`, `StringNotEquals`, `StringLike` (`*` any run, `?` one character), `StringNotLike`, `In`, `NotIn`, `Bool`. All conditions of a statement must hold (AND).

Keys are *declared attributes*, validated on save against the attribute schema (`iam.AttributeSchema`, `GET /roles/attribute-schema`):

| Key | Applies to | Multi-valued |
|---|---|---|
| `principal.id`, `principal.type` (`user`, `agent` or `service_account`), `resource.id` | any | no |
| `task.sprint_id`, `task.status_id`, `task.status_category`, `task.type_id` | task | no |
| `task.assignee_id` | task | yes |
| `task.reporter_id` | task | no |
| `view.sprint_id` (`sprint_views.sprint_id`; NULL, so absent, for backlog and timeline views) | view | no |
| `doc.folder_id` | doc | no |
| `doc.ancestor_folder_ids` (the folder plus all its parents) | doc | yes |
| `agent.environment_id` | agent | no |
| `environment.type` (the runtime backend: `docker` or `kubernetes`) | environment | no |
| `conversation.environment_id` | conversation | no |
| `conversation.agent_id` (the agent a project conversation belongs to; global chats are authorized as `agent/<id>` and have no conversation attributes) | conversation | no |

A key bound to a resource kind must fit at least one of the statement's resources, otherwise the policy is rejected. A positive operator matches if any value matches; a negated one (`StringNotEquals`, `StringNotLike`, `NotIn`) only if no value matches; an absent attribute makes positive operators false and negated ones true. Attributes are loaded lazily, only when a statement references them (`iam.AttributeLoader`, registered per kind in `repository/postgres/iam_attribute_loaders.go`).

Creates and moves are judged on the attributes the request carries: `AuthorizeCreate` evaluates the new resource with the request's attributes (a role limited to Sprint 5 cannot create a task with no sprint), and `AuthorizeChange` requires an update to be allowed both before and after the change (moving a task to another sprint, a document to another folder).

### Role attachments

`role_attachments` links a role to an account (a user, an agent or a service account), either platform-wide or inside one project (`project_id`).

- `project_id NULL`: a **platform-wide** attachment.
- `project_id` set: the role applies only inside that project.
- A principal can hold **several roles** at once; permissions are the union of what each role allows, each after its own `Deny` statements. This holds for every kind of account: platform roles, and for project members roles scoped to the project.
- `project_members` rows keep membership identity (assignees, chat sessions) but carry no role. A member with no role, attached or through the project's group, sees nothing.
- **Through a project group.** `project_group_members` gives an account roles in every project of a group. The view `effective_role_attachments` is `role_attachments` plus these, one row per project, and is what the policy loader, `Control` and the member and holder lists read. `role_attachments` itself holds direct roles only, so code that writes or replaces attachments keeps using the table, and code that asks what somebody may do has to use the view. See [project groups](project-groups.md#members).
- A role named in a request must be attachable in that scope: a platform role anywhere, a project-owned role only inside its project (`422 ROLE_NOT_ATTACHABLE` otherwise).
- **Project-owned roles name only their project.** A role with an owning project may only name `project/<ownId>` or `project/<ownId>/...`; create, update and validate (`projectResourceIssues` in the role service) reject anything else with `422 ROLE_POLICY_INVALID` and an issue at `statements[i].resources[j]`. A platform role may name any resource, including specific projects or `project/*`. Migration 000067 rewrote existing project-owned roles to comply.
- A **project-role template** is a role with no owning project whose policy resources *all* have a wildcard project segment (`project/*`, `project/*/task/*`; `PolicyIsProjectTemplate`). It can only be attached per project (as a member or project agent). Attaching it platform-wide (`PUT /admin/users/{id}/roles`, `PUT /admin/agents/{id}/roles`, user creation) or making it the default role is refused with `ROLE_NOT_ATTACHABLE`, because it would grant the template's powers in every project. The workspace role pickers hide templates. A platform role that names specific projects (`project/<id>/*`) is not a template: it can be attached platform-wide and reaches exactly those projects.
- Exactly one platform role is the **default**; it is attached to every new user and new global agent, and it cannot be deleted. The default is data (`roles.is_default`), changed with `PUT /admin/roles/{roleId}/default`.

Attachments are managed as *replace-sets* (`PUT .../roles` with `role_ids`), see the API doc.

### System roles

`internal/bootstrap/defaultroles` embeds the shipped policies. Platform roles `SUPER_ADMIN` (`*` on `*`), `ADMIN` and `USER` are `is_system`. Startup seeding creates any of them that is missing and **reconciles** an existing one to the shipped policy and description, rewriting it whenever they differ, so the built-in roles always match the release. System roles **can be edited** by anyone allowed to write roles, but such an edit lasts only until the next restart; for a custom policy, create a role with another name. They **cannot be deleted** (`409 ROLE_IS_SYSTEM`). Migrations that change a shipped platform policy also set it in the database (e.g. 000104 for `ADMIN`), so the migrated policy equals the shipped one. Reconciliation is by name, so the roles migration 000064 converted keep their ids and holders. Project templates (`Admin`, `Analyst`, `Editor`, `Viewer`) are instantiated into every new project as project-owned roles (`PROJECT_ID` replaced by the real id); the project `Admin` is `is_system`.

`ADMIN` has everything except managing users and workspace roles: `*` on projects (`project`, `project/*`), global agents, plugins, workspace settings, git identities, general files, initiatives and project groups, and read-only access to users, service accounts and workspace roles. It does not hold `users:write`, `users:delete`, `roles:write` or `roles:assign` on the platform roots, nor `service_accounts:write`, `settings.sso:write` and `settings.security:write`; the last two are root-equivalent and would let it get around those limits. `USER` has `users:read` on the platform roots, and `conversations:read` and `conversations:write` on `agent/*`, which let every account with the default role chat with global agents. `ADMIN` is written as Allow statements only (no Deny), because a Deny would also bind a person who holds ADMIN together with SUPER_ADMIN. Its project access is an explicit `project/*` grant, not a side effect of a platform-root grant (see GHSA-hjcj-373w-vq8m above).

### Root-equivalent actions

Neither saving a role (create, edit, make it the default) nor attaching one asks the caller to hold what the role grants (controlling an account does compare permissions; see [Controlling an account](#controlling-an-account)). *Saving* needs `roles:write` on the role's scope; *attaching* is a `PassRole`-style operation with its own gate (below). Both are therefore powerful actions, listed here.

Some actions let their holder give themselves everything, so holding one is holding `*`:

- `roles:write`: define or edit any role, and choose the default (new accounts start with it). Narrowing its resources to certain platform roles does not contain it: whoever may edit a role can write `*` on `*` into it, and gets everything if they hold that role. Only [project-owned roles](#role-attachments) are bounded, to their project, so on those it is full control of that project;
- `roles:assign`: attach or detach roles, their own account included. It works like AWS IAM `iam:PassRole`: the *resource* of the statement says which roles the holder may hand out, so on `*` (or `role/*`) it is root-equivalent, while scoped to one role id it is not (see [Assigning roles](#assigning-roles-rolesassign));
- `settings.security:write`: set the login policy or reset an account's MFA / IP allow-list, which removes the protection on that account (checked on `sso`);
- `settings.sso:write`: configure an SSO provider that links accounts by email and sign in as anyone (see [SSO](../guides/sso-oidc.md));

Only `SUPER_ADMIN` is seeded with them (`ADMIN` holds none of them: it reads users and roles but cannot write or assign them). The engine does **not** bound a role author by their own grants: there are no escalation guards on `POST/PUT /admin/roles`, the project role routes or `PUT /admin/roles/{roleId}/default` (the former `GrantablePolicy` / `GrantableRoleInPath` middleware and `iam.CanGrant` were removed). The only content check is that a project's own role names resources inside that project (`422 ROLE_POLICY_INVALID`). Treat `roles:write` and `roles:assign` as root.

- **Last full access.** A change (updating or deleting a role, replacing attachments, deleting a user) that would leave no platform-wide attachment of an unconditional `*` on `*` Allow to a user who can sign in is refused with `409 ROLE_LAST_FULL_ACCESS`. A workspace that had no such holder to begin with is not blocked.

### Assigning roles (`roles:assign`)

Assignment follows `iam:PassRole`. A caller holding `roles:assign` may assign **any role they are authorized for**; they do not need to hold the role's permissions. The *resource* of the `roles:assign` statement defines which roles may be assigned, so an administrator can scope it to one role, to the roles of one project, or to all roles.

`middleware.RequireAssignRoles` (`guards.AssignRoles`, `AssignMemberRoles`, `AssignNewProjectPrincipalRoles`) authorizes `roles:assign` on the resource of **each affected role**:

| Scope | Routes | Resource per role |
| --- | --- | --- |
| Platform | `PUT /admin/users/{userId}/roles`, `/admin/agents/{agentId}/roles`, `/admin/service-accounts/{serviceAccountId}/roles` | `role/<roleId>` |
| Project | `PUT /projects/{projectId}/members/{memberId}/roles`, `POST /projects/{projectId}/members`, `POST /projects/{projectId}/agents` (with `role_ids`) | `project/<projectId>/role/<roleId>` |

- The project form is used for **every** role id, whoever owns it (a project role, a workspace role or a template): the attachment lives in project P, so the role is judged as seen inside P.
- *Affected roles* are the symmetric difference of the roles the target holds now and the request's `role_ids`: added roles and removed roles need the permission; unchanged ones need nothing. Clearing with `role_ids: []` needs it for each role removed. The current set is read through a small lookup (`RoleLookup`, implemented by the role repository: `AccountRoleIDs` and `MemberRoleIDs`).
- Ids that name no role are checked like any other and, once allowed, reach the service, which answers `422 ROLE_NOT_ATTACHABLE`. A body that does not decode passes through for the handler's `400`. `POST /members` and `POST /agents` without `role_ids` assign nothing and need no `roles:assign` (only their own gate).
- The gate sits next to the route's other gates, it does not replace them: global agent roles still need `agents:write` on `agent/<id>`, project agent creation still needs `agents:write` and `project.members:write`, and adding a project member still needs `project.members:write`. Changing an existing project member's roles (`PUT .../members/{memberId}/roles`) is only role assignment: `roles:assign` per role, nothing else. Migration 000068 added `roles:assign` next to `project.members:write` in existing Allow statements that reach role resources, so roles that could change member roles before still can. Fail closed: a lookup or authorizer error is `500`, a refusal `403 FORBIDDEN`.
- `PUT /project-groups/{groupId}/members/{accountId}` passes the same gate with the resource `project_group/<groupId>/role/<roleId>`, next to `project_groups:read` and `project_groups:write` on the group; its answer shows the member with all their roles there. It is one route for adding, changing and removing (`role_ids: []`), so taking a role is checked as well as giving one. `roles:assign` on `project/...` or `role/...` does not reach it, and a grant on `project_group/...` assigns nothing in a single project. Whoever may assign a role in a group may give it to themselves, in all of the group's projects.
- Shipped roles: the project `Admin` (`*` on `project/<id>/*`) can assign any role inside its project; `Editor` and `Viewer` hold no `roles:assign`; workspace `ADMIN` does not hold it; `SUPER_ADMIN` holds everything.
- A request that changes nothing (every `role_ids` entry unchanged) needs no `roles:assign`, but still passes through the route's other gates.

### Moving a project between groups

`PUT /projects/{projectId}/group` needs `projects:write` on the project and passes the `ProjectMove` gate, which asks for:

1. `roles:assign` on **every** role inside the project, `project/<projectId>/role/*`, with no `Deny` in the way;
2. `projects:create` on the target group, `project_group/<groupId>`. Taking a project out of its group needs only the first.

The first rule cannot be asked with `Authorize`, which answers for one resource. `Authorizer.AuthorizeAll` answers whether a role covers a whole resource pattern. A conditional `Allow` does not count and a conditional `Deny` does, so it errs towards refusing. The project `Admin` and workspace `ADMIN` roles pass. Someone who may assign only some of the project's roles does not. See [project groups](project-groups.md#moving-a-project).

### Controlling an account

A user, an agent and a service account are all **accounts**, and one rule covers them. Whoever can act as an account can use its roles, so an operation that would let the caller do that needs more than its own action: it needs **control** of the account (`require.Control("<id param>")`, `iam.Authorizer.Controls`). For every role the account holds platform-wide or directly in a project, the caller

- holds that role: it is attached to them in that scope (or platform-wide), or their other roles allow everything it allows there, or
- may `roles:assign` it there.

Roles held through a **project group** are judged once for each role in each group, not in the projects that give them today. The group can get any project later, and whoever controls an agent can widen its allow-list (`allowed_project_ids`). So these roles count also while the group has no project, or the allow-list names none of its projects. For every one of them the caller

- holds that role, or roles that allow everything it allows in any project, platform-wide or in the same group (an agent as the caller: platform-wide only, as its own allow-list can keep the roles of its groups from it), or
- may `roles:assign` it in that group (`project_group/<id>/role/<roleId>`) or in every project (`project/*/role/<roleId>`).

Holding or assigning the role only in the projects the group has now is not enough.

No role is exempt, the default one included. An account holding no roles needs nothing extra, and an account always controls itself.

| Account | Operations that need control |
|---------|------------------------------|
| User | resetting the password; changing the email through `PATCH /admin/users/{userId}` (single sign-on can link accounts by email, so a rename needs no control) |
| Agent | updating it; adding, changing or removing MCP servers, skills and env vars; setting Git triggers; minting its key or bridge token |
| Service account | minting a key |

Reading and taking authority away (delete, revoke a key) need no control. Resetting a user's MFA or IP allow-list is not gated by it either (`settings.security:write` is root by itself). `TestEveryAccountChangeNeedsControl` fails when a new writing route under an account has neither the gate nor a listed exemption.

Permissions are compared pattern by pattern: every action and resource pair a role allows needs an unconditional `Allow` of the caller's that covers it, and no `Deny` in that same role may overlap it (conditions on the target role only narrow it, so they are ignored). The comparison is literal, so a role that lists a resource the caller's roles do not is not covered, even if no route checks that pair.

Creating an account follows the same rule for the role it starts with: `POST /admin/users` and `POST /admin/agents` also require the caller to hold, or be able to `roles:assign`, the default role (`require.GrantDefaultRole()`), since the caller chooses the user's password or the agent's prompt and model endpoint. Built-in `ADMIN` has no `roles:assign` on workspace roles, but it covers everything the shipped `USER` role allows (`TestAdminAllowsEverythingUserAllows`), so it can create global agents while `USER` is the default.

### Plugin actions

A plugin declares its actions in `customPermissions[].key` of its manifest. Each key is an IAM action `<namespace>:<verb>` where the namespace is the last dot-segment of the plugin id with `-` replaced by `_` (`com.paca.time-logging` gives `time_logging:manage_all`); it cannot redeclare a built-in action or another plugin's. The registry holds a plugin's actions while it is installed (`Registry.SetPluginActions`); role policies may name them and the role editor lists them. A plugin's own action is checked on `project/<projectId>/plugin/<pluginId>` inside a project, so a role can grant it in one project, and on `plugin/<pluginId>` outside any project; the workspace-wide effective actions (`Authorizer.EffectiveActions` with no project) include them too, evaluated on `plugin/<pluginId>` (`Registry.PluginOwner` finds the owner), so a `*` holder sees them. `customPermissions[].scope` is `project`, `global` or `both` (listed in the project and the global role editor). Route middleware is `requireActions`; `requirePermissions` is rejected. See [backend plugin system](../plugins/backend-plugin-system.md#route-middleware-policy).

**Agents and service accounts.** Every caller is one account (`accounts`): a user, an agent or a service account. A request is judged by the role attachments of the account its credential proves, and by nothing else: an agent authenticates with its own API key, a service account with one of its keys, a user with a session or a key. There is no shared agent key and no header naming another account (`X-Agent-ID`, `X-Actor-User-ID` mean nothing), so an agent can only do what its own roles allow, never what the human chatting with it could. The same holds for plugin `permission_check` and `db_query`/`db_exec` (GHSA-g6mx-8g92-w9v5).

## Authentication and principals

`applyAuthn` is the single place that turns a credential into an account: a session token (cookie or Bearer) is a user; an API key (`Authorization: ApiKey` or `X-API-Key`) resolves through `api_keys` to the account that owns it, whatever its kind, and a deleted account's key does not resolve. The result is a `Principal{AccountID, Kind, Method}` in the request context (`middleware.PrincipalFrom`); `IAMPrincipalFrom` turns it into the `iam.Principal` the authorizer judges.

- **An agent is whoever its API key proves.** A person generates a key for an ACP agent (`POST .../mcp-agent-key`, an `api_keys` row named `MCP key`, shown once). For the agents `services/agent-runner` runs, the runner provides the key itself (`AgentKeyRepository.APIKeyFor`): an `api_keys` row named `agent-runner`, derived as `HMAC-SHA256(ENCRYPTION_KEY, agent id, revocation epoch)` so it is the same on every call and only its hash is stored. Stability matters because a sandbox bakes `PACA_API_KEY` into its environment; a random key per conversation would make the sandbox look stale and be recreated each time. Revoking the row moves the agent to the next epoch, so **revoking rotates the key rather than cutting the agent off**; to stop an agent, delete or disable the agent. Anyone holding `ENCRYPTION_KEY` can derive every agent's key.
- **Key management needs a session.** `RequireJWTAuth` guards minting and revoking a service account's keys, so a leaked key cannot create more credentials.
- **Minting a key needs control of the account.** A key lets its holder act with the account's roles, so `POST /admin/service-accounts/{id}/api-keys` and the agent credential routes (`POST /admin/agents/{agentId}/mcp-agent-key` and `acp-bridge-token`, and their `/projects/{projectId}/agents/{agentId}/…` twins) require [control](#controlling-an-account) on top of their own action, and a session. `service_accounts:write` or `agents:write` alone cannot borrow a more privileged account's access. `ADMIN` covers `USER`, so it can mint credentials for a global agent holding only that.

### Service accounts

IAM action domain `service_accounts` (`read`, `write`) on resource root `service_account/*`; `principal.type` also accepts `service_account`. The `user/` and `agent/` resource names are unchanged, so no stored policy breaks. Built-in `ADMIN` does not get the new actions; `SUPER_ADMIN` holds them through `*`. Assigning a service account's roles needs `roles:assign` per role added or removed, like users and agents. A new service account holds no role, has no `users` row so it cannot sign in, and cannot manage credentials. Deleting it soft-deletes the account, revokes its keys and removes its attachments and memberships. It joins a project with `POST /projects/{id}/members` and `service_account_id`; project-scoped roles apply only while it is a member. Endpoints: [service accounts API](../api/service-accounts.md).

## Where it is enforced: the router

`internal/transport/http/router/router.go` builds each route with a gate from `guards.go`. Every gate checks **all** the actions it is given, on the resource it names, through the IAM authorizer:

```go
require := newGuards(deps)

r.With(require.Global(iam.ActionUsersWrite)).Post("/users", h.CreateUser)
r.With(require.Project(iam.ActionSprintsWrite)).Post("/", h.CreateSprint)
r.With(require.ProjectEntity("task", "taskId", resTask, iam.ActionTasksRead)).Get("/{taskId}", h.GetTask)
r.With(require.Environment(iam.ActionEnvironmentsConnect)).Post("/ssh-keys", h.AddSSHKey)
```

| Gate | Checks the actions on |
|---|---|
| `Global(a...)` | each action's platform root (`user/*`, `role/*`, `settings`, ...) |
| `Project(a...)` | `project/{projectId}` (list and create routes, project-wide settings) |
| `ProjectOrWorkspace(a...)` | `GET /projects/{projectId}` only: `projects:read` on `project` (the workspace-wide grant) or the actions on `project/{projectId}` |
| `ProjectEntity(kind, idParam, ...)` and `TaskByNumber` | `project/{projectId}/<kind>/{id}`: tasks, docs, sprints, views, workflows, annotations, conversations |
| `Environment(a...)` | `project/{projectId}/environment/{environmentId}` |
| `AgentUse(a...)` | `project/{projectId}/agent/{agentId}` (chat sessions of an agent) |
| `ChatEnvironment()`, `SessionEnvironment()` | `environments:read` on the environment a chat will run in |
| `ConversationAgent(a)` | the project conversation the URL names, reached through its agent: the role that allows it must not `Deny` `project/{projectId}/agent/{agentId}`; on every by-id conversation route |
| `ConversationEnvironment()`, `RetryEnvironment()` | `environments:read` on the environment a message to a conversation drives, or a retry will run in (the agent's default) |
| `ConfigBundleExport()` | `agents:read` and `workflows:read` on each agent and automation a bundle export names |
| `PlatformEntity(root, idParam, ...)` | `user/{userId}`, `role/{roleId}`, `agent/{agentId}` |
| `ConversationByID(idParam, a...)` | the conversation the URL names without a project: `project/<P>/conversation/<C>`, or `agent/<A>` for a global chat |
| `GlobalChatSession(idParam, a...)` | `agent/<A>`, the agent of the global chat session the URL names |
| `ProjectRoleCollection`, `ProjectRole` | `project/{projectId}/role/*` and `.../role/{roleId}` |
| `TaskCreate`, `TaskChange`, `DocCreate`, `DocChange` | the attributes a request body sets (sprint, status, type, reporter, assignees, folder), old and new. A new task with no `reporter_id` is judged with the caller as its reporter |
| `ViewCreate`, `ViewReorderItems` | a new view's sprint (the `sprint_id` query parameter; none for backlog and timeline), and every view id in a reorder body |
| `TaskPositionItems` | `tasks:write` on each task named in the items of a bulk task-position update |
| `TaskBulkChange` | `tasks:write` on each task named in `task_ids` of a bulk update, plus the sprint, status, type and assignees the body sets, before and after, on each task (as `TaskChange`). `add_assignee_ids` is checked as the task's current assignees plus the added ones |
| `TaskBulkItems` | `tasks:delete` on each task named in `task_ids` of a bulk delete |
| `Control(idParam)`, `ControlForEmail(idParam)` | every role the account holds, in any project or project group (see [Controlling an account](#controlling-an-account)) |
| `GrantDefaultRole` | the default role, which a new user or global agent starts with (same section) |
| `AssignRoles(idParam)` | `roles:assign` on `role/{roleId}` for each role the request adds or removes |
| `AssignMemberRoles`, `AssignNewProjectPrincipalRoles` | `roles:assign` on `project/{projectId}/role/{roleId}` for each role the request adds or removes |

**Entity-level gates.** Gating a by-id route on the entity (not just the project) is what makes a `Deny` on one agent, an `Allow` limited to one sprint's tasks, or a condition on a task's attributes apply to every route that touches it. `Environment` and `AgentUse` cover *every* route on one environment or agent, so restricting an environment is a single `Deny` on `project/<p>/environment/<id>`.

**Global chat.** Chatting with a global agent outside any project needs `conversations:read` (list sessions, read a conversation and its events, heartbeat) or `conversations:write` (start, message, stop, pause, rename, delete) on the agent, `agent/<id>`. A route that names only a session or a conversation looks it up to find the agent. A missing one, or a project's session, is checked on `agent/*`: a caller who holds the action there gets the service's `404`, everyone else a `403`. The agent API routes that read a conversation by id (`GET /agents/me/conversations/{conversationId}` and its events) do the same. The services still limit every session and conversation to the caller's own. The two routes without an agent, `GET /agents/conversations` and `POST /agents/resolve-auto`, need the action on `agent/*` and are then scoped (see below).

**A gate requires all the actions it is given.** An operation that crosses two capabilities lists both. Creating a project agent also binds roles, so it requires `agents:write` and `project.members:write`; creating a task from an annotation requires `annotations:write` and `tasks:write`.

**A privileged operation gets its own route.** Do not hide one behind an optional field of a route with a weaker gate. A user's roles are changed only by `PUT /admin/users/{userId}/roles` (`roles:assign` on each role concerned), a global agent's only by `PUT /admin/agents/{agentId}/roles` (the same, plus `agents:write` on the agent); user and agent create/update refuse a role field. Making a role the default is `PUT /admin/roles/{roleId}/default` (`roles:write`).

Other middleware add conditions on top of a gate, never instead of it: `RequireFreshPassword`, `RequireJWTAuth` (no API keys).

### List endpoints: SQL-pushdown scoping

A route gate on `project/<p>` cannot hide individual children. List endpoints therefore ask `Authorizer.ListScope(principal, action, projectID, kind)`, which compiles the principal's grants into a predicate tree (`iam.Node`: `True`, `False`, `And`, `Or`, `Not`, attribute conditions) over resources of that kind. Handlers attach it with `scopedContext` and the repository translates it to SQL **inside the list query**, so filtering happens before pagination, counts and sums, never on a fetched page. `Unrestricted()` skips the clause, `DeniesAll()` returns an empty page without querying, and an error fails the request closed. Kinds scoped this way: `agent`, `environment`, `task`, `doc`, `sprint`, `view`, `workflow`, `conversation`, `annotation` (including "assigned to me" task lists). Each kind has a column map in `repository/postgres/iam_scope.go` naming the SQL behind every attribute the schema declares for it; annotations declare none, so only `resource.id` (an Allow or Deny naming one annotation) is expressible and any other key fails the request closed. Callers outside a request (workers, internal services) carry no scope and are unrestricted.

Some queries show several kinds at once, or an entity reached through another, and take more than one scope:

- **Activity logs** (`GET /projects/{projectId}/activities` and an agent's `.../activities`). An entry about a task, document, sprint, view, automation, environment or agent is listed only if the caller may read that entity (`activity_scope.go`). Entries about members, roles and the project follow the route's gate alone. When a condition reads an attribute of an entity that no longer exists, its entries are left out.
- **Conversations.** A role needs no `Allow` on the agent, but its `Deny` on an agent closes that agent's conversations: the by-id gates use `AuthorizeThrough`, and the project list `ListScopeThrough`, which folds the agent `Deny`s into the conversation scope. The permission probe realtime asks before delivering an event judges a conversation the same way. A `Deny` with a `conversation.*` condition is judged on the conversation only.
- **Configuration bundle export.** The route gate authorizes the agents and automations the request names. An automation that travels with a named agent is left out unless the caller may read it, and an export that would have to include an agent the caller may not read is refused.

Two more reads follow the task scope because they expose tasks indirectly:

- **Task positions.** `GET /projects/{projectId}/views/{viewId}/task-positions` (and the `view_id` lookup inside the task list) returns only the manual positions of tasks the caller may read (`tasks:read`), filtered in the query. The bulk write `PUT .../task-positions` names its tasks in the body, so the `TaskPositionItems` gate checks `tasks:write` on every named task and refuses the whole request if any is denied.
- **A task's files.** The files in a task's folder are its attachments, and a role can hold `files:write` without `tasks:write` on every task. So a `/files` route that changes something in such a folder also has the `FileTask` gate: `tasks:write` on `project/<id>/task/<id>`. A move stays within one task, so it is checked on the node that moves.
- **Documentation folders.** `doc` policies name documents, not folders, so a route that acts on a whole folder cannot be decided on the project alone. The `DocTree` gate (moving or trashing a folder through the docs API; moving, trashing, restoring and purging it through Files) checks `docs:write` (`docs:delete` to trash or purge) on every document in it, and on each of its folders as a place documents are in (so a `Deny` covers an empty folder too). A move, or a restore that lands at the top because the parent is in the trash, is checked both where the folder is and where it goes. Trashing or purging a locked managed copy, alone or inside a folder, also needs what unlocking it needs: being the account that locked it, or `docs:lock` on it. Folder ancestors are read with trashed folders included, so a folder condition still applies to what is in the trash.
- **Bulk task edits.** `POST /projects/{projectId}/tasks/bulk-update` and `POST .../tasks/bulk-delete` name up to 500 tasks in `task_ids`. Their gates (`TaskBulkChange`, `TaskBulkItems`) authorize every named task as the single-task route would, and refuse the whole request if any task is denied. A task that passes the gate but fails on its own (blocked by an open task, an epic given a parent, deleted meanwhile) is reported in the response's `failed` list while the others are still changed.
- **Global chat.** `Authorizer.ListPlatformScope` is `ListScope` for platform resources. The caller's own global conversations (`GET /agents/conversations`) and the agents Auto mode picks from (`POST /agents/resolve-auto`) are limited to the global agents the caller may read or write conversations on, using the `agent` scope because a global chat is authorized on its agent.
- **Lists that span projects.** The workspace open-task and agent counts (`GET /projects/workspace-stats`), the daily history of the open tasks (`GET /projects/workspace-trend`), the task results of the workspace search (`GET /search`) and "my tasks" cannot use one project's scope. `Authorizer.ListScopes` compiles one scope per project from a single fetch of the caller's grants, and the handler attaches them with `iam.WithProjectScopes`. The repository turns them into one predicate per project, OR-ed (projects that are unrestricted share an `IN` list). A project with no scope, or a deny-all one, contributes nothing, so a caller who may read no task in a project does not see that project's tasks counted. The agent count uses `agents:read` in the same way, and counts an agent that is in several projects once.

Annotation by-id routes (`/annotations/{id}` and every route nested under a port forward) are gated on `project/{projectId}/annotation/{annotationId}`; the nested ones keep their `Environment` gate as well, so both a `Deny` on the environment and one on the annotation apply. Both annotation list routes (the project-wide search and the per-port-forward list) are scoped to the readable annotations.

### What is not decided in the router

- **Which results a caller sees** beyond the list scoping above. `GET /projects`, `GET /projects/workspace-stats` and `GET /projects/workspace-trend` are open to every authenticated user and return every project to a holder of `projects:read` on `project`, and only the caller's own projects otherwise (a data-scoping query inside the handler). The workspace open-task count and its history are further limited to the tasks the caller may read in each project, and the agent count to the agents they may read (see the list scoping above).
- **Project groups.** `GET /project-groups` is open to every authenticated user. It returns a group only to a caller who sees a project in it (the rule of `GET /projects`), or who holds `project_groups:read`, `project_groups:write` or `projects:create` on it. `roles:assign` on a group is listed in its `actions` but does not make it visible. Being a member of a group that has no project shows nothing. The filter runs in the query, and `project_count` counts only projects the caller sees. `GET /users/me/project-shortlist` is open as well and holds only projects `GET /projects` would list.
- **Asking for access.** `POST /projects/{projectId}/access-requests` is open to every authenticated user: whoever asks holds nothing in the project. It always answers `204`, so it does not tell whether a project exists. The handler gives no access: approving is adding the member (`POST .../members`, or through the project group, each with its own gates), and listing and declining requests need `project.members:write`.
- **Picking a global agent.** `GET /agents` lists the global agents to every authenticated user, with only what is needed to pick one, also when the caller may not chat with them: the project "add member" dialog uses it too. With `chattable=true` it is scoped like the lists above, to the agents the caller holds `conversations:write` on. `GET /agents/llm-models`, `GET /agents/skill-templates` and an agent's own `GET /agents/me/global-permissions` and `/me/projects` are open as well.
- **Workspace search.** `GET /search` is open to every authenticated user and decides what it returns inside the handler, from the same project set: projects the caller holds `projects:read` on; tasks they may read in each project (the list scoping above); and people who are live members of a project whose member list the caller may read (`project.members:read`), so a regular user finds only their teammates. A user admin (platform-wide `users:write`) finds every user. `users:read` does not lift the team limit, because the built-in default role (`USER`) gives it to everyone. The per-project checks are answered with one `Authorizer.AuthorizeMany` call; an authorizer error is a `500`, never a wider result.
- **Plugin routes.** A plugin declares its middleware policy in its manifest, applied when the request arrives (`PluginHandler.applyPluginRouteMiddlewares`, `requireActions`).
- **"My permissions" endpoints** (below) report effective actions for the caller; they gate nothing.

### Effective actions for the UI

`Authorizer.EffectiveActions(principal, projectID)` returns the registered actions the principal may perform on `project/<id>` (or, with no project, the platform actions on their platform roots). In a project an action is included when it is allowed on the project itself *or possibly allowed on some child* (an `Allow` that ignores conditions, honoring only unconditional `Deny`), so a role limited to one sprint's tasks still shows the Tasks UI. It is used to show or hide UI only, never to authorize. The realtime service uses the same list to decide which project rooms a socket may join, so a role limited to one sprint's tasks still gets live updates: a room is a prefilter, and every event is then checked on its own resource (below). Endpoints: `GET /users/me/global-permissions`, `GET /projects/{projectId}/members/me/permissions` and, for an agent key, `GET /agents/me/global-permissions`; all return `{"actions": [...]}`. The project endpoint also returns `"member"`, whether the caller has an active membership in the project: some actions (chatting with the project's agents, commenting) need one, and a workspace-wide role such as the super admin's `*` grants the actions without making the caller a member, so the UI uses it to explain why those actions are unavailable.

### Realtime events

Every event on the realtime channel names what IAM must allow before a client sees it. `events.AuthzFor` derives an `authz: {action, resource}` pair from the topic and the entity the event is about (an update to one task is `tasks:read` on `project/<p>/task/<id>`; an event with no single subject, or about something IAM has no resource kind for, is checked on `project/<p>`), and `Fanout` / `events.PublishRealtime` put it in the envelope. `TestEveryTopicIsClassified` fails when a topic has neither a rule there nor an entry in `notRealtimeTopics`, so a new topic cannot skip IAM. The same descriptor is stored in the project's change log, so the resumable feed is authorized exactly like a live event, and a replay is judged by what the account may read *now*: a change the account may not read arrives as a bare `{seq, skip}` (keeping its sequence gapless), and an account that holds nothing in the project, a non-member or a member who lost every role, gets no feed at all, because even the skips would reveal how active the project is. An entity attached to a change (a task, a sprint) is the same for every viewer and is covered by the event's own check; nothing personal to the actor is attached. Which of a project's rooms a socket joins comes from the effective-actions list above: `projects:read` gives the `project` room (name and settings), `project.members:read` the `members` room and `agents:read` the `agents` room, next to the `<domain>:read` rooms.

`POST /projects/{projectId}/members/me/permissions/check` answers, as the caller, whether each `{action, resource}` pair is allowed (`ProbeAccess` middleware evaluates through `Authorizer.AuthorizeMany`, the handler only writes the answers). It reports and gates nothing, like the other "my permissions" endpoints. A change to a role or its attachments is announced on the realtime channel as `iam.changed` (`events.NotifyIAMChanges` wraps the authorizer's invalidator, so the policy cache is dropped first); `services/realtime` then drops its cached answers and re-syncs its open sockets, so a revoked grant stops delivering at the next event. The notifier also bumps the `paca:iam:epoch` counter before it announces, and the announcement carries the value: Pub/Sub keeps nothing, so each realtime replica polls the counter and treats a value it has not seen as a missed announcement. [Realtime service](../../services/realtime/README.md#authorization) describes the consuming side.

## How the web app mirrors it

The UI mirrors the actions the API requires, read from the effective-actions endpoints (`useCanAssignGlobalRole()` is `roles:assign` plus `roles:read`; `useCanAssignProjectRole()` is `roles:assign`: it alone enables editing an existing member's roles; adding a member or project agent also needs `project.members:write` / `agents:write`). There is no endpoint that lists which roles one may assign: the UI offers all roles, and a role outside the caller's `roles:assign` resources is refused with `FORBIDDEN`, which the role dialogs show as an error. The server stays the authority.

The role dialog has a **Simple** view (a checkbox per known action) and an **Advanced (JSON)** view; both edit one policy. A policy the checkboxes cannot express (several statements, a `Deny`, conditions, specific resources, actions the catalogue does not list) opens in Advanced only. See [Roles and policies](../guides/roles-and-policies.md#simple-and-advanced-editors).

Choosing roles for an account or agent is a separate request made once it exists (`PUT .../roles`). If it fails the account or agent is **not** rolled back: it keeps the default role, the step shows the error and offers a retry.

## Adding or changing a route

1. **Pick the action** for what the operation *does* from `iam.BuiltinActions()` (add a new constant and list it in `BuiltinActions()` if the capability is genuinely new; a plugin adds its own via its manifest). If the route also grants something of its own (a role, membership, shell access), list that action too.
2. **Pick the resource** by choosing the gate: `Project` for project-wide and collection routes, `ProjectEntity`/`Environment`/`AgentUse` for a route addressing one entity, `Global`/`PlatformEntity` for platform routes. Prefer the entity gate on every by-id route so a `Deny` or condition on the entity applies. If the request body sets attributes a condition can reference (sprint, folder), add the matching create/change gate.
3. **Lists:** if the route lists children, apply the caller's list scope (`scopedContext`) and make the repository honor `iam.ScopeFrom`, otherwise a `Deny` on one child will not hide it.
4. **Accounts:** a route that writes to a user, agent or service account, and could let the caller act as it (credentials, what it executes, where it sends data), needs `require.Control("<id param>")` next to its action gate. A route that creates a user or global agent needs `require.GrantDefaultRole()`. A new id parameter for an account goes in `accountParams`, and a route that needs no control goes in `controlExempt` with the reason (`router/control_coverage_test.go`).
5. Do not check permissions in the handler or the service, even for rules that depend on data. Add or extend a gate, or express the rule in role definitions.
6. **Child ids:** the gate authorizes the ids in the URL. The code behind it must still check that every other id (a comment, a link, a webhook target) belongs to them.
7. If it is open to any authenticated user or public by design, add it to `openRouteGroups` in `router/authorization_test.go` with the reason. Otherwise `TestEveryRouteIsGuarded` and the route coverage test fail.
8. Add the row to `docs/api/http-design.md` (and `docs/api/roles-and-policies.md` for role endpoints).
9. If the operation can hand out or raise authority (a role, a membership, a credential), ask what its action lets the holder reach, and whether `Control` or `AssignRoles` bounds it. One that can still reach root is root-equivalent: keep it off every built-in role except `SUPER_ADMIN`, and make sure it is only given to trusted roles; a resource-scoped gate such as `roles:assign` can limit which existing roles it reaches.

## Safety nets

```bash
cd services/api && go test ./internal/... ./test/integration/
```

- `router/route_coverage_test.go` walks the route table: every route that is not reviewed as open must declare a gate, and reports the resource it authorizes. `router/authorization_test.go` (`TestEveryRouteIsGuarded`) calls every route as an authenticated caller with no roles (must get 403) and as an anonymous caller (must get 401).
- `router/guards_test.go` and `guards_iam_test.go` pin what each gate means.
- `router/control_coverage_test.go` fails when a route changes an account without `require.Control`, or creates one without `require.GrantDefaultRole`.
- `internal/platform/authz/iam` tests cover wildcard matching, Deny precedence, project-scope intersection, each operator, malformed policies failing closed, list-scope compilation versus `Evaluate`, and named regressions (GHSA-hjcj-373w-vq8m, GHSA-g6mx-8g92-w9v5).
- `internal/bootstrap/defaultroles` tests keep every shipped policy valid and pin what each platform role and project template may do.
- `test/integration/iam_migration_test.go` replays the legacy-to-IAM migration against fixtures with every old role shape and compares allow/deny per principal.
- The e2e suites run against a real database: a user whose roles lack an action is refused everywhere that action is needed.

## Behaviors worth knowing

- There are no public projects and no anonymous access to project data: every project route needs a signed-in caller. The workspace-wide `projects:read` on `project` shows the project itself (`GET /projects/{projectId}`, and the project list), never what is inside it: tasks, documents, sprints and the rest are judged on their own resources, so a `Deny` or an `Allow` limited to some children always applies.
- `GET /projects` decides between "all projects" and "my projects" from the authenticated account, so an agent or service account sees the projects it is a member of unless a role gives it the workspace-wide `projects:read`.
- Restricting an agent or environment is no special feature: it is a `Deny` inside each role that grants the access (see the guide). Migration 000064 does **not** convert legacy restricted agents/environments: they become open to everyone their roles allow, and an administrator recreates each restriction (see the [guide](../guides/roles-and-policies.md#restrict-an-agent) and [Upgrading](../deployment/README.md#upgrading-to-iam-authorization-migrations-000064-000068)).

## Known limits

- **An agent's key is in its sandbox.** `services/agent-runner` sets `PACA_API_KEY` in the sandbox environment and the key is stable until revoked, so anyone who can make the agent run a command, or open a shell (`environments:connect`) on its environment, can likely read and keep it. Short-lived per-run tokens would close this; they are not built.
- **Using an agent lends its authority.** A caller with `conversations:write` on an agent can have it do anything the agent's roles allow. A run is not intersected with the person's permissions.
- **Automations run as the system.** `workflows:write` lets its holder have the engine change tasks and sprints, start any agent in the project and send HTTP requests, whatever else their roles allow or deny. No node is checked against the author, the activator or whoever fired the trigger. It is not root-equivalent, but it is a powerful action: see [Automation workflows](automation-workflows.md#what-workflowswrite-lets-someone-do).
- **Control is checked when the change is made.** Configuration added to an agent before it was given a role still runs afterwards: whoever assigns a role to an agent vouches for its current setup.
- **No account-wide block.** A `Deny` limits its own role only.
- **Global chat with one agent.** A role that allows `conversations:*` only on `agent/<id>` can chat with that agent through the by-id routes, but `GET /agents/conversations` and `POST /agents/resolve-auto` need the action on `agent/*` and refuse it, and `GET /users/me/global-permissions` does not list the actions. To allow some agents only, allow `agent/*` and deny the others by id in the same role.
- **Global chat events are not re-checked.** Live events of a global chat go to its owner's own realtime room, which is keyed by account and not by permission. Someone who loses the permission while a chat is running still receives that chat's events, but no longer reaches it through the API.

## Design notes

Why the model looks the way it does. These are the decisions that are easy to undo by accident.

**Native engine, one-shot migration.** The policy engine is plain Go (`internal/platform/authz/iam`), not an external policy service, and there is no runtime translation layer: routes declare IAM actions directly, the registry is seeded from an explicit action list and the roles API accepts only IAM policy JSON. Knowledge of the old flat keys (`tasks.write`) lives in exactly three places: the SQL migrations (000064 converts stored roles, 000065 converts plugin manifests, 000066 relaxes legacy columns) and the web app, which owns the friendly permission catalogue and the conversion between checkboxes and policy JSON. Two test files keep a frozen copy of the old resolver purely to verify migration 000064. Migrations are up-only; rollback means restoring a backup.

**Default deny; `Deny` is a boundary of its role.** The only way to get access is a matching `Allow`. A `Deny` beats the `Allow`s of its own role, which makes "everything except" expressible without `NotAction`/`NotResource` (deliberately left out, as were policy variables, time/IP condition keys and permission boundaries), and it does not reach other roles, so adding a role can only add permissions. The price is that there is no account-wide block: to keep someone out of something, no role they hold may allow it. The engine fails closed: unknown action, malformed stored policy, store or attribute-loader error all deny. Role names and the JWT `ADMIN` claim confer nothing, because the old model's name-based shortcuts were a recurring source of bypasses.

**Actions are `domain:verb`.** A fixed two-part shape lets a policy say "everything about tasks" (`tasks:*`) without a general glob language, lets the registry validate every name on save, and lets plugins namespace their own actions (`time_logging:manage_all`). The mapping from old keys is mechanical (replace the last `.` with `:`). Only `*` and `domain:*` are wildcards; an action absent from the registry is rejected at save and denied at evaluation, so a typo can never silently grant or silently do nothing.

**Resources are paths.** A path (`project/<id>/task/<id>`) makes scope part of the grant: a statement on `*` applies everywhere, one on `project/<id>/...` only inside that project. This replaces the old rule "a global role counts inside a project only if it holds `*`" (GHSA-hjcj-373w-vq8m) with something visible in the policy itself. A mid-path `*` is exactly one segment, a trailing `*` is zero or more, so `project/p1/*` also covers `project/p1`.

**Conditions use declared attributes.** Condition keys are not free-form: each is registered in the attribute schema with a value type, a loader (for single-resource checks) and a SQL mapping (for list endpoints). The schema drives validation, the JSON editor's autocomplete and the "limit to" UI, and adding an attribute needs no evaluator change. Attributes may be multi-valued (`doc.ancestor_folder_ids` makes "in folder ABC" include subfolders); positive operators match if any value matches, negated ones only if none does, and a missing attribute makes negated operators true. That last rule is why a condition on a key the resource kind does not have can never open access on an `Allow` of a negated operator by accident: the schema rejects keys that fit none of the statement's resources. Attributes are loaded lazily, only when a statement references them. Creates are judged on the attributes in the request; updates that change an attribute must be allowed on both the old and the new values, so nobody can move a task out of (or into) a scope they do not control.

**List scoping is pushed into SQL.** Gating a list route on `project/<p>` cannot hide individual children, and filtering a fetched page breaks pagination and counts. So services ask for a predicate (`ListScope`: unrestricted, deny-all, or a tree of attribute conditions) and the repository applies it inside the query. The same attribute schema supplies the column mapping, so what a policy can say and what a list can filter cannot drift apart. Anything that cannot be expressed as SQL fails the request closed.

**Project-scoped attachments intersect.** A role attached to a project applies only to `project/<id>` and below, whatever its statements name. A reusable "Developer" role written on `project/*` can therefore be attached to many projects without ever reaching another project. The corollary rules keep this honest: a project-owned role may only name its own project (so a project admin cannot write a policy about other projects), and a role whose resources are all project wildcards is a template that cannot be attached platform-wide (it would grant its powers in every project).

**One role type, many roles per principal.** Global roles and project roles collapsed into one `roles` table plus `role_attachments`. Permissions are the union of attached roles, each minus its own denies. `project_members` still carries membership identity (assignees, chat sessions) but no role; a member with no role sees nothing.

**Restricted access became ordinary roles.** The old `access_mode` flag and grant tables are not modelled anywhere in the new API: there are no restriction endpoints or special code paths. Restricting an agent or environment is a `Deny` in the roles that grant access, optionally with a `NotIn principal.id` condition for "everyone except these". During design a migration that generated "Access to X" and "Restrict X" roles was planned; it was dropped during execution, so **restricted resources are not migrated** and an administrator recreates them. The release notes call this out.

**Guard rails against escalation.** Because roles are data, the dangerous things are editing a role and attaching one. Saving a role needs `roles:write` and is not bounded by what the caller holds. Attaching is PassRole-style: `roles:assign`, scoped by resource to the roles the holder may hand out. Some actions are root-equivalent (`roles:write`, unscoped `roles:assign`, `settings.sso:write`, `settings.security:write`), so only `SUPER_ADMIN` is seeded with them. The last unconditional full-access attachment cannot be removed. Privileged operations (changing a user's roles, making a role the default) get their own routes rather than an optional field on a weaker route.

**Control is one rule, not a check per route.** A role can be borrowed by taking over an account that holds it (its key, its password, what it executes), so every such path asks the same question through `require.Control`. Rejected: agents inheriting their owner's permissions (an agent could not hold a role its creator lacks, and would break when the owner left), an `accounts:assume` grant per account (safe only if re-scoped by hand as accounts gain roles), and requiring every permission of a role in order to *assign* it (it defeats delegation).

**Migration safety.** Migration 000064 runs in one transaction and, before committing, recomputes every user's and agent's access with the legacy rules and with the new policies, at platform scope and in each project they belong to; any difference aborts and rolls everything back. Legacy tables and columns are left in place (not read, not written) so the data can be inspected. Soft-deleted members get no attachment. A project role keeps `projects:read` because membership used to imply it; global-role actions are placed on platform roots only, never `project/*`, matching how they always behaved inside projects.

**Decisions made while building.**

- The backend is IAM-native with no legacy source code at runtime; the front end keeps the checkbox editor and adds an Advanced JSON option, so the two views edit one policy and a policy the checkboxes cannot express opens in Advanced only. Nothing is dropped silently.
- No restricted-access endpoints or code; restriction is expressed only by ordinary roles.
- Built-in roles are editable but not deletable, and startup seeding reconciles them to the shipped policy, so an edit lasts only until the next restart.
- A project-owned role may name only its own project (migration 000067 rewrote existing ones).
- `ADMIN` may read roles but not define or assign them; root-equivalent actions stay off every built-in role except `SUPER_ADMIN`.
- Plugin manifests use `requireActions`; a plugin's actions are registered while it is installed and are checked on `project/<id>/plugin/<pluginId>` inside a project.

Not built: `NotAction`, `NotResource`, policy variables, time/IP condition keys, permission boundaries, an external policy engine and a reversible migration.
