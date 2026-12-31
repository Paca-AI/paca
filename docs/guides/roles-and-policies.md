# Roles and policies

Paca controls who can do what with **roles**. A role is a JSON *policy*: a list of statements that allow or deny *actions* on *resources*, optionally under *conditions*. The model is the same as AWS IAM. This guide covers the policy format, the web editor and worked examples. Start with [IAM authorization](iam-authorization.md) for the whole model, including [who may act as another account](iam-authorization.md#acting-as-another-account). For how the API enforces it see [Authorization architecture](../architecture/authorization.md); for the endpoints see [Roles and policies API](../api/roles-and-policies.md).

> Upgrading from an earlier release? Roles and project roles were converted automatically, but **restricted agents and environments were not**: they are open to everyone who can see the project until you add a `Deny` to the roles that grant access (see [Restrict an agent](#restrict-an-agent)). Read [Upgrading](../deployment/README.md#upgrading-to-iam-authorization-migrations-000064-000068) first, and **back up your database before upgrading**.

## The basics

- **One kind of role.** There are no separate global and project roles any more. What a role can reach comes from the *resources* in its policy, and from where it is *attached*.
- **Attach many roles.** A user, a global agent, or a project member (human or agent) can hold several roles. Their permissions are combined.
- **Platform-wide or per project.**
  - A **platform-wide** attachment (Administration, on a user or global agent) applies everywhere the role's resources reach.
  - A **project-scoped** attachment (a project's Team page, on a member) applies only inside that project, even if the role names other projects or `project/*`.
  - A role **owned by one project** (created on that project's Roles page) may only name resources inside that project: `project/<projectId>` or `project/<projectId>/...`. Anything else (`*`, `project/*`, another project, `user/*`) is rejected with `ROLE_POLICY_INVALID` and an issue at `statements[i].resources[j]`. It can only be attached inside that project. The project role editor writes `project/<projectId>/*` for you.
  - A **workspace role** (Administration, Roles) may name any resource: `*`, one project (`project/<id>/*`), several projects, or all of them (`project/*`). A workspace role that names specific projects can be attached platform-wide, and then reaches exactly those projects.
  - A **project template** is a workspace role whose resources *all* have a wildcard project segment (`project/*`, `project/*/task/*`). It is reusable: attach it to different members in different projects and it only works in each one. Because it would grant its powers in every project, it can only be attached per project: attaching it platform-wide, or making it the default role, is refused with `ROLE_NOT_ATTACHABLE`, and the Administration role pickers do not offer it. The Administration role dialog edits a template with the project permission list and keeps `project/*`.
- **Default deny; a `Deny` limits only its own role.** Nothing is allowed unless a statement allows it. Each role is judged on its own: it allows a request when one of its `Allow` statements matches and none of its `Deny` statements does. What you may do is everything any of your roles allows, so a `Deny` never takes away what another role gives.
- **Role names mean nothing.** Only the policy counts. Edits apply on the next request.
- **A project member with no role sees nothing** in the project.

Built-in roles: platform roles `SUPER_ADMIN` (everything), `ADMIN` (everything except managing users and workspace roles: full access to every project, global agents, plugins, workspace settings, git identities, general files, initiatives and project groups; reads users, roles and service accounts; cannot change SSO or login security) and `USER` (the default every new account starts with: reads the workspace lists and chats with global agents). Every new project gets the project roles `Admin`, `Editor`, `Analyst` and `Viewer`. `Analyst` is meant for PM / business-analyst agents: it reads the project and its code (`git:read`), writes docs and chats, and writes tasks only while they are in a refinement-category status and have no assignee or sprint, so it can draft work but cannot push code, hand a draft to anyone, or move it out of Refinement. Auto-assign skips drafts until they leave Refinement (see [PM / business analyst agent](../ai-agent/pm-agent.md)). Built-in roles marked *system* can be edited like any other role (by anyone allowed to write roles) but cannot be deleted; Paca creates them if missing and resets them to the shipped policy on every restart, so an edit does not last: put a custom policy in a role with another name. A project's Roles page lists the project's own roles plus the workspace roles already attached to someone inside that project.

## Policy reference

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "ReadTasks",
      "effect": "Allow",
      "actions": ["tasks:read", "sprints:read"],
      "resources": ["project/0b6f1e4a-1c53-4a6e-9a43-5d0f2c7a9e11/*"],
      "conditions": { "StringEquals": { "task.sprint_id": "..." } }
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `version` | Use `"2026-10-01"`. |
| `statements` | Up to 100 statements. |
| `sid` | Optional label, shown when you simulate a request. |
| `effect` | `"Allow"` or `"Deny"`. |
| `actions` | One or more actions (required). |
| `resources` | One or more resources (required). |
| `conditions` | Optional. All conditions must hold. |

Unknown fields are rejected.

### Actions

`domain:verb`, for example `tasks:write`. `*` is every action and `tasks:*` every action of the `tasks` domain. No other wildcard forms exist. An action Paca does not know is rejected when you save.

| Domain | Actions | Controls |
|---|---|---|
| `users` | `read` `write` `delete` | Users (`write` includes resetting any user's password) |
| `roles` | `read` `write` `assign` | Reading roles, creating/editing them, attaching them |
| `projects` | `read` `write` `create` `delete` | Projects |
| `project_groups` | `read` `write` | Project groups: `read` shows a group that has no project you can see, and the members of a group; `write` creates, renames and deletes groups. Changing the members also takes `roles:assign` on the group |
| `project.members` | `read` `write` | Project team |
| `project.activities` | `read` | The project activity log |
| `project` | `export` | Exporting a project |
| `tasks` | `read` `write` `comment` `delete` | Tasks: `write` creates and edits them, their attachments and links; `comment` adds comments and changes your own; `delete` deletes tasks |
| `project.settings.task_types` / `task_statuses` / `custom_fields` | `write` | Editing the project's task schema |
| `sprints` `views` `docs` `workflows` | `read` `write` | Sprints, views, documents, automations |
| `annotations` | `read` `write` `resolve` | Page annotations |
| `agents` | `read` `write` | Agent configuration |
| `conversations` | `read` `write` | Agent chats: in a project on `project/<id>/...`, with global agents on `agent/*` |
| `environments` | `read` `write` `connect` | Environments; `connect` is an interactive shell/SSH key |
| `settings` | `write` | Workspace settings |
| `settings.sso` | `write` | SSO providers |
| `settings.security` | `write` | Login policy: MFA, IP allow-lists, SSO-only mode |
| `plugins` | `read` `write` | Plugins |
| _plugin namespace_ | defined by each plugin | See [Plugin actions](#plugin-actions) |

`roles:write`, `roles:assign`, `settings.sso:write` and `settings.security:write` are **root-equivalent**: whoever holds one can give themselves everything. Grant them only to people you would trust as `SUPER_ADMIN`. Limiting `roles:write` to certain roles does not help, because an editable role can be rewritten to grant everything. The exception is `roles:assign` when you scope it with resources to specific roles: see [Let people assign roles](#let-people-assign-roles-rolesassign). The live list is always `GET /roles/actions`, which is also what the JSON editor autocompletes.

`workflows:write` is not root-equivalent, but it reaches further than its name suggests: automations run without permission checks, so its holder can change tasks and sprints, start the project's agents and send HTTP requests even where their other permissions say no. See [what `workflows:write` lets someone do](../architecture/automation-workflows.md#what-workflowswrite-lets-someone-do).

### Resources

Paths. `*` in the middle matches exactly one segment; a trailing `*` matches everything below, and the parent itself.

| Resource | Names |
|---|---|
| `*` | Everything |
| `project/<id>` | One project |
| `project/<id>/*` | The project and everything in it (the form a project role uses) |
| `project/*` | Every project (workspace roles only; a template when attached per project) |
| `project/<id>/<kind>/<id>` | One thing in a project. Kinds: `task`, `sprint`, `doc`, `view`, `workflow`, `annotation`, `conversation`, `agent`, `environment`, `role`, `plugin` |
| `project/<id>/agent/*` | Every agent in a project |
| `user/*`, `role/*`, `agent/*`, `plugin/*` | Platform users, roles, global agents, plugins (`user/<id>` for one) |
| `settings`, `sso` | Workspace settings, SSO providers |
| `project` | The project list itself (list projects, create projects without a group) |
| `project_group/<id>`, `project_group/*` | One project group, every project group. `projects:create` on a group allows creating projects in it |
| `project_group/<id>/role/<id>`, `project_group/<id>/role/*` | One role, or every role, in a group: for `roles:assign`, to say which roles somebody may give the members |

You can copy a project, agent or environment id from its URL in the web app.

Two things worth knowing:

- Project-wide actions are first checked on the project (`project/<id>`) to let a request in, then on the specific thing (`project/<id>/task/<task>`). Give the role a statement on `project/<id>/*` (which covers both), or see the sprint example below for how to limit access.
- Naming an action on a platform resource (for example `projects:write` on `project`) does **not** open any project's contents. Only `*` on `*`, or statements on `project/...`, reach inside projects.

### Conditions

```json
"conditions": { "StringEquals": { "task.sprint_id": "d4a6..." } }
```

Shape: `{ operator: { key: value-or-list } }`.

| Operator | True when |
|---|---|
| `StringEquals` | the attribute equals one of the values |
| `StringNotEquals` | the attribute equals none of the values |
| `StringLike` | the attribute matches a value, where `*` is any run of characters and `?` one character |
| `StringNotLike` | the attribute matches none of the values, with the same wildcards as `StringLike` |
| `In` / `NotIn` | the attribute is / is not in the list |
| `Bool` | the attribute equals `true` or `false` |

If an attribute has several values (assignees, ancestor folders), positive operators hold when *any* value matches and negated ones only when *none* does. A missing attribute makes positive operators false and negated ones true.

Available keys (the live list is `GET /roles/attribute-schema`). A key tied to one kind of resource only works in statements whose resources cover that kind:

| Key | Value |
|---|---|
| `principal.id`, `principal.type` | The caller's id; `user` or `agent` |
| `resource.id` | The id of the thing being accessed |
| `task.sprint_id`, `task.status_id`, `task.type_id` | Task's sprint, status and type |
| `task.status_category` | Category of the task's status: `backlog`, `refinement`, `ready`, `todo`, `inprogress` or `done`. Unlike a status id it is the same in every project |
| `task.assignee_id` | Ids of the task's assignees (users or agents) |
| `task.reporter_id` | Id of the task's reporter (user or agent). A new task's reporter is its creator unless the request names another |
| `view.sprint_id` | The sprint a view belongs to (absent for backlog and timeline views) |
| `doc.folder_id` | The document's folder |
| `doc.ancestor_folder_ids` | The document's folder and all its parents |
| `agent.environment_id` | The agent's default environment |
| `environment.type` | The runtime backend: `docker` or `kubernetes` |
| `conversation.environment_id` | The environment a chat runs in |

When something is created or changed, the conditions are checked against what the request sets. A role limited to one sprint cannot create a task with no sprint, and cannot move a task out of (or into) another sprint.

### Plugin actions

An installed plugin can add its own actions, named `<plugin namespace>:<verb>`, for example `time_logging:manage_all`. They appear in the role editor and can be used in policies like any other action, and are checked on `project/<id>/plugin/<plugin id>` inside a project. They disappear from the list when the plugin is uninstalled.

## Simple and Advanced editors

The role dialog (Administration, Global Roles, or a project's Roles page) has two views of the same policy:

- **Simple** shows a checkbox for every permission, grouped by area. This is the default for ordinary roles. A role with every box checked through `*` shows as *Full access*.
- **Advanced (JSON)** shows the policy document. It validates as you type (the server reports problems by path, for example `statements[0].actions[1]: unknown action`), and you can **simulate** a request against it.

Switching from Simple to Advanced writes your checkboxes out as a policy. Switching back only works if the checkboxes can represent the JSON. A role **opens in Advanced, and stays JSON-only**, when it has:

- a `Deny` statement,
- conditions,
- resources other than the whole workspace or the whole project scope, or
- actions the checkbox list does not offer.

The dialog tells you why ("It has a Deny statement.", and so on) and nothing is ever dropped silently. Everything in this guide beyond plain allow lists is therefore edited in Advanced.

## Assigning roles

- **Users:** Administration, Users, change role. Pick one or several platform roles. Needs `roles:assign` (and `roles:read` to list them).
- **Global agents:** the agent's roles tab, with the same rules.
- **Project members and project agents:** the project's Team page. Pick one or several roles (platform roles and the project's own). Changing an existing member's roles needs only `roles:assign`; adding a member needs `project.members:write` **and** `roles:assign`.

`roles:assign` works like AWS IAM `iam:PassRole`. The **resource** of the statement says *which roles* the holder may attach or detach, and nothing else about the role is checked: you do not need to hold the permissions the role grants. Every role a request adds or removes must be allowed; roles that stay as they are need no permission. The project `Admin` role (`*` on `project/<id>/*`) can therefore assign any role inside its project. Because the grant can hand out anything it names, `roles:assign` on `*` is root-equivalent: scope it.

Saving a role (create, edit, or make it the default) needs only `roles:write`; like assigning, it does not check that you hold what the role grants, so `roles:write` is root-equivalent: give it only to people you would trust with full access. A project's own role must name only that project (else `422 ROLE_POLICY_INVALID`), so `roles:write` on a project's roles gives full control of that project and nothing outside it. You cannot remove the last platform-wide full-access (`*` on `*`) assignment, nor delete the last user who holds one: the change fails with *This would leave nobody with full access.*

New users and new global agents get the **default role**. Administration, Global Roles, "Set as default role" changes which role it is; the default role cannot be deleted.

## Let people assign roles (`roles:assign`)

Which roles a person may assign is decided by the *resource* of their `roles:assign` statement:

| Resource | Lets them assign |
|---|---|
| `role/<roleId>` | that one workspace role, platform-wide (to a user or global agent) |
| `role/*` | every workspace role, platform-wide |
| `project/<projectId>/role/<roleId>` | that role inside project P (a project role, a workspace role or a template: the attachment lives in P) |
| `project/<projectId>/role/*` | any role inside project P |
| `*` | everything (root-equivalent) |

`roles:assign` also counts towards [controlling an account](iam-authorization.md#acting-as-another-account): a support role with `users:write` that may assign a role can also reset the password of the people who hold it.

Changing a project member's roles needs only `roles:assign`. Adding a member or creating a project agent also needs its own gate (`project.members:write` / `agents:write`), and a global agent's roles need `agents:write` on the agent. See the three examples at the end of the worked examples below.

## Worked examples

In the JSON below replace `PROJECT_ID`, `AGENT_ID`, `SPRINT_ID` and so on with the real ids. The first four examples are written so that they work both as a project's own role and as a reusable platform role.

### Full access

Everything, workspace-wide (what `SUPER_ADMIN` has). Attach it platform-wide:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "FullAccess", "effect": "Allow", "actions": ["*"], "resources": ["*"] }
  ]
}
```

Full access to one project only (the project `Admin` role):

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "FullAccess", "effect": "Allow", "actions": ["*"], "resources": ["project/PROJECT_ID/*"] }
  ]
}
```

### Read-only role

Read everything in a project, change nothing. This is a project role, so it names its own project. (As a workspace role you could write `project/*` instead, which makes it a template: attach it to someone in one project and it only works there.)

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "ReadOnly",
      "effect": "Allow",
      "actions": [
        "projects:read", "project.members:read", "tasks:read", "sprints:read", "views:read",
        "docs:read", "workflows:read", "annotations:read", "agents:read",
        "conversations:read", "environments:read"
      ],
      "resources": ["project/PROJECT_ID/*"]
    }
  ]
}
```

### Developer in one project

Work on tasks, documents, agents and environments of a single project. The member can see nothing in any other project.

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "Developer",
      "effect": "Allow",
      "actions": [
        "tasks:read", "tasks:write", "tasks:comment", "sprints:read", "views:read", "views:write",
        "docs:read", "docs:write", "workflows:read",
        "annotations:read", "annotations:write", "annotations:resolve",
        "agents:read", "agents:write", "conversations:read", "conversations:write",
        "environments:read", "environments:connect", "project.members:read"
      ],
      "resources": ["project/PROJECT_ID/*"]
    },
    { "sid": "SeeProject", "effect": "Allow", "actions": ["projects:read"], "resources": ["project/PROJECT_ID"] }
  ]
}
```

Attach it platform-wide or to the member in that project: both give the same result, because the resources name the project.

The member can edit and discuss tasks but not delete them; add `tasks:delete` for that. The same goes for documents and `docs:delete`.

### Client who reports and discusses tasks

File tasks in one project and comment on them, without being able to delete any:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "Client",
      "effect": "Allow",
      "actions": ["tasks:read", "tasks:write", "tasks:comment", "sprints:read", "views:read"],
      "resources": ["project/PROJECT_ID/*"]
    },
    { "sid": "SeeProject", "effect": "Allow", "actions": ["projects:read"], "resources": ["project/PROJECT_ID"] }
  ]
}
```

Leave out `tasks:write` for someone who may only comment.

A client usually has no use for the Timeline. To keep it out of their way, switch the Timeline off in the project's **Settings > General > Pages**. That hides it from the sidebar for everyone in the project, so do it in a project you share with the client. It changes navigation only: the role above still decides what the client can read. The role needs `projects:read`, which the example grants in `SeeProject`: hidden pages are read from the project, and without it the project does not open.

### Restrict an agent

A `Deny` only limits the role it is written in, so a separate "restriction role" does nothing. Add the `Deny` to **every role that gives the people concerned access to the agent** (for example a copy of `Editor`). For a project role, the full access and the exception sit together:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "ReadProject", "effect": "Allow", "actions": ["projects:read"], "resources": ["project/PROJECT_ID"] },
    { "sid": "Work", "effect": "Allow", "actions": ["*"], "resources": ["project/PROJECT_ID/*"] },
    {
      "sid": "NoSalesBot",
      "effect": "Deny",
      "actions": ["agents:*", "conversations:*"],
      "resources": ["project/PROJECT_ID/agent/AGENT_ID/*"]
    }
  ]
}
```

