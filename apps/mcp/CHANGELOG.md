# Changelog

All notable changes to the Paca MCP server (`@paca-ai/paca-mcp`) will be documented in this file.

The package version follows the main Paca repository release and is published on every new release.

## [Unreleased]

### Added
- Project groups: the `list_project_groups` and `move_project_to_group` tools, an optional `project_group_id` on `create_project`, and the group ID in project output ([#1165](https://github.com/Paca-AI/paca/issues/1165)).
- `list_project_members` shows the roles a member has through the project's group, apart from those given in the project itself, and `update_project_member_role` accepts an empty list for them ([#897](https://github.com/Paca-AI/paca/discussions/897)).

### Changed
- The Files tools work inside a task's folder (`Task attachments/<KEY-n>`), whose files are the task's attachments: `create_file_folder`, `start_file_upload`, `update_file` (rename, and move between the task's own folders; nothing moves in or out). `trash_file` sends a task's attachment to the trash instead of deleting it permanently, and takes `force` for a folder there that still has files, which the API otherwise refuses. All of these also need `tasks:write` on the task ([#876](https://github.com/Paca-AI/paca/issues/876)).
- A locked managed copy can be unlocked or edited (a push, or an update with `source_locked: false`) only by the account that locked it or a role with `docs:lock`. Anyone else gets a 403 `DOC_LOCK_FORBIDDEN` whose details name the locker (`locked_by`); naming the same `source.repository` is no longer enough on its own, and existing locks were assigned to the document's last editor ([#967](https://github.com/Paca-AI/paca/issues/967)).

### Fixed
- `create_task` and `update_task` turn `@username` and `@Name (id: ...)` in the description into mentions of project members, as comments do. Before, they stored plain text: nobody was notified, and editing a description that had mentions turned those into plain text too. Comments also find mentions in table cells now. (Task and document references in an edited description still become plain text.)
- `@username` in a comment is a mention again when a task, document or comment reference follows it, as in `@admin see #Login (id: ...)`. `@Name (id: ...)` also works for a name with parentheses.
- An ID in a tool argument is now encoded as one segment of the API path, and `.`, `..` and empty values are refused. Before, a value such as `../..` or one containing `?` or `#` sent the request, with the API key, to a different route.
- Tasks, documents and comments with a mention, a task reference or a document reference inside a table cell can be read and edited. Every tool that shows the text (`get_task`, `list_tasks`, `read_doc`, `edit_doc`, `pull` and others) failed on them with `node type teamMention not found in schema`.
- `update_automation` can now pause an automation and `get_automation` can list paused automations. Use `status: "inactive"` for both and `status: "active"` to resume or list active automations. Both tools now reject `draft` and `archived`, which the API does not support.
- The automation tools say how a condition compares a multi-select custom field: `equals` is true when the task has that one option, `not_equals` when it does not. The API never matched such a field before.
- The `create_automation` and `update_automation` node descriptions list every built-in type, including the four sprint triggers, and the config of `wait`, `update_sprint` and `complete_sprint`; they name all five actions that do not need a task, and `create_automation` points to these descriptions instead of `get_automation`, which does not list config shapes.
- `create_automation` and `update_automation` list the fields of an edge (`source`, `sourceHandle`, `target`) and describe node `type` and `config` in the schema that `tools/list` returns. The edge items had no schema and the type/config documentation sat only in the server's own validator, so an agent had to guess field names such as `source_node_id`, which the tool rejects. The `create_automation` example used the action type `assign`, which the API refuses; it now shows `update_task` with `assignee_ids`.
- A pipe in table cell text keeps its backslash when a document is read back (`read_doc`, `pull`): `x \| y` came back as `x | y`, which splits the cell, so a table that was read and written again had extra cells ([#968](https://github.com/Paca-AI/paca/issues/968)).
- Files whose name starts with two dots, such as `..notes.md`, are accepted by the document file tools when they sit in an allowed folder, and `pull`/`push` clean up such a leftover `remote_copy`; the path checks treated every relative path starting with `..` as outside the folder. Paths that climb out (`../x`) are still refused.
- `update_task_type` accepts `null` for `icon`, `color` and `description` and clears the value; the API already allowed it (an explicit null clears these fields) but the tool schema rejected it. Same fix `update_task` got in [#611](https://github.com/Paca-AI/paca/issues/611).
- `update_project_member_role` and `remove_project_member` take `memberId`, the member ID that `list_project_members` shows. They took `userId` and put it in `/members/{memberId}`, which the API looks up by member ID, so following the description ("Use list_project_members to get user IDs") always failed with member not found.
- `create_sprint` and `update_sprint` describe `startDate` and `endDate` as an RFC 3339 timestamp, which is what the API accepts. They said ISO 8601, which allows a date-only value such as `2026-12-01`, and the API rejects that (`invalid time value`). Same wording `update_task` got in [#611](https://github.com/Paca-AI/paca/issues/611).
- `list_tasks` and `search_tasks` accept `sprintId: null`, which their descriptions already offered for listing or searching only the backlog; the API and the handlers accepted it, but the advertised tool schema said `string`, so clients that validate arguments rejected it. Same fix `update_task` got in [#597](https://github.com/Paca-AI/paca/issues/597).
- Text in angle brackets outside code, such as `<store>` or the `<string>` in `Promise<string>`, is kept when tasks, documents and comments are saved; it was deleted without an error. HTML tags and comments now show as typed ([#844](https://github.com/Paca-AI/paca/issues/844)).
- Plugin MCP tools load when the Paca host resolves to a private IP (LAN or split-horizon DNS deployment). The `https://` SSRF guard now trusts the configured `PACA_GATEWAY_URL` / `PACA_API_URL` host (hostname and port), as the `http://` branch already did; every plugin's path-only `remoteEntryUrl` resolves against that host and was rejected with `resolves to private/internal IP`, so `bdd_*`, `checklist_*`, `dashboard_*` and `time_logging_*` tools never appeared.
- A checklist item next to a blank line is parsed without a space before its text (`write_doc` and `push` stored `" task"` for `* [ ] task` in a loose list).
- `create_sprint` and `update_sprint` accept a `goal`, and `update_sprint` clears it when `goal` is `null` ([#597](https://github.com/Paca-AI/paca/issues/597)).
- `update_task` accepts `sprintId: null`, which moves the task out of its sprint and back to the backlog ([#597](https://github.com/Paca-AI/paca/issues/597)).
- `update_task` accepts `null` for `assigneeId` (unassigns), `startDate` and `dueDate` (clears the date); the API already allowed it but the tool schema rejected it ([#611](https://github.com/Paca-AI/paca/issues/611)). `statusId` and `typeId` stay plain strings on purpose: the API accepts `null` for them too, but a task with no status or type sits in no board column. The start and due date descriptions now say RFC 3339 timestamp, which is what the API accepts; a date-only value is rejected.
- Preserve legacy link URLs when inline text omits `styles` or sets it to `null`; malformed content still degrades safely to text.
- Malformed BlockNote links in comments degrade to recoverable plain text instead of breaking MCP task and activity reads ([#589](https://github.com/Paca-AI/paca/issues/589)).

### Added
- `list_tasks` accepts `reporterIds` (project member IDs) and returns the tasks reported by any of them ([#1059](https://github.com/Paca-AI/paca/issues/1059)).
- `list_tasks` takes the task filters the API already supports, so an agent can ask for overdue or upcoming work without paging through the whole project: `statusIds` and `assigneeIds` (any of several), `assigneeId: null` (unassigned), `tags` (any of them), `dueDateBefore`/`dueDateAfter` and `startDateBefore`/`startDateAfter` (inclusive, `YYYY-MM-DD`), and `storyPointsMin`/`storyPointsMax`. A date in any other form is refused before the API is called, with the form to use.
- Upload files to project Files in MCP with `start_file_upload` and `complete_file_upload`: the first returns a presigned PUT URL (one per 5 MiB part for files of 5 MiB or more), the agent PUTs the bytes itself, the second marks the file uploaded. No local path is read, so both work over the remote (HTTP) transport ([#875](https://github.com/Paca-AI/paca/issues/875)).
- Manage project Files in MCP with `create_file_folder`, `update_file` (rename and move), `trash_file`, `list_trashed_files` and `restore_file`; `trash_file` deletes files used by a task, document or annotation permanently, as the API does; other items go to the trash and can be restored. ([#875](https://github.com/Paca-AI/paca/issues/875)).
- Browse project Files in MCP with `list_files` and retrieve expiring download links with `get_file_download_url` ([#875](https://github.com/Paca-AI/paca/issues/875)).
- **`list_project_activities`** — reads a project's activity log (what changed across its tasks, docs, sprints, views, members and more), newest first, filtered by `entityTypes`, `actorIds`, `origins`, `activityTypes`, `createdAfter`, `createdBefore` and `search`, so catching up on a project no longer takes a call per task and document. `list_tasks` now shows when each task was created and last updated ([#815](https://github.com/Paca-AI/paca/issues/815)).
- **Images in documents** — `push` and `push_docs` upload the local images a Markdown file shows on a line of their own (`![P1](png/P1.png)`, a path relative to the file) to the document and put their `docfile://` URIs in it; the file itself is never rewritten. `.paca/push.json` records each image's sha256 and file id, so the same bytes are not uploaded twice and a second push of an unchanged file prints `unchanged`. A new document is written, gets its images, and is written again with them (`If-Match`). A missing or empty image, or one outside the allowed folders, stops the push before anything is sent, with its line; `--dry-run` lists what would be uploaded; images the file no longer shows are kept unless `--prune-images` (`pruneImages`) is passed. A file in a `pull` mirror can show a new local image too. `pull --images` (`pull_docs` with `images: true`) downloads the images of the documents it writes to `.paca-assets/<document id>/` next to each file and names them by that path; the default output is unchanged. New tools: `upload_doc_file` (by `docId` or `path`, returns the URI and a Markdown line, `insertMarkdown` appends it), `read_doc_file` (an image up to 5 MB as image content) and `delete_doc_file`. See "Images in documents" in the README.
- **Calendar view type** — `create_view` and `update_view` take `viewType: "calendar"`, a view that lays tasks out on a month, week or day grid by their start and due dates ([#765](https://github.com/Paca-AI/paca/issues/765)).
- **Notes of note views** — `create_view` and `update_view` take `viewType: "note"`, a view of documents (notes) instead of tasks. A note view holds one document. `list_docs` and `write_doc` take a `viewId` to show it (with its `docId`) and to update it, or create it when the view has none; `delete_doc` takes a `docId` as well as a path, since notes are not in the docs tree and have no path. `read_doc` and `edit_doc` already read and edit a note by `docId` ([#772](https://github.com/Paca-AI/paca/issues/772)).
- **`pull_docs` and `push_docs` tools** — run `pull` and `push` from the MCP server, so an agent asked to "pull docs" mirrors the project's documents to Markdown files (default `.paca/docs`) instead of reading them one by one with `read_doc`. It takes `projectId`, `dir` and `force`; `push_docs` takes `file`, `path`, `note`, `task`, `lock`, `force` and `dryRun`. A conflict is reported without being a tool error. Files and mirror folders are confined to the server's working directory, the system temp folder and `PACA_MCP_FILE_ROOTS`, and a pulled mirror folder gets its own `.gitignore`.
- **Edit pulled documents as files** — `push` on a file in a `pull` mirror edits the document it came from: only the blocks the edit reaches are rewritten, the rest are sent exactly as stored (formatting Markdown cannot show included), with `If-Match` against the pulled version. An edit that would move formatted content is refused with its line. Editor habits (CRLF, a byte order mark, trailing spaces outside code, blank-line runs, `-` bullets, blank lines between list items, a nested item indented with a tab or four spaces, numbered items all written `1.`, table padding) are not edits, and the file is rewritten to Paca's Markdown after the push. `pull` merges a file edited here with changes made in Paca (`git merge-file --diff3`, journalled so an interrupted pull is finished, never merged twice), writing conflict markers that `push` refuses until they are resolved, fenced code included. See "Editing documents as files" in the README ([#747](https://github.com/Paca-AI/paca/issues/747)).
- **`pull` and `push` commands** — `npx @paca-ai/paca-mcp pull` mirrors a project's documents to Markdown files and later moves only what changed (one request when nothing did); `npx @paca-ai/paca-mcp push <file>` writes a repository file to a document by path as a managed copy, with `If-Match` against the last push, a diff of what changed in Paca on conflict, and optional locking. See "Command line" in the README ([#747](https://github.com/Paca-AI/paca/issues/747)).
- **Partial document reads, `grep_docs` and `edit_doc`** ([#747](https://github.com/Paca-AI/paca/issues/747)) — `read_doc` takes `outline` (headings with line numbers), `section` (one heading's part) or `lines` (`"40-80"`), numbers the lines it returns and shows the document's ETag. `grep_docs` finds lines across documents, literal or regex, with context, and prints `Folder/Title:12: text`; line numbers are lines of the Markdown `read_doc` returns. `edit_doc` replaces an exact string: only the blocks the text touches are rewritten, every other block is sent back exactly as stored, with `If-Match` and one automatic retry when someone else wrote in between; a locked managed copy is refused with the repository file to edit instead.
- **`search_docs` and `search_tasks`** — keyword search across document titles + body text and task titles/`#number`/descriptions, returning compact results with excerpts so agents can find context without walking `list_docs` / paging `list_tasks`. Backed by a new `GET /projects/{id}/docs/search` endpoint and a `search_content=true` option on the task list endpoint. Matching is literal and case-insensitive (not fuzzy/semantic) and is per text run, so a phrase split across differently-formatted runs may not match.

### Changed
- **Gantt view type** — `create_view` and `update_view` take `viewType: "gantt"` for the timeline layout, which was called `roadmap` before ([#748](https://github.com/Paca-AI/paca/issues/748)). The API still accepts `roadmap` for one release and stores it as `gantt`.
- **Paged list tools** — list tools no longer read a whole list on the agent's behalf. Each returns one page and, when more remain, ends with a line telling the agent which `cursor` to pass to the same tool for the next page (`cursor` / `pageSize` are accepted by `list_projects`, `list_sprints`, `list_project_members`, `list_project_roles`, `list_task_links`, `list_task_attachments`, `list_task_activities`, `list_doc_activities`, `list_docs` and `get_automation`). `list_docs` now lists one folder (folders first, then documents) instead of rendering the whole tree; paths in `read_doc` / `write_doc` / `delete_doc` / `move_doc` are resolved one component at a time by exact name, `search_docs` locates each hit through its folder chain, and `get_task` loads the first 20 of each related list and says how to continue. Activity lists are returned newest first.
- **IAM-style roles** — the project role and member tools follow the new roles API. `create_project_role` / `update_project_role` take a `policy` document (Allow/Deny statements with `domain:verb` actions and path-style resources) instead of a `permissions` list; `add_project_member` and `update_project_member_role` take `roleIds` (a member can hold several roles, and updating replaces the set); `get_my_project_permissions` returns the caller's IAM actions.

### Removed
- **Permission-based tool filtering** — the server no longer fetches the caller's permissions at startup or hides tools it predicts would fail. Every tool is listed unconditionally; the Paca API enforces permissions on each call and a disallowed call now surfaces as a normal "Permission denied: ..." tool error instead of the tool being missing from the list. This also fixes an unpinned caller (no `PACA_PROJECT_ID`) seeing few or no tools when their permission fetch returned little or nothing.

### Planned
- Batch operations for bulk task updates
- Pagination and filtering options for list tools
- Search functionality across projects and tasks
- Unit and integration test coverage

---

## [0.3.1] — 2026-06-05

Full changelog: [github.com/Paca-AI/paca/releases/tag/v0.3.1](https://github.com/Paca-AI/paca/releases/tag/v0.3.1)

No MCP-specific changes. Released in sync with the main repository.

---

## [0.3.0] — 2026-06-04

Full changelog: [github.com/Paca-AI/paca/releases/tag/v0.3.0](https://github.com/Paca-AI/paca/releases/tag/v0.3.0)

No MCP-specific changes. Released in sync with the main repository (AI agent integration).

---

## [0.2.0] — 2026-05-22

Full changelog: [github.com/Paca-AI/paca/releases/tag/v0.2.0](https://github.com/Paca-AI/paca/releases/tag/v0.2.0)

### Added
- **Permission-based tool filtering** — tools are filtered at startup based on the authenticated user's or agent's permissions. Unauthorized tools are hidden rather than returning errors.
- **Agent mode** — set `PACA_AGENT_ID` + `PACA_PROJECT_ID` to impersonate a project agent using the server's global `AGENT_API_KEY`.
- **User single-project mode** — set `PACA_PROJECT_ID` without `PACA_AGENT_ID` to scope all tools to a single project.
- **Project members** (5 tools): `list_project_members`, `add_project_member`, `get_my_project_permissions`, `update_project_member_role`, `remove_project_member`.
- **Project roles** (4 tools): `list_project_roles`, `create_project_role`, `update_project_role`, `delete_project_role`.
- **Task types** (5 tools): `list_task_types`, `create_task_type`, `update_task_type`, `delete_task_type`, `set_default_task_type`.
- **Task statuses** (4 tools): `list_task_statuses`, `create_task_status`, `update_task_status`, `delete_task_status`.
- **Views** (9 tools): `list_views`, `create_view`, `reorder_views`, `get_view`, `update_view`, `delete_view`, `list_task_positions`, `bulk_move_tasks`, `move_task`.
- **Custom fields** (5 tools): `list_custom_fields`, `create_custom_field`, `get_custom_field`, `update_custom_field`, `delete_custom_field`.
- **Attachments** (3 tools): `list_task_attachments`, `get_attachment_download_url`, `delete_task_attachment`.
- **Document folders** (4 tools): `list_doc_folders`, `create_doc_folder`, `update_doc_folder`, `delete_doc_folder`.
- **Document snapshots** (2 tools): `list_doc_snapshots`, `get_doc_snapshot`.
- **GitHub integration** (7 tools): `get_github_integration`, `set_github_token`, `delete_github_token`, `list_github_repositories`, `list_linked_github_repos`, `link_github_repository`, `unlink_github_repository`.
- **Task GitHub** (5 tools): `list_task_prs`, `link_pr_to_task`, `unlink_pr_from_task`, `create_branch_for_task`, `list_task_branches`.
- **Task activities** (4 tools): `list_task_activities`, `add_task_comment`, `update_task_comment`, `delete_task_comment`.
- **Plugin tools** — plugins that declare an `mcp.remoteEntryUrl` in their manifest are loaded dynamically at startup. Their tools appear alongside core tools with no distinction from the client's perspective.

### Changed
- Total tool count: **23 → 81 tools** across **16 categories**.
- Task detail enriched with additional fields (story points, parent task, tags, custom fields).

---

## [0.1.1] — 2026-04-28

Full changelog: [github.com/Paca-AI/paca/releases/tag/v0.1.1](https://github.com/Paca-AI/paca/releases/tag/v0.1.1)

### Fixed
- Project tool descriptions clarified to specify that `projectId` parameters expect a UUID, not a project name.

---

## [0.1.0] — 2026-04-28

Full changelog: [github.com/Paca-AI/paca/releases/tag/v0.1.0](https://github.com/Paca-AI/paca/releases/tag/v0.1.0)

### Added
- Initial release of `@paca-ai/paca-mcp`.
- API key authentication via `X-API-Key` header (`PACA_API_KEY` environment variable).
- **Project management** (5 tools): `list_projects`, `get_project`, `create_project`, `update_project`, `delete_project`.
- **Task management** (6 tools): `list_tasks`, `get_task`, `get_task_by_number`, `create_task`, `update_task`, `delete_task`.
- **Sprint management** (6 tools): `list_sprints`, `get_sprint`, `create_sprint`, `update_sprint`, `delete_sprint`, `complete_sprint`.
- **Document management** (5 tools): `list_documents`, `get_document`, `create_document`, `update_document`, `delete_document`.
- Automatic BlockNote ↔ Markdown conversion for task descriptions and document content.
- Modular architecture: `types`, `api`, `tools`, `utils`, `server`, `index` layers.
