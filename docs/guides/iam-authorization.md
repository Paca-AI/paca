# IAM authorization

This is the one page to read to understand how Paca decides who may do what, from the concepts to the exact action and resource names. It links out to the deeper references:

- [Roles and policies](roles-and-policies.md): writing policies, the editors and worked examples.
- [Authorization architecture](../architecture/authorization.md): how the API enforces it, and how to add a route safely.
- [Roles and policies API](../api/roles-and-policies.md): the endpoints.
- [Upgrading](../deployment/README.md#upgrading-to-iam-authorization-migrations-000064-000068): moving from the old permission model.

## The rules in short

1. **Nothing is allowed unless a role allows it.** A role's `Deny` limits that role only; your permissions are the sum of what each of your roles allows.
2. **Giving someone a role needs `roles:assign` for that role.** You do not need the permissions inside it.
3. **Acting as someone takes more.** To reset a user's password, mint a key or configure an agent, you must hold, or be able to assign, every role that account holds.
4. **A few actions amount to full access.** Grant `roles:write`, unscoped `roles:assign`, `settings.sso:write` and `settings.security:write` only to people you would trust with everything.

## Concepts

| Term | Meaning |
|---|---|
| **Account** (principal) | Who is asking: a **user**, an **agent** (a global agent, or a project agent acting as a project member) or a **service account** (for integrations and CI). The rules are the same for all three. |
| **Action** | What they want to do, written `domain:verb`, for example `tasks:write`. |
| **Resource** | What they want to do it to, a path such as `project/<id>/task/<id>`. |
| **Policy** | A JSON document of *statements*. Each statement has an `effect` (`Allow` or `Deny`), `actions`, `resources` and optional `conditions`. |
| **Role** | A named policy (`name`, `description`, `policy`). Roles are the only thing that grants access. |
| **Attachment** | The link between a role and a principal. It is either **platform-wide** or **scoped to one project**. |

Key rules:

- A principal can hold **any number of roles**. Their statements are combined.
- **Nothing is allowed by default.** A request needs a matching `Allow`.
- **A `Deny` wins inside its own role only.** A role allows a request when an `Allow` matches and none of its `Deny` statements does; a principal is allowed what any of its roles allows.
- **Role names mean nothing.** Calling a role `ADMIN` grants nothing; only its policy counts. The `role` value in a login token is a display hint and is never used to decide access.
- Edits take effect on the principal's **next request**.

```json
{
  "version": "2026-10-01",
  "statements": [
    { "sid": "ReadTasks", "effect": "Allow",
      "actions": ["tasks:read", "sprints:read"],
      "resources": ["project/7c1e0000-0000-0000-0000-000000000000/*"] },
    { "sid": "NoProdShell", "effect": "Deny",
      "actions": ["environments:connect"],
      "resources": ["project/*/environment/*"],
      "conditions": { "StringEquals": { "environment.type": "kubernetes" } } }
  ]
}
```

### Platform-wide and project-scoped attachments

- A **platform-wide** attachment (set in Administration on a user or a global agent) applies everywhere the role's resources reach.
- A **project-scoped** attachment (set on a project's Team page for a member or project agent) applies **only inside that project**. Paca intersects every statement's resources with `project/<that project>`, so a role written on `project/*` or on another project never reaches beyond the project it is attached in.
- `project_members` rows record membership (assignees, chat sessions) but carry no permissions. A member with no attached role sees nothing in the project.

## How a request is decided

```text
request (user, agent or service account; API key or session)
   |
   v
authentication  ----- no/invalid credentials -----------------> 401
   |
   v
route gate (router/guards.go): the route declares ONE OR MORE actions
and the resource they apply to; ALL must be allowed
   |
   v
evaluator (iam.Evaluate)
   1. collect the principal's attachments
        platform-wide: applies as written
        project-scoped: resources intersected with project/<id>
   2. keep statements whose action AND resource match
      and whose conditions all hold
   3. role by role: a role allows the request when it has a
      matching Allow and no matching Deny
   4. any role allows it ---------------------------------------> allowed
   5. else (default deny) --------------------------------------> refused
   fail closed: unknown action, malformed stored policy,
   store or attribute-loader error ----------------------------> refused
   |
   v
refused -> 403 FORBIDDEN          allowed -> handler runs
```

```mermaid
flowchart TD
    A[Request] --> B{Authenticated?}
    B -- no --> X1[401]
    B -- yes --> C[Route gate: actions + resource]
    C --> D[Collect attachments<br/>project-scoped ones are narrowed to their project]
    D --> F{Any role with a matching Allow<br/>and no matching Deny?}
    F -- no --> X3[403]
    F -- yes --> G[Handler runs]
    G --> H[List endpoints: caller's scope applied inside the SQL query]
```

A few consequences worth knowing:

- Gates run **before** the handler, so the answer does not depend on handler logic. See [403 vs 404](#403-vs-404).
- Routes that act on one entity (a task, an agent, an environment, a document...) are checked **on that entity**, so a `Deny` or a condition on it applies to every route that touches it.
- Creating or moving something is judged on the attributes the request carries, and an update that changes an attribute must be allowed on both the old and the new value.
- A named action granted on a platform resource (for example `projects:write` on `project`) does **not** open the inside of any project. Only `*` on `*`, or statements on `project/...`, reach inside projects.

## Acting as another account

Whoever can act as an account can use its roles. So the operations below need their own action **and control of the account**:

| Account | Needs control to |
|---|---|
| User | reset the password, change the email address |
| Agent | change its settings, MCP servers, skills, env vars or Git triggers; create its API key or bridge token |
| Service account | create an API key |

**You control an account when, for every role it holds in every project, you can do one of these:**

- the role is assigned to you there (or platform-wide);
- your other roles allow everything it allows. Each permission must be covered by one of your roles without a condition, and without a `Deny` in that same role that touches it;
- you may `roles:assign` it there.

**Roles held through a project group count for the group**, not only for the projects it has today, so also while it has no project, or while an agent's allowed projects leave them all out. For each such role you must hold it platform-wide or in the same group (or have other roles there that allow everything it allows in any project), or be able to `roles:assign` it in that group (`project_group/<id>/role/<roleId>`) or in every project (`project/*/role/<roleId>`).

You always control your own account, and an account with no roles needs nothing extra. Looking at an account, deleting it or revoking its keys does not need control.

**Creating a user or a global agent** works the same way: it starts with the default role, and you choose its password or prompt, so you must hold the default role or be able to assign it. While the default is `USER`, a custom role for creating users therefore also needs what `USER` allows: `users:read`, and `conversations:read` and `conversations:write` on `agent/*`.

Examples:

| You have | Target | Result |
|---|---|---|
| `users:write`, plus the default role | a user holding only the default role | You can reset the password. |
| `users:write`, plus the default role | a `SUPER_ADMIN` | Refused: you neither hold nor may assign that role. |
| the project's `Editor` role | an agent holding `Editor` in that project | You can configure it. |
| the project's `Editor` role | an agent holding that project's `Admin` | Refused. |
| `ADMIN` only | a new global agent (default role `USER`) | Allowed: `ADMIN` covers everything `USER` allows. With a custom default role that `ADMIN` does not cover, it is refused. |

**Using an agent is different from configuring it.** Anyone who may chat with an agent can ask it to do whatever its own roles allow, including things they cannot do themselves. Give agents narrow roles, and limit who may use a powerful one with [a `Deny` or a resource-scoped role](roles-and-policies.md#restrict-an-agent).

**Writing an automation lends the system's authority.** An automation is not checked against anyone's roles when it runs. Whoever holds `workflows:write` can have it change tasks and sprints, start any agent in the project and send HTTP requests from the server, including things their own roles do not allow or explicitly deny. Grant it as carefully as the access it opens, and leave it out of restricted roles. See [what `workflows:write` lets someone do](../architecture/automation-workflows.md#what-workflowswrite-lets-someone-do).

## Actions reference

`domain:verb`. `*` matches every action and `domain:*` every action of a domain; no other wildcard form exists. An action that is not in the registry is rejected when a role is saved. The live list is `GET /roles/actions`.

| Domain | Action | Meaning |
|---|---|---|
| `users` | `users:read` | List and view user accounts. |
| | `users:write` | Create and edit users. Creating one, changing an email and resetting a password also need [control](#acting-as-another-account). |
| | `users:delete` | Delete user accounts. |
| `roles` | `roles:read` | View roles and their policies. |
| | `roles:write` | Create, edit and delete roles; choose the default role. **Root-equivalent.** |
| | `roles:assign` | Attach or detach roles, like AWS IAM `iam:PassRole`: the statement's resource says which roles. **Root-equivalent when granted on `*` or `role/*`**; scope it with resources. |
| `projects` | `projects:read` | See a project and the project list. |
| | `projects:write` | Edit project settings. |
| | `projects:create` | Create projects. On `project`: projects without a group. On `project_group/<id>`: projects in that group, and one of the rights needed to move a project into it. |
| | `projects:import` | Import a project from another tool, such as Jira. Every import creates a new project without a group, so it needs `projects:create` on `project` too. |
| | `projects:delete` | Delete projects. |
| `project_groups` | `project_groups:read` | See a project group, also when it holds no project you can see, and its members. |
| | `project_groups:write` | Create, rename and delete project groups. Checked on `project_group/<id>`, and on `project_group/*` to create one. Changing the members of a group also takes `project_groups:read` on it and `roles:assign` on `project_group/<id>/role/<roleId>` for each role given or taken. |
| `project.members` | `project.members:read` | View a project's team. |
| | `project.members:write` | Add, remove and update members and project agents. Changing a member's roles is `roles:assign`, not this. |
| `project.activities` | `project.activities:read` | Read the project activity log. |
| `project` | `project:export` | Export the whole project (tasks, comments, activities, docs). Not filtered by `Deny` statements or conditions on tasks or docs; see [Project export](#project-export). |
| `tasks` | `tasks:read` | View tasks. |
| | `tasks:write` | Create and edit tasks, their attachments and task links. |
| | `tasks:comment` | Comment on tasks, and edit or delete one's own comments. |
| | `tasks:delete` | Delete tasks, one or in bulk. |
| `project.settings.task_types` | `project.settings.task_types:write` | Edit the project's task types. |
| `project.settings.task_statuses` | `project.settings.task_statuses:write` | Edit the project's task statuses. |
| `project.settings.custom_fields` | `project.settings.custom_fields:write` | Edit the project's custom fields. |
| `sprints` | `sprints:read`, `sprints:write` | View / manage sprints. |
| `views` | `views:read`, `views:write` | View / manage board, backlog and timeline views. |
| `docs` | `docs:read`, `docs:write` | View / create, edit, move and restore documents and folders. Also required, on top of `files:*`, for anything in the project's Documentation folder when reached through Files (folders, documents and the files inside it). |
| | `docs:delete` | Delete documents and documentation folders, into the trash or for good. From Files it also takes `docs:write` and `files:write`, like any change there. Of the built-in project roles only `Admin` holds it, through `*`. |
| | `docs:lock` | Unlock a locked managed copy, or edit, trash or purge one, whoever locked it. The account that locked a document can do both without it. Locks that existed before the lock recorded who were assigned to the document's last editor. Project admins hold it through `*`; the project editor role does not. |
| `initiatives` | `initiatives:read`, `initiatives:write` | View workspace initiatives / create, edit, delete them and link work. Checked on the platform root `initiative/*`. The linked work itself is still filtered by each project's `tasks:read`. |
| `files` | `files:read`, `files:write` | Browse, preview and download files / upload, organise, trash and restore them. A project's files are checked on the project; the general (workspace) files on the platform root `file/*`. |
| `workflows` | `workflows:read`, `workflows:write` | View / manage automations. |
| `annotations` | `annotations:read` | View page annotations. |
| | `annotations:write` | Create and edit annotations. |
| | `annotations:resolve` | Resolve annotations. |
| `agents` | `agents:read`, `agents:write` | View / configure agents. |
| `conversations` | `conversations:read`, `conversations:write` | View / take part in agent chats. On `project/<id>/...` these are a project's chats; on `agent/*` (or `agent/<id>`) they are chats with global agents outside any project. |
| `environments` | `environments:read` | View environments. |
| | `environments:write` | Create and edit environments. |
| | `environments:connect` | Open an interactive shell or manage SSH keys on an environment. |
| `settings` | `settings:write` | Change workspace settings. |
| `settings.sso` | `settings.sso:write` | Configure SSO providers. **Root-equivalent.** |
| `settings.security` | `settings.security:write` | Set the login policy (MFA requirement, IP allow-lists, SSO-only mode) and reset an account's MFA or allow-list. **Root-equivalent.** Checked on `sso`. |
| `plugins` | `plugins:read`, `plugins:write` | View / install and manage plugins. |
| _plugin namespace_ | `<namespace>:<verb>` | Declared by an installed plugin, for example `time_logging:manage_all`. The namespace is the last segment of the plugin id with `-` replaced by `_`. Listed while the plugin is installed. |

"Root-equivalent" means whoever holds the action can give themselves everything, so hold it only where you would hold `*`. Only `SUPER_ADMIN` is seeded with them.

## Resources reference

Resource names are paths. A `*` in the middle matches exactly one segment; a trailing `*` matches everything below, **and the parent itself** (`project/p1/*` also covers `project/p1`).

| Form | Names |
|---|---|
| `*` | Everything. |
| `project` | The project collection (list projects, create projects without a group). |
| `project/<id>` | One project. |
| `project_group/<id>` | One project group. |
| `project_group/<id>/role/<id>` | One role in a project group, for `roles:assign`. |
| `project/<id>/task/<id>` | One task. |
| `project/<id>/sprint/<id>` | One sprint. |
| `project/<id>/doc/<id>` | One document. |
| `project/<id>/view/<id>` | One view. |
| `project/<id>/workflow/<id>` | One automation. |
| `project/<id>/annotation/<id>` | One annotation. |
| `project/<id>/conversation/<id>` | One conversation. |
| `project/<id>/agent/<id>` | One agent in a project. |
| `project/<id>/environment/<id>` | One environment in a project. |
| `project/<id>/role/<id>` | One role owned by the project. |
| `project/<id>/plugin/<pluginId>` | A plugin's own actions inside a project. |
| `user/<id>`, `role/<id>`, `agent/<id>`, `plugin/<id>` | Platform-level users, roles, global agents and plugins. |
| `settings`, `sso` | Workspace settings and SSO providers. |

Project-wide actions are checked on `project/<id>` for list and create requests and on `project/<id>/<kind>/<id>` for a request about one entity, so give a project role `project/<id>/*` (which covers both). Platform actions are checked on their platform root: `users` on `user/*`, `roles` on `role/*`, `plugins` on `plugin/*`, `agents` and `conversations` (global chat) on `agent/*`, `settings` on `settings`, `settings.sso` on `sso`, `projects` on `project`, `project_groups` on `project_group/*`, `initiatives` on `initiative/*`. A name with an empty segment, or whose first segment is not `project`, `project_group`, `user`, `role`, `plugin`, `agent`, `settings`, `sso` or `initiative`, is rejected on save.

## Conditions and attributes

Shape: `"conditions": { "<operator>": { "<key>": <value or list> } }`. Every condition of a statement must hold.

| Operator | True when |
|---|---|
| `StringEquals` | the attribute equals one of the values |
| `StringNotEquals` | the attribute equals none of the values |
| `StringLike` | the attribute matches a value (`*` any run of characters, `?` one character) |
| `StringNotLike` | the attribute matches none of the values (same wildcards as `StringLike`) |
| `In` / `NotIn` | the attribute is / is not in the list |
| `Bool` | the attribute equals `true` or `false` |

Positive operators match if **any** value of a multi-valued attribute matches; negated ones (`StringNotEquals`, `StringNotLike`, `NotIn`) only if **none** does. A missing attribute makes positive operators false and negated ones true. An unknown operator never grants, and in a `Deny` it always applies.

Condition keys are *declared attributes* (`GET /roles/attribute-schema`). A key tied to a resource kind must fit at least one resource of its statement, otherwise the policy is rejected.

| Key | Applies to | Multi-valued | Value |
|---|---|---|---|
| `principal.id` | any | no | The caller's id. |
| `principal.type` | any | no | `user`, `agent` or `service_account`. |
| `resource.id` | any | no | The id of the resource being accessed. |
| `task.sprint_id` | task | no | The task's sprint. |
| `task.status_id` | task | no | The task's status. |
| `task.status_category` | task | no | The category of the task's status, for example `refinement`. |
| `task.type_id` | task | no | The task's type. |
| `task.assignee_id` | task | yes | The task's assignees (users or agents). |
| `task.reporter_id` | task | no | The task's reporter (user or agent); absent when it has none. |
| `view.sprint_id` | view | no | The sprint a view belongs to; absent for backlog and timeline views. |
| `doc.folder_id` | doc | no | The document's folder. |
| `doc.ancestor_folder_ids` | doc | yes | The folder and all its parents, so "in folder ABC" includes subfolders. |
| `agent.environment_id` | agent | no | The agent's default environment. |
| `environment.type` | environment | no | `docker` or `kubernetes`. |
| `conversation.environment_id` | conversation | no | The environment a chat runs in. |
| `conversation.agent_id` | conversation | no | The agent a *project* conversation belongs to. Limit an agent's `conversations:read` to its own project conversations with `conversation.agent_id` equal to that agent's id. A global chat is authorized as `agent/<id>` (the agent's platform resource) and carries no conversation attributes, so scope those with the role's resources instead. |

## Role scopes

There is one kind of role, but where it lives decides where it can be used.

| Kind | Created in | May name | Can be attached |
|---|---|---|---|
| **Workspace role** | Administration, Roles | Any resource: `*`, one or several projects (`project/<id>/*`), all projects (`project/*`), platform roots. | Platform-wide to users and global agents, and per project to members. |
| **Project-owned role** | A project's Roles page | Only its own project: `project/<ownId>` and `project/<ownId>/...`. Anything else is `422 ROLE_POLICY_INVALID` at `statements[i].resources[j]`. | Only inside its project. |
| **Project template** | Administration, Roles (a workspace role) | Resources that **all** have a wildcard project segment (`project/*`, `project/*/task/*`). | **Only per project.** Attaching it platform-wide, or making it the default, is refused with `ROLE_NOT_ATTACHABLE`, because it would grant its powers in every project. The Administration role pickers do not offer it. |

The project-resource rule exists so a project administrator cannot write a policy about other projects. Migration `000067` rewrote existing project-owned roles to comply. To give one role access to several projects, create a **workspace** role that names them (`project/<id>/*`); unlike a template it can be attached platform-wide and reaches exactly those projects.

A project's Roles page lists the project's own roles plus the workspace roles already attached to someone inside that project (not every workspace role).

## Built-in roles

Paca ships these roles. Startup creates any that is missing and **resets** an existing one to the shipped policy and description whenever they differ, so the built-in roles always match the release. Built-in roles are **editable** by anyone allowed to write roles, but an edit lasts only until the next restart: for a custom policy, create a role with another name. They **cannot be deleted** (`409 ROLE_IS_SYSTEM`).

| Role | Kind | Policy |
|---|---|---|
| `SUPER_ADMIN` | Platform, system | `*` on `*`. The only role seeded with the root-equivalent actions. |
| `ADMIN` | Platform, system | Everything except managing users and workspace roles. `*` on every project (`project`, `project/*`, the same as each project's own `Admin`), global agents (`agent`, `agent/*`), plugins, workspace settings (`settings`), git identities, general files, initiatives (`initiative/*`) and project groups (`project_group/*`); read-only on users (`users:read`), service accounts (`service_accounts:read`) and workspace roles (`roles:read`, also on `user/*`, `agent/*`, `service_account/*` to see who holds what). It also holds everything `USER` allows. It cannot create, edit or delete users, define or assign workspace roles, or hold `service_accounts:write`, `settings.sso:write` and `settings.security:write` (the last two are root-equivalent and would undo those limits); those stay with `SUPER_ADMIN`. The policy uses Allow statements only, so it never takes anything away from someone who also holds `SUPER_ADMIN`. |
| `USER` | Platform, system, **default** | `users:read` on the platform roots, and `conversations:read` and `conversations:write` on `agent`, `agent/*` (chat with global agents). Every new user and new global agent starts with the default role. |
| `Admin` | Project, system | `projects:read` on the project and `*` on `project/<id>/*`. |
| `Editor` | Project | `projects:read` on the project; read/write on agents, annotations (including resolve), conversations, docs (not delete), environments (including connect), sprints, tasks (including comment and delete), views and workflows, plus `project.members:read`, on `project/<id>/*`; `roles:read` on `project/<id>/role/*`. |
| `Analyst` | Project | For PM / business-analyst agents. `projects:read` on the project; read on agents, annotations, conversations, docs, environments, `git:read`, `project.members:read`, sprints, tasks, views and workflows on `project/<id>/*`; write on conversations and docs (not delete); `tasks:write`, `tasks:comment` and `tasks:delete` on the project (to create tasks) and on `project/<id>/task/*` only while `task.status_category` is `refinement` and the task has no assignee and no sprint; `roles:read` on `project/<id>/role/*`. It drafts tasks in Refinement but cannot move them out, assign them or plan them into a sprint. |
| `Viewer` | Project | `projects:read` on the project; read on agents, annotations, conversations, docs, environments, sprints, tasks, views, workflows and `project.members:read` on `project/<id>/*`; `roles:read` on `project/<id>/role/*`. |

Every new project gets its own `Admin`, `Analyst`, `Editor` and `Viewer` (the real project id replaces the placeholder). The creator is attached as `Admin`.

Exactly one platform role is the **default**; it cannot be deleted and cannot be a project template. Change it with Administration, Roles, "Set as default role" (`PUT /admin/roles/{roleId}/default`).

## Guard rails

- **Defining roles needs only `roles:write`.** You can save a role, or make it the default, without holding what it grants (the same trust model as assigning below), so `roles:write` is root-equivalent, even when limited to one platform role: whoever holds that role can rewrite it to grant everything. A project's own role must name only that project (`422 ROLE_POLICY_INVALID` otherwise), so `roles:write` on a project's roles reaches no further than that project.
- **Acting as an account needs control of it.** See [Acting as another account](#acting-as-another-account).
- **Assigning works like `iam:PassRole`.** To attach or detach a role you need `roles:assign` on the resource of that role (`role/<roleId>` platform-wide, `project/<projectId>/role/<roleId>` inside a project). You do **not** need to hold what the role grants, so a project `Admin` can give a member any role inside the project, and `roles:assign` on `*` is root-equivalent. Scope it with resources: see [Roles and policies](roles-and-policies.md#let-people-assign-roles-rolesassign).
- **Last full access.** A change that would leave no platform-wide unconditional `*` on `*` attachment is refused with `409 ROLE_LAST_FULL_ACCESS` ("This would leave nobody with full access."). A workspace that never had such a holder is not blocked.
- **Default role.** Exactly one, undeletable, never a template.
- **Built-in roles** can be edited, not deleted.
- **Privileged operations have their own routes.** A user's roles change only through `PUT /admin/users/{id}/roles` (`roles:assign` on each role added or removed), a global agent's through `PUT /admin/agents/{id}/roles` (the same, plus `agents:write` on the agent); create/update of users and agents reject a role field.
- **Agents and service accounts are judged as themselves.** A request authenticated with an agent's or a service account's API key is evaluated against that account's own attachments, and only those. An agent never borrows the permissions of the person it is chatting with.

## Project export

`project:export` is a deliberate exception to the rules above: it is the permission to take a **complete copy of the project**. The archive is built by a background worker with no per-caller scope, so it contains every task, comment, activity and document, including rows the holder's role hides with a `Deny` or a condition (a single task, a task type, a docs folder, a sprint...). The holder does not need `tasks:read` or `docs:read`. Exports are shared per project: anyone holding `project:export` can list and download any export of that project.

Treat `project:export` as equivalent to full read access to the project. Grant it only to roles you would trust with all of it, and do not rely on `Deny` or conditions to keep content from a role that holds it.

## List scoping

A route gate on `project/<id>` cannot hide individual rows, so list endpoints also apply the caller's **scope** inside the SQL query, before pagination and counts. A `Deny` on one agent hides it from lists; a role limited to Sprint 5 lists only Sprint 5's tasks. Scoped kinds: agents, environments, tasks (including "assigned to me" and manual task positions), docs, sprints, views, workflows, conversations and annotations. The activity logs only list entries about entities the caller may read, and a `Deny` on an agent also hides that agent's conversations. The workspace open-task and agent counts only count the tasks and agents the caller may read in each project. The global chat list, and the agents Auto mode picks from, only cover global agents the caller may chat with. A condition that cannot be expressed in SQL for a kind fails the request closed.

`GET /projects` shows every project to holders of `projects:read` on `project`, and otherwise only the caller's own projects. `GET /project-groups` shows a group to anyone who sees a project in it, and to holders of `project_groups:read`, `project_groups:write` or `projects:create` on it.

## In the web app

- **Role dialog** (Administration, Roles, or a project's Roles page): name, **description**, and the permissions in two views of one policy.
  - **Simple** is a checkbox per permission, grouped by area. A role with `*` shows as *Full access*.
  - **Advanced (JSON)** edits the policy document, validates as you type (errors addressed by path, for example `statements[0].actions[1]`) and offers **Simulate**.
  - A role opens in Advanced, and stays JSON-only, when the checkboxes cannot express it: a `Deny`, conditions, resources other than the whole workspace or project, or actions the list does not offer. The dialog says why; nothing is dropped silently.
- **Role selection.** Users (Administration, Users), global agents and project members (a project's Team page) use a searchable multi-select: filter by name or description, keyboard navigation, selected count and Clear. A project member must keep at least one role.
- **Role badges.** Users, members and agents show their roles as badges: a tinted pill with the description in a tooltip, a `+N` overflow popover, and tags for **Default**, **Built-in** (system roles) and **Full access**.
- The UI only offers what the API would accept, using the same actions read from `GET /users/me/global-permissions` and `GET /projects/{id}/members/me/permissions`. The server remains the authority.
- On the home page, administrators with `plugins:write` see a banner when installed plugins still use the retired `requirePermissions` (see [Plugins](#plugins)).

## API and MCP surface

Full reference: [Roles and policies API](../api/roles-and-policies.md).

| Purpose | Endpoint |
|---|---|
| Platform roles | `GET/POST /admin/roles`, `GET/PUT/DELETE /admin/roles/{roleId}`, `PUT /admin/roles/{roleId}/default` |
| Project roles | `GET/POST /projects/{projectId}/roles`, `GET/PUT/DELETE /projects/{projectId}/roles/{roleId}` |
| Attachments | `GET/PUT /admin/users/{id}/roles`, `GET/PUT /admin/agents/{id}/roles`, `GET/PUT /projects/{projectId}/members/{memberId}/roles` (replace-sets of `role_ids`) |
| Editor helpers | `GET /roles/actions`, `GET /roles/attribute-schema`, `POST /roles/validate`, `POST /roles/simulate` |
| What can I do? | `GET /users/me/global-permissions`, `GET /projects/{projectId}/members/me/permissions`, `GET /agents/me/global-permissions`; each returns `{"actions": [...]}`, and the project one also `"member"`: whether the caller is a member of the project |

The MCP server (`apps/mcp`) exposes `list_project_roles`, `create_project_role`, `update_project_role`, `delete_project_role` (a role is `name`, `description` and an IAM `policy`), `add_project_member` and `update_project_member_role` (both take `roleIds`) and `get_my_project_permissions` (the IAM actions you hold in a project). Each call is authorized by the API like any other; see [MCP server setup](mcp-server-setup.md).

### Plugins

Plugin manifests declare authorization with `requireActions` and IAM actions; `customPermissions[].key` are actions in the plugin's namespace, registered while the plugin is installed. `requirePermissions` is rejected at install. An installed plugin whose package still declares it is flagged `legacy_permissions` by `GET /api/v1/plugins`. See [backend plugin system](../plugins/backend-plugin-system.md#route-middleware-policy).

## Upgrade notes

**Chatting with global agents now needs a permission** (migration `000115`). It was open to every signed-in account. Existing workspace roles got `conversations:read` and `conversations:write` on `agent/*`, so their holders keep access. Accounts without a workspace role, such as new service accounts, lose it. If you keep a restricted role, for example for external users, remove the permission from it: see [Keep external users out of global chat](roles-and-policies.md#keep-external-users-out-of-global-chat).

**Check these when upgrading to the release with account control:**

- **`Deny` now limits only its own role.** A role that contains only `Deny` statements does nothing, so anyone restricted by one regains access. Move each such `Deny` into every role that grants the access.
- `users:write` alone no longer resets the password or changes the email of an account whose roles you neither hold nor may assign.
- `agents:write` or `service_accounts:write` alone no longer configures, or mints a key for, such an account.
- Creating a user or a global agent needs the default role, held or assignable.

### From the old permission model

Upgrading from the old flat-permission model is a breaking release with one-way migrations `000064` to `000068` (**back up first**). Roles, project roles, memberships and plugin manifests are converted and checked automatically before the migration commits.

**Restricted agents and environments are not migrated.** After the upgrade they are open to everyone their roles allow until an administrator adds a `Deny` to each role that grants the access (see [Restrict an agent](roles-and-policies.md#restrict-an-agent)). The migration logs how many it left behind. The legacy tables stay in the database, unread, so you can look up who had access. Read the [Upgrading](../deployment/README.md#upgrading-to-iam-authorization-migrations-000064-000068) before upgrading.

**`tasks:comment` and `tasks:delete` were split out of `tasks:write`** (migration `000112`). Roles that had `tasks:write` got both, so nothing changes for them. A role you create afterwards with only `tasks:write`, for example from a script, can neither comment on tasks nor delete them. Agents reply through comments, so give their roles `tasks:comment`. The same goes for a new `Deny`: one that names only `tasks:write` no longer stops deleting or commenting, so name all three to block them.

**`docs:delete` was split out of `docs:write`** (migration `000125`), and deleting documents is now for project admins. Members with the built-in `Editor` or `Analyst` role can no longer delete documents or documentation folders, in existing projects too; to give that back, add `docs:delete` to the role. Every other role that had `docs:write` got `docs:delete`, so nothing changes for it. The migration knows the two built-in roles by their names: one you renamed got `docs:delete`, and a project role of your own called `Editor` or `Analyst` did not, so check those after upgrading. As with tasks, a new `Deny` must name both to block both.

## Cheat sheet

1. Default deny: no matching `Allow`, no access.
2. A matching `Deny` beats the `Allow`s of the same role. Permissions add up across roles.
3. Actions are `domain:verb`; wildcards are `*` and `domain:*` only.
4. Resources are paths; mid-path `*` is one segment, trailing `*` is everything below (and the parent).
5. A project-scoped attachment only ever acts inside its project.
6. A project-owned role may name only its own project; a template (`project/*` only) attaches per project only.
7. Conditions use declared attributes; all must hold; missing attribute: positive false, negated true.
8. Built-in roles are editable, not deletable; startup resets them to the shipped policy, so put custom policies in a role with another name.
9. Saving a role needs `roles:write`, assigning one needs `roles:assign` on that role (PassRole style); neither asks you to hold what it grants. The last full-access holder cannot be removed.
10. Acting as an account needs control of it: every role it holds must be one you hold or may assign.
11. Use Simulate (`POST /roles/simulate`) before you save a policy you are unsure about.

## Troubleshooting and FAQ

### 403 vs 404

- **401**: no or invalid credentials.
- **403 `FORBIDDEN`**: authenticated, but the gate refused. The caller's roles lack a required action on that resource, or a `Deny` matches. A caller with no roles gets 403 on every guarded route. Gates run before the handler, so 403 does not mean the thing exists.
- **404**: the gate passed and the entity is not there (or is not in that project), for example `ROLE_NOT_FOUND` for a role id from another project.
- There are no public projects: a caller who is not signed in gets 401 on every project route.

### Common errors

| Symptom | Cause and fix |
|---|---|
| `422 ROLE_NOT_ATTACHABLE` ("role is not attachable") | You tried to attach a project template (all resources `project/*`) platform-wide or make it the default, or attach a project-owned role outside its project. Attach it per project, or write a workspace role that names specific projects. |
| `422 ROLE_POLICY_INVALID` ("policy is not valid") | See the `issues` list; each has a `path`. Typical: `unknown action` (typo, or the plugin that defines it is not installed), `invalid resource ...: empty segment` or `unknown root`, a condition key that fits none of the statement's resources, an unknown operator, unknown fields. On a project's Roles page, `statements[i].resources[j]` means the resource is outside the project. |
| `403` resetting a password, creating a key, configuring an agent or creating a user although you have the action | You do not [control](#acting-as-another-account) the account: it holds (or would start with) a role you neither hold nor may assign, perhaps through a project group. |
| `403` when saving or attaching a role | You lack `roles:write` (saving) or `roles:assign` on the role's resource (attaching). What the role grants is not checked. |
| `409 ROLE_LAST_FULL_ACCESS` | The change would remove the last platform-wide `*` on `*`. Attach another full-access role first. |
| `409 ROLE_IS_SYSTEM` / `ROLE_IS_DEFAULT` | Built-in roles and the default role cannot be deleted. Make another role the default first. |
| `400 ROLE_REQUIRED` | A project member or project agent needs at least one role. |
| `403 PROJECT_MEMBERSHIP_REQUIRED` | You hold the action's permission (for example through a workspace-wide role such as `SUPER_ADMIN`) but your account is not an active member of the project, and the action records a member identity: chat sessions, conversations, task and doc comments, assignees. Add yourself to the project, then retry. |
| A member sees an empty project | No role is attached to them in that project, or none of their roles allows anything there. |
| A `Deny` seems ignored | Another of the principal's roles allows the same thing; a `Deny` limits only its own role. Its resources must also name the thing (`project/<id>/agent/<agentId>`). |
| A task-limited role cannot create tasks | Creates are judged on the request's attributes; the request must carry a value the condition accepts (for a sprint-limited role, the sprint). |
| An admin cannot edit roles | `ADMIN` holds `roles:read` only. `roles:write` and `roles:assign` are root-equivalent and are seeded only on `SUPER_ADMIN`. |