The agent disappears from their agent list and its chats and configuration are refused, unless another of their roles allows it. To make an agent usable by only a few people, exempt them with a condition on the `Deny`:

```json
"conditions": { "NotIn": { "principal.id": ["USER_ID_1", "USER_ID_2"] } }
```

The old *restricted access* setting is **not migrated** on upgrade: a restricted agent or environment is open until the roles that grant access carry such a `Deny` (the old grant lists remain in the `agent_access_grants` and `environment_access_grants` tables until a later migration drops them). The built-in `SUPER_ADMIN` allows everything and cannot be restricted this way. Environments work the same way, see [Deny production environments](#deny-production-environments).

### Keep external users out of global chat

Chatting with a global agent outside any project needs `conversations:read` and `conversations:write` on `agent/*`. The built-in `USER` role has both. Permissions add up across roles, so a second role cannot take them away: people who should not chat must not hold `USER` at all.

1. Create a workspace role without those actions, for example `External`:

   ```json
   {
     "version": "2026-10-01",
     "statements": [
       { "sid": "ReadUsers", "effect": "Allow", "actions": ["users:read"], "resources": ["user", "user/*"] }
     ]
   }
   ```

2. On each external user, **replace** `USER` with it (Administration, Users, change role). Check that none of their other workspace roles allows the actions.
3. New accounts get the default role, which is `USER`. Replace it on every external account you create. If most new accounts are external, make `External` the default role and give `USER` to your own people instead. New global agents start with the default role too.

Do not edit `USER` itself: it is reset on every restart. Project chats are separate: they follow the user's roles in each project. External users can still see the names of the global agents, because the list for adding one to a project is open to every signed-in user.

To allow some global agents only, allow `agent/*` and deny the others in the same role:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "ChatWithGlobalAgents", "effect": "Allow", "actions": ["conversations:read", "conversations:write"], "resources": ["agent", "agent/*"] },
    { "sid": "NotTheOpsBot", "effect": "Deny", "actions": ["conversations:*"], "resources": ["agent/AGENT_ID"] }
  ]
}
```

`GET /api/v1/agents?chattable=true` then lists only the agents that person may chat with. Without the parameter it lists every global agent.

A role that allows only `agent/AGENT_ID` is not enough: the chat list and Auto mode need the action on `agent/*`.

### Keep agents out of drafts

The `Analyst` role cannot move a task out of Refinement, but agents with `Editor` can. To stop agents other than your analysts from touching draft tasks, add this statement to the role that lets them write tasks. `ANALYST_AGENT_ID` is the account id of an analyst agent; list several to exempt more:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "Tasks", "effect": "Allow", "actions": ["tasks:*"], "resources": ["project/PROJECT_ID/*"] },
    {
      "sid": "AgentsCannotLeaveRefinement",
      "effect": "Deny",
      "actions": ["tasks:write", "tasks:comment", "tasks:delete"],
      "resources": ["project/PROJECT_ID/task/*"],
      "conditions": {
        "In": { "principal.type": ["agent"], "task.status_category": ["refinement"] },
        "NotIn": { "principal.id": ["ANALYST_AGENT_ID"] }
      }
    }
  ]
}
```

Every condition in a statement must hold, and a change is checked against the task before and after it, so those agents can neither edit a draft nor approve it. Humans are unaffected.

### Deny production environments

Environments are denied by id (there is no "production" flag). Add the statement to every role that grants access to them. Here, no shell and no changes:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "Environments", "effect": "Allow", "actions": ["environments:*"], "resources": ["project/PROJECT_ID/*"] },
    {
      "sid": "NoProduction",
      "effect": "Deny",
      "actions": ["environments:connect", "environments:write"],
      "resources": [
        "project/PROJECT_ID/environment/PROD_ENV_ID_1/*",
        "project/PROJECT_ID/environment/PROD_ENV_ID_2/*"
      ]
    }
  ]
}
```

Use `"actions": ["environments:*"]` to hide them completely. You can also deny by runtime with `environment.type`, for example no shell into any Kubernetes environment in any project:

```json
{
  "version": "2026-10-01",
  "statements": [
    { "effect": "Allow", "actions": ["environments:*"], "resources": ["project/*"] },
    {
      "effect": "Deny",
      "actions": ["environments:connect"],
      "resources": ["project/*/environment/*"],
      "conditions": { "StringEquals": { "environment.type": "kubernetes" } }
    }
  ]
}
```

### Limit tasks, sprint and views to one sprint

Let a contractor read and update only the tasks of one sprint, and open only that sprint's views:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "OpenProject",
      "effect": "Allow",
      "actions": ["projects:read", "tasks:read", "tasks:write", "tasks:comment", "sprints:read", "views:read", "views:write"],
      "resources": ["project/PROJECT_ID"]
    },
    {
      "sid": "OnlyThisSprint",
      "effect": "Allow",
      "actions": ["tasks:read", "tasks:write", "tasks:comment"],
      "resources": ["project/PROJECT_ID/task/*"],
      "conditions": { "StringEquals": { "task.sprint_id": "SPRINT_ID" } }
    },
    {
      "sid": "ViewsOfThisSprint",
      "effect": "Allow",
      "actions": ["views:read", "views:write"],
      "resources": ["project/PROJECT_ID/view/*"],
      "conditions": { "StringEquals": { "view.sprint_id": "SPRINT_ID" } }
    }
  ]
}
```

The first statement is for the project-level checks that let requests in (listing tasks, creating one; listing and creating views); it names the project itself, not what is inside it. The second is what limits access to individual tasks: task lists return only that sprint's tasks (filtered by the database, so pages and counts are right), opening another sprint's task is refused, and a task can neither be created without that sprint nor moved out of it.

Views are limited the same way, with `view.sprint_id` (the sprint a view belongs to): the view list of that sprint returns its views, the lists of other sprints are empty, and opening another sprint's view is refused. Backlog and timeline views are project-level and belong to no sprint, so the attribute is absent for them: a positive condition (`StringEquals`) excludes them, a negated one (`StringNotEquals`) includes them. To let the member create, rename, reorder and delete views of that sprint, add `views:write` to both the OpenProject statement (the project-level check) and the ViewsOfThisSprint statement (the per-view check). A view is created in the sprint named by the `sprint_id` query parameter of `POST /projects/{projectId}/views`, so creating one in another sprint, or a backlog or timeline view, is refused, and reordering is refused if any listed view is not allowed. No list of view ids is needed.

The same pattern limits documents to a folder and its subfolders:

```json
{
  "effect": "Allow",
  "actions": ["docs:read"],
  "resources": ["project/PROJECT_ID/doc/*"],
  "conditions": { "In": { "doc.ancestor_folder_ids": ["FOLDER_ID"] } }
}
```

(plus a `docs:read` on `project/PROJECT_ID`, as in the first statement above).

### A workspace role that gives access to two projects

Create a workspace role (Administration, Roles, or `POST /admin/roles`) that names two projects. It is not a template, so it can be attached platform-wide to a user or global agent, and it reaches exactly those two projects and nothing else:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "TwoProjects",
      "effect": "Allow",
      "actions": ["projects:read", "tasks:read", "tasks:write", "tasks:comment", "sprints:read", "docs:read"],
      "resources": [
        "project/PROJECT_A_ID/*",
        "project/PROJECT_B_ID/*"
      ]
    }
  ]
}
```

The same policy on a project's own Roles page is refused (`422 ROLE_POLICY_INVALID`, issue at `statements[0].resources[1]`), because a project role may only name its own project.

### Give someone access to all projects of a group

Members of a group get workspace roles; a project's own roles, such as `Editor`, cannot be used. The built-in workspace roles are not meant for this, so create one first: under Administration, **Global Roles**, choose **New Role**, switch to **Advanced (JSON)**, and paste the policy of the [read-only role](#read-only-role) or the [developer role](#developer-in-one-project), with `"resources": ["project/*"]` in every statement.

Then open **Projects**, choose **Members** in the menu of the group, and add the person with the roles they should have. They get these roles in every project of the group, also in projects added later, and see the projects on their **Projects** page.

- Roles through the group and roles given in one project add up. Removing someone from the group leaves the roles given to them in a project.
- Any workspace role works here, and applies only inside the projects.
- On the **Team** page of a project, roles through the group are listed separately. Change or remove them in the group.
- An agent gets access only to the projects of the group it is allowed in.
- Moving a project to another group gives access to the members of that group, and takes it from those who had it only through the old one. The app says so before it moves the project.

A group with members, and a role that is used in a group, cannot be deleted. Take the members out, or give them another role, first.

### Let someone lead one project group

A workspace role for someone who looks after one [project group](../architecture/project-groups.md). They can rename the group, create projects in it, and add and remove its members. They become `Admin` of each project they create. The role itself gives no access to projects that are already in the group:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "LeadOneGroup",
      "effect": "Allow",
      "actions": ["project_groups:read", "project_groups:write", "projects:create"],
      "resources": ["project_group/GROUP_ID"]
    },
    {
      "sid": "GiveTheseRolesInTheGroup",
      "effect": "Allow",
      "actions": ["roles:assign"],
      "resources": ["project_group/GROUP_ID/role/EDITOR_ID", "project_group/GROUP_ID/role/VIEWER_ID"]
    },
    {
      "sid": "ChooseRoles",
      "effect": "Allow",
      "actions": ["roles:read"],
      "resources": ["role/*"]
    }
  ]
}
```

`EDITOR_ID` and `VIEWER_ID` are workspace roles. The lead can give and take only these; removing someone who has another role in the group is refused. **Whoever may assign a role in a group can give it to themselves**, in all of the group's projects, so leave out a role that the lead may not have. `project_group/GROUP_ID/*` instead of the two ids allows every role.

In the Simple editor, **Manage group members**, under **Project groups**, allows assigning every role in every group (`roles:assign` on `project_group/*`). Changing members takes three switches there: **View project groups**, **Manage project groups** and **Manage group members**. **Read Global Roles** and **Read Users** are needed to choose a role and a person, see below. Someone with these five looks after all groups and can also create new ones. A lead for one group, or for some roles only, needs the JSON above.

Adding members takes these rights besides those on the group. Each of them shows more than the group:

| Right | Needed | What it shows |
|---|---|---|
| `roles:read` on `role/*` | Always, to choose a role. One role (`role/<id>`) is not enough | All workspace roles, with their policies and how often they are used |
| `users:read` on `user/*` | To choose a person. The built-in `USER` role has it; add it when your default role does not | All users of the workspace, with their username, email address and workspace roles |
| `service_accounts:read` on `service_account/*` | Only to add service accounts | All service accounts |

Global agents can be chosen without a further right. To change and remove members who are already in the group, `roles:read` is needed only for choosing another role.

To move an existing project into the group, the lead also needs to be able to edit that project and assign every role in it, as a project's `Admin` can.

### Let project leads assign only Editor and Viewer

Attach this role to the leads of project P. They can manage members and attach the Editor and Viewer roles of the project, nothing else (an attempt to assign Admin, or to take Admin away from someone, is refused with `403 FORBIDDEN`). `EDITOR_ID` and `VIEWER_ID` are the ids of those two roles of project P:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "ManageMembers",
      "effect": "Allow",
      "actions": ["project.members:write"],
      "resources": ["project/PROJECT_ID"]
    },
    {
      "sid": "AssignEditorAndViewer",
      "effect": "Allow",
      "actions": ["roles:assign"],
      "resources": [
        "project/PROJECT_ID/role/EDITOR_ID",
        "project/PROJECT_ID/role/VIEWER_ID"
      ]
    }
  ]
}
```

(As a project's own role, the leads keep their other access through the `Editor` or another role you give them as well; this role only adds the hand-out.)

### Let a support admin assign any workspace role

A workspace role for people who manage accounts and may give any workspace role (to users and global agents), but who cannot edit role definitions. `users:read`, `roles:read` and `agents:*` let them see who and what they assign:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "AssignAnyWorkspaceRole",
      "effect": "Allow",
      "actions": ["roles:assign", "roles:read", "users:read", "agents:read", "agents:write"],
      "resources": ["user", "user/*", "role", "role/*", "agent", "agent/*"]
    }
  ]
}
```

This is close to full control of the workspace, because `role/*` includes the `SUPER_ADMIN` role. To hand out only some roles, list their ids as `role/ROLE_ID` instead of `role/*`.

### Let someone assign any role in one project

`project/PROJECT_ID/role/*` covers every role as seen inside project P. Together with `project.members:write` this is what the project `Admin` role already has through `*`:

```json
{
  "version": "2026-10-01",
  "statements": [
    {
      "sid": "ManageMembers",
      "effect": "Allow",
      "actions": ["project.members:read", "project.members:write"],
      "resources": ["project/PROJECT_ID"]
    },
    {
      "sid": "AssignAnyRoleInThisProject",
      "effect": "Allow",
      "actions": ["roles:assign"],
      "resources": ["project/PROJECT_ID/role/*"]
    }
  ]
}
```

## Testing a policy

In the Advanced editor, **Simulate** asks "would this request be allowed?" for an action, resource and optional attribute values, and shows which statements matched. Over the API use `POST /roles/simulate`; naming a principal evaluates their existing roles together with the policy. The conditions use only the attributes you give, so supply `task.sprint_id` to test a sprint-limited role.

## Troubleshooting

| Symptom | Cause |
|---|---|
| Save fails with `unknown action` | Typo, or the plugin that defines it is not installed. Check `GET /roles/actions`. |
| `condition key ... applies to "task" resources, which this statement's resources do not cover` | Put the condition in a statement whose `resources` include `project/<id>/task/*` (or a broader `project/<id>/*`). |
| `422 ROLE_POLICY_INVALID` at `statements[i].resources[j]` on a project's Roles page | A project role may only name `project/<its own id>` or `project/<its own id>/...`. Create a workspace role to reach other projects. |
| `422 ROLE_NOT_ATTACHABLE` | The role's resources all have a wildcard project segment (`project/*`). Attach it per project, or name specific projects. |
| `403` saving a role | You lack `roles:write` on the role's scope (platform roles, or the project's roles). What the role grants is not checked. |
| `422 ROLE_POLICY_INVALID` saving a project role | The policy names a resource outside the project. |
| `403` assigning (or removing) a role | You need `roles:assign` on that role's resource (`role/<id>`, or `project/<projectId>/role/<id>` inside a project) for every role the request adds or removes. Adding a project member additionally needs `project.members:write`, and creating a project agent `agents:write`. |
| `409 ROLE_LAST_FULL_ACCESS` | The change would remove the last platform-wide full-access assignment, or delete the last user holding one. Give another user a full-access role first. |
| A member sees an empty project | They have no role attached in that project, or none of their roles allows anything there. |
| A `Deny` does not seem to apply | Another of their roles allows the same thing. A `Deny` limits only the role it is in, so put it in every role that grants the access. |
