# Project groups

A project group is a workspace-level name that projects are filed under, so that a long project list stays easy to use. Addresses [issue 1165](https://github.com/Paca-AI/paca/issues/1165).

**A group gives nobody access to a project.** Access comes only from roles, as described in [authorization](authorization.md).

## Rules

1. A project is in at most one group. Groups are flat.
2. A group's name is returned only to someone who sees a project in it, by the rule of `GET /projects`, or who holds `project_groups:read`, `project_groups:write` or `projects:create` on it. A group can be named after a client, and an external user in one project must not learn who the others are.
3. `project_count` counts only the projects the caller sees. The count can therefore be lower than the number of projects in the group.
4. A project carries only `project_group_id`. The name comes from `GET /project-groups` alone, so there is one place to check for leaks.
5. A group's name never appears in activity, events or error messages. Those outlive a move, and their readers may not be allowed to see the group. Moving a project is recorded as a change of `project_group`, without a name.
6. Two groups may have the same name. Refusing a name would tell the caller about a group they cannot see.
7. Deleting a group keeps its projects. They are left without a group, which is recorded in each of them like moving it out.
8. Installed plugins can read group names, as they can read other core tables.

## Actions and resource

The resource is `project_group/<id>`.

| Action | On | Allows |
|---|---|---|
| `project_groups:read` | `project_group/<id>` | See the group, also when it holds no project the caller sees |
| `project_groups:write` | `project_group/<id>`; `project_group/*` to create one | Create, rename and delete groups |
| `projects:create` | `project_group/<id>` | Create a project in the group; also needed to move one into it |
| `projects:create` | `project` | Create a project without a group |

`SUPER_ADMIN` and `ADMIN` hold all of them; `USER` holds none. A role of your own that allows these actions on the resource `*` also covers groups, from the upgrade on. There is no built-in role for a group lead: see the [worked example](../guides/roles-and-policies.md#let-someone-lead-one-project-group). A role held inside a project gives nothing on any group.

## Moving a project

`PUT /projects/{projectId}/group` needs all of:

1. `projects:write` on the project;
2. `roles:assign` on every role in the project, `project/<projectId>/role/*`;
3. `projects:create` on the target group, when there is one.

Rule 2 keeps placing a project with the people who decide who has access to it. Someone who may edit a project's settings but not hand out all its roles cannot file it under another group. A project's `Admin` satisfies rules 1 and 2.

The group is not part of `PATCH /projects/{projectId}`, which needs only `projects:write`. A plugin cannot write `project_groups` or `projects.project_group_id` through its database access either.

## Starred and recent projects

`project_shortlist` keeps, for each account, which projects it starred and when it last opened one. The web app shows them in the project switcher, and the starred ones at the top of the Projects page. The table is never read for authorization: `GET /users/me/project-shortlist` returns only projects that `GET /projects` would list, so a star does not keep a project visible after access has ended.

## In the web app

- **Projects** (`/projects`) shows starred projects, then a section for each group, then the projects without a group. `GET /projects?sort=group` uses the same order as `GET /project-groups`, so further pages fill the sections from top to bottom.
- While no group is visible, the page is one list and the project switcher works as it did before groups existed.
- **New project** offers only the groups the person may create in. "No group" is offered to those who hold `projects:create` on `project`; everyone else has to choose a group.
- **Move to group**, in the menu of a project, says so when the person may not edit the project or assign roles in it. The API checks the full rule, so a move is still refused when they may assign only some of the roles.

## Endpoints

See [HTTP API design](../api/http-design.md#project-groups). The MCP server has `list_project_groups` and `move_project_to_group`, and `create_project` takes an optional `project_group_id`.
