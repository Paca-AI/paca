# Project groups

A project group is a workspace-level name that projects are filed under, so that a long project list stays easy to use ([issue 1165](https://github.com/Paca-AI/paca/issues/1165)). A group can also have [members](#members), who get their roles in every project of the group ([discussion 897](https://github.com/Paca-AI/paca/discussions/897)).

**Only the members of a group get access through it**, and filing a project under the group gives it to all of them. Seeing a group, renaming it or creating projects in it gives nothing in the projects that are already there. Access always comes from roles, as described in [authorization](authorization.md).

## Rules

1. A project is in at most one group. Groups are flat.
2. A group's name is returned only to someone who sees a project in it, by the rule of `GET /projects`, or who holds `project_groups:read`, `project_groups:write` or `projects:create` on it. A group can be named after a client, and an external user in one project must not learn who the others are.
3. `project_count` counts only the projects the caller sees. The count can therefore be lower than the number of projects in the group.
4. A project carries only `project_group_id`. The name comes from `GET /project-groups` alone, so there is one place to check for leaks.
5. A group's name never appears in activity, events or error messages. Those outlive a move, and their readers may not be allowed to see the group. Moving a project is recorded as a change of `project_group`, without a name.
6. Two groups may have the same name. Refusing a name would tell the caller about a group they cannot see.
7. Deleting a group keeps its projects. They are left without a group, which is recorded in each of them like moving it out. A group that has members cannot be deleted (`409 PROJECT_GROUP_HAS_MEMBERS`), so deleting one never changes who may see a project.
8. Installed plugins can read group names, as they can read other core tables.

## Actions and resource

The resource is `project_group/<id>`.

| Action | On | Allows |
|---|---|---|
| `project_groups:read` | `project_group/<id>` | See the group, also when it holds no project the caller sees, and its member list |
| `project_groups:write` | `project_group/<id>`; `project_group/*` to create one | Create, rename and delete groups; change their members, together with `roles:assign` |
| `roles:assign` | `project_group/<id>/role/<roleId>` | Give or take that role in the group |
| `projects:create` | `project_group/<id>` | Create a project in the group; also needed to move one into it |
| `projects:create` | `project` | Create a project without a group |

`SUPER_ADMIN` and `ADMIN` hold all of them; `USER` holds none. A role of your own that allows these actions on the resource `*` also covers groups, from the upgrade on. There is no built-in role for a group lead: see the [worked example](../guides/roles-and-policies.md#let-someone-lead-one-project-group). A role held inside a project, directly or through its group, gives nothing on any group.

## Members

A member of a group is a person, an agent or a service account with one or more roles in it. They have these roles in every project of the group, also in projects created in it or moved into it later. Roles are the same as for a member of a project: any workspace role, narrowed to the project, but no role that belongs to a project.

1. **Direct roles and group roles add up.** Neither changes the other. Someone who leaves the group keeps the roles given to them in a project, and loses the projects they were in only through the group.
2. **Roles are read live.** `project_group_members` is the only place where a group role is stored. The view `effective_role_attachments` joins it with the projects of the group, so changing a role, or the policy of one, applies at the next request.
3. **Access also needs an active `project_members` row**, which the rest of the app uses for assignees, mentions and history. The API keeps these rows when the members of a group, its projects or the allow-list of an agent change, in the same transaction and under a lock on the group (`repository/postgres/project_group_sync.go`). A missing row takes access away and never gives it. Someone who comes back gets their old row, with its history.
4. **An agent stays inside its allow-list.** It gets the group's roles only in the projects it is allowed in. The member list marks it as limited while that keeps it out of a project of the group. An agent that belongs to one project cannot join a group. Deleting an agent takes it out of its groups and of every project. That also holds for a global agent deleted from the agents of one project: it is deleted everywhere.
5. **In a project the group is not named.** The Team page and the member list show the roles somebody has through the project's group (`group_roles`), without its name. A member who is there only through the group cannot be removed in the project (`409 PROJECT_MEMBER_FROM_GROUP`); that is done in the group.
6. **A role in use stays.** A role that somebody holds in a group cannot be deleted (`409 ROLE_USED_BY_PROJECT_GROUP`).
7. **Activity.** Coming to a project or leaving it because of a group is recorded there as `member.added` or `member.removed` with `via_group: true`. The entry does not name the group. A change of roles alone writes none.
8. **Deleted users** have no access. They keep their place in the group, marked as deleted, until somebody takes them out, and do not become members of projects that come into the group later.
9. **Acting as a member takes control of the group's roles.** Resetting a member's password, or taking the key of an agent, needs control over every role they hold in a group, also while the group has no project. See [controlling an account](authorization.md#controlling-an-account).

Changing the members of a group needs `project_groups:read` and `project_groups:write` on the group, and `roles:assign` on `project_group/<id>/role/<roleId>` for each role given or taken. The gate is the one for the members of a project; see [assigning roles](authorization.md#assigning-roles-rolesassign).

## Moving a project

`PUT /projects/{projectId}/group` needs all of:

1. `projects:write` on the project;
2. `roles:assign` on every role in the project, `project/<projectId>/role/*`;
3. `projects:create` on the target group, when there is one.

Rule 2 keeps placing a project with the people who decide who has access to it. Moving a project gives access to the members of the new group and takes it from those who had it only through the old one, so someone who may edit a project's settings but not hand out all its roles cannot do it. A project's `Admin` satisfies rules 1 and 2.

The group is not part of `PATCH /projects/{projectId}`, which needs only `projects:write`. A plugin cannot write `project_groups` or `projects.project_group_id` through its database access either.

## Starred and recent projects

`project_shortlist` keeps, for each account, which projects it starred and when it last opened one. The web app shows them in the project switcher, and the starred ones at the top of the Projects page. The table is never read for authorization: `GET /users/me/project-shortlist` returns only projects that `GET /projects` would list, so a star does not keep a project visible after access has ended.

## In the web app

- **Projects** (`/projects`) shows starred projects, then a section for each group, then the projects without a group. `GET /projects?sort=group` uses the same order as `GET /project-groups`, so further pages fill the sections from top to bottom.
- While no group is visible, the page is one list and the project switcher works as it did before groups existed.
- **New project** offers only the groups the person may create in. "No group" is offered to those who hold `projects:create` on `project`; everyone else has to choose a group.
- **Move to group**, in the menu of a project, says so when the person may not edit the project or assign roles in it. The API checks the full rule, so a move is still refused when they may assign only some of the roles. Before a move, the app says who gets access and who loses it.
- **Members** (`/project-groups/<id>`), in the menu of a group, lists the members of a group and adds, changes and removes them. It opens for those who hold `project_groups:read` on the group. The controls for changing them show only when the `actions` of the group have `project_groups:read`, `project_groups:write` and `roles:assign`.
- An open project follows a change of the viewer's roles at once. The list of projects does so when it is next loaded.

## Endpoints

See [HTTP API design](../api/http-design.md#project-groups). The MCP server has `list_project_groups` and `move_project_to_group`, and `create_project` takes an optional `project_group_id`. `list_project_members` shows the roles held through the group. It has no tool that changes the members of a group.
