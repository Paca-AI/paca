# Initiatives: planning across projects

**Status:** phases 1a–1c (see [Delivery](#delivery)) are implemented; later phases are not. Addresses [issue 858](https://github.com/Paca-AI/paca/issues/858).

An initiative is a workspace-level outcome that work in several projects contributes to. It records what is being improved, how that is measured, which projects take part, and which epics and tasks contribute. Work stays in its own project.

## Name

**Use "Initiative".**

- It is the established word for this level. [Linear](https://linear.app/docs/initiatives) uses Initiatives to group projects under larger objectives, and [Jira Plans](https://www.atlassian.com/agile/project-management/epics-stories-themes) places initiatives above epics. In Azure DevOps it is not built in; teams [add a level above Epic](https://learn.microsoft.com/en-us/azure/devops/reference/add-portfolio-backlogs?view=azure-devops) as a custom type.
- A search of the repository found no domain concept, table, route or UI term that uses it.
- The issue author already calls it that.

| Alternative | Why not |
|---|---|
| Goal | Sprints already have a goal (`sprint.goal`, also usable in automation conditions) |
| Objective | Suggests OKRs, with several key results per objective |
| Portfolio | Names a container of projects, not one outcome |
| Program | Suggests an organisational unit |
| Theme | Suggests a label with no target or end date |
| Roadmap | Names a view; the former Roadmap view is now Gantt |

### Plugin namespace

A plugin's own permissions use the last segment of its id as their namespace, so `com.nkmakes.initiatives` owns `initiatives`. The [published plugin](https://github.com/nkmakes/paca-plugin-initiatives) declares only `db.read` and `db.write` and gates its routes on `plugins:write`, so it does not clash with the built-in `initiatives:read` and `initiatives:write`. The host refuses any plugin that declares either of those two (`Registry.SetPluginActions`), so mention them in the release notes. Its tables live in the plugin's own database schema and its routes under `/plugins/`, so neither clashes.

### Wording

- UI: "Initiative" / "Initiatives". The measurable part is the "success metric". Avoid "goal".
- Code: `initiative` (domain, tables, IAM resource), `initiatives` (routes, IAM action domain).
- A project may already have a custom task type named "Initiative". That is allowed and unrelated.
- Suggested translations, to be confirmed by native speakers: es *Iniciativa*, fr *Initiative*, ja *イニシアチブ*, ko *이니셔티브*, pt-BR *Iniciativa*, ru *Инициатива*, vi *Sáng kiến*, zh-CN *举措*.

## Scope of the first version

In: create and edit initiatives, one success metric each, participating projects, links to epics and tasks, work and outcome progress, list and detail pages, and timelines built on the existing Gantt view.

Out: nesting, several metrics, metric history, comments and activity log, notifications, live updates, project export, cross-project dependencies ([issue 320](https://github.com/Paca-AI/paca/issues/320)).

## Data model

Migration `000108_add_initiatives.sql`.

```sql
CREATE TABLE initiatives (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    title             TEXT        NOT NULL,
    description       JSONB,
    status            TEXT        NOT NULL DEFAULT 'proposed'
                      CHECK (status IN ('proposed','active','paused','completed','canceled')),
    importance        INTEGER     NOT NULL DEFAULT 0,
    owner_id          UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    start_date        DATE,
    target_date       DATE,
    metric_name       TEXT,
    metric_unit       TEXT,
    metric_baseline   NUMERIC,
    metric_target     NUMERIC,
    metric_current    NUMERIC,
    metric_updated_at TIMESTAMPTZ,
    created_by        UUID        REFERENCES accounts(id) ON DELETE SET NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ,
    CHECK (start_date IS NULL OR target_date IS NULL OR start_date <= target_date)
);
CREATE INDEX idx_initiatives_keyset ON initiatives (created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE TABLE initiative_projects (
    initiative_id UUID NOT NULL REFERENCES initiatives(id) ON DELETE CASCADE,
    project_id    UUID NOT NULL REFERENCES projects(id)    ON DELETE CASCADE,
    created_by    UUID REFERENCES accounts(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (initiative_id, project_id)
);
CREATE INDEX idx_initiative_projects_project ON initiative_projects (project_id);

CREATE TABLE initiative_tasks (
    initiative_id UUID NOT NULL REFERENCES initiatives(id) ON DELETE CASCADE,
    task_id       UUID NOT NULL REFERENCES tasks(id)       ON DELETE CASCADE,
    created_by    UUID REFERENCES accounts(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (initiative_id, task_id)
);
CREATE INDEX idx_initiative_tasks_task ON initiative_tasks (task_id);
```

Rules:

- A task can belong to several initiatives.
- Only direct links are stored. Descendants of a linked task are worked out at read time.
- Linking a task adds its project to the participating projects in the same transaction.
- Removing a project removes the initiative's links to that project's tasks.
- Soft-deleted tasks and projects are filtered out on read. Their links remain, so restoring brings them back.

## Authorization

This follows [authorization.md](authorization.md): every decision is a router gate.

### New actions and resource

- Actions `initiatives:read` and `initiatives:write`. Write covers create, edit, delete and linking.
- Platform resource `initiative/<id>`, with platform root `initiative/*`.

Changes needed:

| File | Change |
|---|---|
| `platform/authz/iam/actions.go` | Declare both actions and add them to `BuiltinActions()` |
| `platform/authz/iam/validate.go` | Add `initiative` to `resourceRoots` |
| `platform/authz/iam/resource.go` | `PlatformRootFor`: `initiatives` → `initiative/*` |
| `platform/authz/iam/platform_roots_sync_test.go` | Add the domain |
| `apps/web/src/lib/policy/codec.ts` | `PLATFORM_ROOTS` only |

`initiative/*` is deliberately left out of `PLATFORM_RESOURCES`, as `file/*` is: adding it would make the role editor treat every role saved with the old full list as too specific to edit with checkboxes.

### Default roles

| Role | Grant |
|---|---|
| SUPER_ADMIN | Already covered by `*` |
| ADMIN | `initiatives:read`, `initiatives:write` on `initiative/*` |
| USER | None |
| Project roles | None; they cannot name a platform resource |

The migration adds the ADMIN statement to existing installations, as `000093_file_management.sql` did for files. USER gets nothing because an initiative's title and description are visible to every reader; an administrator grants access on purpose.

**Limitation:** project agents hold only project roles, so they cannot reach initiatives. Global agents, service accounts and users can, through platform roles.

### Routes

All under `/api/v1`. "Entity" means `require.PlatformEntity("initiative", "initiativeId", …)`.

| Method and path | Gates |
|---|---|
| `GET /initiatives` | Global `initiatives:read` |
| `POST /initiatives` | Global `initiatives:write` |
| `GET /initiatives/{initiativeId}` | Entity read |
| `PATCH /initiatives/{initiativeId}` | Entity write |
| `DELETE /initiatives/{initiativeId}` | Entity write |
| `PUT /initiatives/{initiativeId}/projects/{projectId}` | Entity write, project `tasks:read` |
| `DELETE /initiatives/{initiativeId}/projects/{projectId}` | Entity write |
| `GET /initiatives/{initiativeId}/tasks` | Entity read |
| `PUT /initiatives/{initiativeId}/projects/{projectId}/tasks/{taskId}` | Entity write, task `tasks:read` |
| `DELETE /initiatives/{initiativeId}/tasks/{taskId}` | Entity write |
| `GET /projects/{projectId}/tasks/{taskId}/initiatives` | Task `tasks:read`, Global `initiatives:read` |

The project and task are in the link path so the router can gate them. The service must still reject a task whose `project_id` differs from the path, as `CreateTaskLink` does; otherwise a caller could pass the gate with one project and name another project's task.

Linking needs only `tasks:read` on the task because it changes nothing in the source project.

Every change to an initiative's links locks its row first, so adding a task cannot interleave with removing its project. `PATCH` reads and writes under the same lock, so two edits to different fields both survive.

Removing a link needs only `initiatives:write`, so an editor who has lost access to a project can still clean up. The consequence: an initiative editor can remove another team's links.

`GET /initiatives` passes the collection gate and then applies the caller's per-initiative `initiatives:read` scope (`ListPlatformScope`, `iam.WithScope`) inside the query, before pagination. A `Deny` on one `initiative/<id>` therefore removes it from the list as well. A role limited to specific `initiative/<id>` resources can still open those initiatives but fails the collection gate on the list.

## Visibility of linked work

The initiative itself is shown to anyone with `initiatives:read` on it. Its contents are filtered by each source project:

1. The handler collects the project ids behind the initiative.
2. It calls `ListScopes(principal, "tasks:read", ids, "task")` and attaches the result with `iam.WithProjectScopes`.
3. The repository applies `projectScopesSQL` inside the query.

This is the list-filtering pattern of `GET /users/me/waiting-tasks`, with one difference: the project ids come from the initiative, not from the caller's memberships, so platform-wide grants work too. The scopes must always be attached, because the repository treats a context without them as an internal, unrestricted caller. Cover this with a test.

Consequences:

- A participating project is listed only when the caller may read tasks there at all (their `tasks:read` scope is not deny-all), even if nothing is linked in it yet. Otherwise a project just added would not appear.
- Responses carry a boolean `partial` when anything is hidden, including a directly linked task whose subtasks are visible. No hidden counts, names or ids are returned. The boolean does reveal that something is hidden.

## Progress

Two separate numbers.

### Work progress

The set is every directly linked task plus all descendants, each counted once. A subtask belongs to its parent's project: a legacy link to a parent in another project is ignored. Only **leaf tasks** are counted (tasks with no live subtasks in their project), so an epic and its stories are not both counted. An epic with no children counts as one. A task is done when its status category is `done`.

```sql
WITH RECURSIVE linked AS (
    SELECT t.id, t.project_id
      FROM initiative_tasks it
      JOIN tasks t ON t.id = it.task_id
     WHERE it.initiative_id = $1 AND t.deleted_at IS NULL
    UNION                      -- removes duplicates and ends parent cycles
    SELECT c.id, c.project_id
      FROM tasks c
      JOIN linked l ON c.parent_task_id = l.id AND c.project_id = l.project_id
     WHERE c.deleted_at IS NULL
)
SELECT tasks.project_id,
       COUNT(*)                                    AS total,
       COUNT(*) FILTER (WHERE ts.category = 'done') AS done
  FROM tasks
  JOIN linked        ON linked.id = tasks.id
  JOIN projects p    ON p.id = tasks.project_id AND p.deleted_at IS NULL
  LEFT JOIN task_statuses ts ON ts.id = tasks.status_id
 WHERE NOT EXISTS (SELECT 1 FROM tasks c
                    WHERE c.parent_task_id = tasks.id AND c.project_id = tasks.project_id
                      AND c.deleted_at IS NULL)
   AND /* projectScopesSQL */ TRUE
 GROUP BY tasks.project_id;
```

Whether a task is a leaf is decided on the full tree, before scoping. Two viewers with different access may see different percentages; `partial` tells them why.

### Outcome progress

`(current − baseline) / (target − baseline)`.

This works for metrics that should rise or fall. It is `null` when a value is missing, target equals baseline, or the values are so far apart that the ratio is not a finite number. The API returns the raw ratio, which can be below 0 or above 1; the UI clamps the bar and shows the real number. `metric_current` is entered by hand, and `metric_updated_at` shows how old it is.

Finishing all work does not complete an initiative. Status is changed by a person.

## API shapes

`GET /initiatives/{initiativeId}`:

```json
{
  "id": "…",
  "title": "More leads reply",
  "description": [],
  "status": "active",
  "importance": 2,
  "owner_id": "…",
  "start_date": "2027-01-01",
  "target_date": "2027-03-31",
  "metric": { "name": "Reply rate", "unit": "%", "baseline": 8, "target": 15, "current": 11,
              "updated_at": "2027-02-01T09:00:00Z", "progress": 0.4286 },
  "work": { "total": 24, "done": 9, "partial": false,
            "projects": [ { "project_id": "…", "total": 14, "done": 6 } ] },
  "created_at": "…",
  "updated_at": "…"
}
```

- `GET /initiatives` takes `status`, `owner_id`, `page_size` and `cursor` (keyset on `created_at, id`). Items carry `work` totals, computed for the whole page in one query.
- `PATCH` changes only the fields sent; `null` clears. Sending `metric.current` sets `updated_at`.
- `GET /initiatives/{initiativeId}/tasks` returns the readable direct links, paginated, each as a full task representation with its key and own done/total. The client expands subtasks through the existing project task routes.
- `PUT` link routes are idempotent.
- New error codes: `INITIATIVE_NOT_FOUND`, `INITIATIVE_TITLE_INVALID`, `INITIATIVE_STATUS_INVALID`, `INITIATIVE_DATES_INVALID`.

## Views

Initiatives do not reuse saved project views in the first version. A `sprint_views` row belongs to one project and one of the `sprint`, `backlog` or `timeline` contexts, and its columns and filters refer to that project's statuses and types. Initiative pages have fixed views instead, laid out like the project views and the task page. Filters and the active view live in the URL; display choices such as zoom are remembered in the browser.

### All initiatives (`/initiatives`)

| View | Shows | Editing | Phase |
|---|---|---|---|
| Table (default) | Collapsible groups by status; columns title, owner, importance, target date, outcome bar, work bar. Filter chips: status, owner | Create (also from the foot of a group, in that status), open | 1b |
| Board | Cards in columns by initiative status | Drag to change status | 2 |
| Timeline | One bar per initiative from start date to target date, grouped by status (`GanttView`) | Drag to change dates or status | 1c |

Board and Timeline need no cross-project data, because status and dates belong to the initiative. Editing needs `initiatives:write`.

An initiative with a target date in the past that is not `completed` or `canceled` is marked overdue. Health ratings such as "at risk" are not included.

### One initiative (`/initiatives/{id}`)

The page follows the task page: a breadcrumb bar with a menu (delete), a title edited in place, and one column of sections.

| Section | Shows | Editing | Phase |
|---|---|---|---|
| Properties | Status, dates, owner, importance, created at | Each saves on its own; created at is read only | 1b |
| Progress | Outcome, work and time on one scale with today marked across all three | Update the metric's value; define or change the metric | 1b |
| Description | The description | Edit in place | 1b |
| Linked work, List (default) | Linked epics and tasks in collapsible groups by project: key, title, status, assignees, due date, own done/total. Rows expand to subtasks. A task opens in its own project | Add work (from any project), unlink, remove a project (after confirmation, as it unlinks that project's tasks) | 1b |
| Linked work, Timeline | Linked work grouped by project, rows expanding to subtasks (`GanttView`) | Drag to reschedule, per row | 1c |
| Linked work, Board | Linked leaf tasks in columns by status **category**, because each project names its own statuses | Read only | 3 |

There is no edit dialog: every field is changed on the page. The create dialog has the title, the description, the same property pills, and the success metric with a preview of its progress.

When `partial` is set, Linked work and the progress card say that some linked work is hidden. Empty states: no linked work offers "Add work"; linked work that is all hidden says so instead of showing 0%.

### Timelines reuse the Gantt view

Both timelines render `components/projects/interactions/gantt-view.tsx`. Do not build a second chart: zoom, the today line, drag to reschedule, undo, the resizable task column and dependency arrows come with it.

#### Initiative timeline (all initiatives)

An adapter presents each initiative as a row:

| `GanttView` input | Value |
|---|---|
| `tasks` | One `Task`-shaped object per initiative: `id`, `title`, `start_date`, `due_date` = target date, `updated_at`; `task_number` 0, no type, no subtasks |
| `statuses` | The five initiative statuses as `TaskStatus` objects; each row's `status_id` is its status |
| `viewConfig` | `fields: ["title"]` hides assignees; subtasks hidden |
| `onRescheduleTask` | `PATCH /initiatives/{id}`, mapping `due_date` back to `target_date` |
| `onMoveToColumn` | `PATCH` of `status` |
| `canEdit` | The caller has `initiatives:write` |
| `onTaskClick` | Opens the initiative |

Keep the adapter in `components/initiatives/`, so initiative types do not leak into the Gantt view. Bars look like task bars, including the overdue colour for a past end date. A completed initiative would therefore show as overdue; add an optional `isOverdue(task)` override.

#### Work timeline (one initiative)

Roots are the directly linked tasks, so `GET /initiatives/{initiativeId}/tasks` returns full task representations (dates, `status_id`, `version`, `subtask_count`). The component assumes one project in a few places, so it needs these changes. Each keeps the current behaviour for project timelines.

| Today | Change |
|---|---|
| Subtasks load only when a `projectId` prop is set, and use it | Load each row's children with the parent's `project_id` |
| One `taskIdPrefix` | Optional `taskIdPrefixOf(task)` |
| One `canEdit` for all rows | Optional `canRescheduleTask(task)`, checked before a drag starts and when handles are drawn |
| `onRescheduleTask(taskId, update)` | Also pass the task, so the page knows which project to save to, including for lazily loaded subtasks |
| No grouping by project | Add a `project` case to `getColumnGroupDefs` and `getTaskColumnKeys` in `view-utils.ts`, taken only when the view passes `projects`: elsewhere `project` may be a custom field's key |
| Fixed "Task" column heading and empty message | Optional label overrides |

The page supplies the rest through existing props:

- `statuses`, `taskTypes` and `members`: concatenated from the visible projects; ids are unique, so lookups by id keep working.
- `columnBy="project"`.
- `onMoveToColumn`, `onCreateTask` and `onReorderTask`: omitted. Assignees are then read only, and there is no drag between groups.
- `canRescheduleTask`: from the caller's permissions in each project. This is a hint; the project's task `PATCH` still decides, and a refused save already snaps the bar back with an error.
- `blockLinks`: the `blocks` links of every visible project, joined. Links cannot cross projects today, so arrows work without further changes.
- `viewKey="initiative:{id}"` keeps expanded rows separate; `zoom` is remembered in the browser.

A task linked directly and also under a linked epic appears twice once the epic is expanded. This is acceptable; progress still counts it once.

The [prototype branch](https://github.com/nkmakes/paca/tree/initiatives-native) already adds a per-row reschedule check and per-row ID labels to `GanttView`.

### Elsewhere in the app

| Place | Shows | Phase |
|---|---|---|
| Home | Active initiatives with both bars and target date | 2 |
| Task detail | Chips for the initiatives that link this task. A subtask of a linked epic shows them as inherited | 2 |
| Project | "Initiatives" list of those this project takes part in | 2 |

Task detail reads `GET /projects/{projectId}/tasks/{taskId}/initiatives`. Each item in `data.items` has `id`, `title` and `inherited`. The lookup walks up the task's parent chain and stops at a deleted or unreadable parent or a project boundary. It applies the same per-initiative scope as the initiative list. A direct link takes precedence over inherited links to the same initiative. Direct links come first, then inherited ones, each group ordered by title and id.

The project list uses `GET /projects/{projectId}/initiatives`, gated by project `tasks:read` and Global `initiatives:read`. A `project_id` filter on `GET /initiatives` would instead let a caller learn which initiatives involve a project they cannot read.

Dashboard panels and plugin extension points for initiatives are left for later.

## Code layout

Backend (`services/api/internal`): `domain/initiative`, `service/initiative`, `repository/postgres/initiative_repository.go`, `transport/http/{handler,dto}`, routes in `transport/http/router`, wiring in `bootstrap`.

Web (`apps/web/src`):

- Routes `_authenticated/initiatives/index.tsx` and `$initiativeId.tsx`.
- A sidebar item in the workspace section, shown with `initiatives:read`.
- `lib/initiative-api.ts` and `components/initiatives/`.
- Pages follow [Views](#views). The "Add work" picker searches one chosen project.
- Strings in all eleven locales.
- The owner picker searches users only for a caller with `users:read`, and loads them when it is opened; others can choose themselves, nobody, or keep the current owner. The API checks that a new owner is a live account.

Live updates are not included. Changes to tasks are announced per project, so the pages refetch on focus and after their own edits.

## Testing

- Router: `route_coverage_test.go` and `authorization_test.go` cover the new routes.
- IAM: platform root, policy validation, web codec sync.
- Repository: deduplication when both an epic and its child are linked; parent cycles; soft-deleted tasks and projects; a caller with access to one of two projects; a caller with a conditional task scope.
- Service: task and project mismatch is rejected; linking adds the project; removing a project removes its links.
- Migration: ADMIN gains the grant; running it twice changes nothing.
- Gantt: existing `gantt-view` and `gantt-nesting` tests still pass; new tests for rows from two projects (grouping, ID labels, children fetched from the right project, a row that cannot be rescheduled, the save going to the right project).
- End to end: create, link epics from two projects, finish a task, check both bars, then view as a restricted user.

## Delivery

| Phase | Contents |
|---|---|
| 1a (done) | Migration, IAM, API, tests |
| 1b (done) | Initiative table, Overview and Work tabs, role editor labels, docs |
| 1c (done) | Both timelines on `GanttView` |
| 2 | Initiative board, Home widget, task chips, project list, MCP tools and skill |
| 3 | Metric history, activity and comments, Board of linked work |
| 4 | Cross-project dependencies |

## Open questions

1. Should USER get `initiatives:read` by default? Proposed: no.
2. Is one metric enough? Proposed: yes. More would move the metric columns into their own table.
3. Is nesting needed? Proposed: no.
4. Do project agents need initiative access? That needs a separate design, because project roles cannot grant platform resources.
5. Should story points weight work progress? Proposed: count tasks first.
