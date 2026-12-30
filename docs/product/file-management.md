# File management (Drive-style)

Status: implemented — migration `000093`, the API, IAM, the trash purge worker and the web UI (Files pages, preview, task and description integrations). Documentation is part of this tree since `000096`; see [unified-documentation-files.md](unified-documentation-files.md).

## Goals

- Upload, download and manage files and folders, in a **project scope** and a **general (workspace) scope**.
- Preview docx, xlsx, pptx, pdf, images, text/code and media in the browser.
- Every project has default folders (Task attachments, Document files, Annotation screenshots) that users cannot delete, rename or move, so every uploaded file can be found and managed.
- A global **Files** page lists everything the user may read. Each project the user can reach is shown as a top-level folder, next to the workspace's own general files.

## Building blocks

- The `files` table and the S3 `storage.Client` (presigned PUT/GET, multipart from 5 MiB) hold every upload: user uploads, task attachments, doc images and annotation screenshots.
- A task's attachments are the files of its folder (`Task attachments/<KEY-n>`). Storage key is `tasks/<taskId>/<fileId>/<name>`.
- **Upload size limit: 5 GiB per file** (`attachmentdom.MaxUploadSize`), the same for the file manager, task attachments, document files and annotation screenshots. A larger declared `file_size` is refused at initiation with `413 FILE_TOO_LARGE`, before a row or a multipart upload is created. Uploads are split into 5 MiB parts, so the limit also bounds how many part URLs one request can ask for (1,024); the storage client additionally refuses anything over S3's 10,000 parts. Avatars and logos are limited to 5 MiB.
- Doc folders (`doc_folders`) are a separate, docs-only tree and are left alone.
- IAM is resource-based: gates in the router (`require.Project(action)`, `require.Global(action)`), actions in `iam/actions.go`, roots in `PlatformRootFor`, default roles in `bootstrap/defaultroles/policies`.

## Data model (migration `000093_file_management.sql`)

**Every uploaded file is a manageable file.** The `files` table already holds all of them (user uploads, task attachments, doc images, annotation screenshots), so it gains the manager columns instead of a parallel node table. Only folders are new.

```sql
CREATE TABLE file_folders (
    id UUID PRIMARY KEY, project_id UUID REFERENCES projects ON DELETE CASCADE, -- NULL = general scope
    parent_id UUID REFERENCES file_folders ON DELETE CASCADE,                   -- NULL = scope root
    name TEXT NOT NULL, system_key TEXT,  -- task_attachments | task | docs | annotations
    task_id UUID REFERENCES tasks ON DELETE SET NULL,  -- the task a `task` folder belongs to (000114)
    created_by, created_at, updated_at, deleted_at, deleted_by);

ALTER TABLE files ADD COLUMN project_id UUID REFERENCES projects ON DELETE CASCADE,
                  ADD COLUMN folder_id  UUID REFERENCES file_folders ON DELETE CASCADE,
                  ADD COLUMN source TEXT NOT NULL DEFAULT 'other',  -- upload | task_attachment | doc | annotation | other
                  ADD COLUMN attachment_id UUID,  -- id of an attachment from before 000115
                  ADD COLUMN deleted_at TIMESTAMPTZ, ADD COLUMN deleted_by UUID;
```

- A **view `file_items`** unions folders and uploaded files into one node shape (`id, kind, project_id, parent_id, name, ...`), so listing, search, sort and paging are a single query. Writes go to the right table.
- A file is **visible in the manager** when it is uploaded and either `source = 'upload'` or it has a `folder_id`. Pending uploads and unclassified rows stay hidden.
- Names are **not unique** within a folder (Drive allows duplicates), which also suits doc images that are all called `image.png`.
- **Default folders** per project, created by a trigger on `projects` (and backfilled): `Task attachments` (with one subfolder per task, `PACA-12`), `Document files`, `Annotation screenshots`. They carry a `system_key` and are locked (no rename, move or delete). Nothing can be created or moved into them, except into a task's folder.
- A `BEFORE INSERT` trigger on `files` classifies a new row from its storage-key prefix (`tasks/`, `docs/`, `annotations/`, `files/`) and, for tasks and docs, resolves the project and default folder, so the existing upload services keep working unchanged. Annotation screenshots get their default folder when attached to an annotation (trigger on `page_annotations`). Existing rows are backfilled.
- **Task attachments are the files of the task's folder**, subfolders included (migration `000114`). `file_folders.task_id` ties the folder to its task, so there is one per task and a change of the project's task ID prefix renames it. The attachment endpoints read the folder: an upload appears on the task once complete, and a file restored from the trash is back on its task.
- **There is no attachment table** (dropped in migration `000115`). An attachment's id is its file id. One from before that migration keeps the id it had, in `files.attachment_id`, because saved links (`attachment://{projectId}/{taskId}/{attachmentId}`) use it.
- **A task's files can be sorted into folders inside its folder.** There, folders can be created, renamed, moved and deleted, and files uploaded, renamed, moved and deleted, in Files or on the task (below). `Task attachments` and the task's folder itself stay locked, and the folder of a deleted task takes nothing new (`409 FILE_NODE_LOCKED`).
- **What is in a task's folder stays in that task.** Attachments are only what was uploaded to the task, so a move goes between the task's own folders: not in from the project's files, not out, not to another task (`409 FILE_NODE_LOCKED`). To use a project file in a task, link it in the description or a comment.
- **Deleting a folder inside a task's folder that still has files is refused** (`409 FILE_FOLDER_NOT_EMPTY`), subfolders included, unless the request says `force=true`. It is then trashed with everything in it. The check is part of the delete's transaction, and moves, new folders, restores and deletes in one project wait for each other, so a file that arrives meanwhile is never caught in a folder that goes. Folders outside the tasks go to the trash with their files without `force`, as before.
- **Uploading on the task into a subfolder**: `POST .../tasks/{taskId}/attachments/initiate-upload` takes an optional `folder_id`, a folder inside that task's folder (the task's folder itself when absent). It needs `tasks:write` on the task only, so any other folder, of another task too, answers `404 FILE_NODE_NOT_FOUND`; so does completing the upload when the folder was deleted meanwhile. Each attachment in the task's list says where it is: `folder_id`, and `folder_path` with the `id` and `name` of every folder from the task's folder (left out) down to it.
- **Folders on the task.** The task's own routes need `tasks:*` on the task and no `files:*`, so whoever may work on a task can sort its attachments:
  - `GET .../tasks/{taskId}/attachments/folders` answers `{root_id, folders: [{id, parent_id, name, file_count}]}`: every folder below the task's folder as a flat list, by name. `parent_id` of a top one is `root_id`, and `file_count` counts the files directly in the folder. `root_id` is null while the task has no folder yet, which is until something is attached or a folder is made.
  - `POST` on the same path with `{name, parent_id?}` makes a folder (`201`, one entry of that list), in the task's folder when there is no `parent_id`. The rules for names are those of Files, and open Files pages follow it like a folder made there.
  - `GET .../tasks/{taskId}/attachments?folder_id=` lists only the files directly in that folder, and `total_count` counts those.
  - A `parent_id` or `folder_id` outside the task's folder answers `404 FILE_NODE_NOT_FOUND`.
- An annotation's screenshot in a folder that is trashed is not trashed with it: it goes back to `Annotation screenshots`, for the reason below. Restoring the folder does not bring it back to the task.
- Making a task from an annotation moves the annotation's screenshot into the task's folder. The annotation finds its screenshot by file id, so it keeps it. A screenshot that is on a task already stays there, so a second task made from an annotation with the same screenshot does not get it.
- Deleting an attachment from its task trashes the file. A screenshot goes back to `Annotation screenshots` instead, because its annotation still uses it.
- Whatever way a file joins or leaves a task, the task's activity log gets a `task.attachment.added` or `task.attachment.removed` entry with the person who did it: an upload or delete on the task; an upload, delete or restore in the Files area, one entry for each file when it is a folder; and a screenshot that comes along when a task is made from an annotation. A move between the task's folders records nothing.
- **Locked files**: files inside the other default folders can be previewed, downloaded and starred but not renamed or moved.
- **Deleting files that something else uses.** A document file or an annotation screenshot is referenced by its owner (the document content, `page_annotations.screenshot_file_id`). Deleting one from the manager deletes it **for good**, and the web UI asks for confirmation first, naming what it is used by. It is not trashed: a trash entry would only postpone, silently, the moment the owner loses the file (when the 30-day retention ends). A screenshot lets go of its annotation through the foreign key on `files`. Plain uploads and task attachments go to the trash as usual; the task loses an attachment at once and has it back when it is restored.
- **Trash** is `deleted_at` on the folder and every item in its subtree with one shared timestamp, so restore brings back exactly that subtree. When the folder an item was in is itself in the trash, the item goes back to its task's folder, or else to the project's root. A worker purges after 30 days and deletes the objects.
- **Stars and recents** (`file_stars`, `file_recents`) are per-user and key on the item id, which is unique across both tables, so one query serves folders and files.
- **Avatars and workspace logos are not in `files`.** Their bytes are re-encoded and stored under `avatar_key` columns, and the handshake row is deleted. They are left out; including them later means keeping a `files` row for the processed image, shown read-only in an `Avatars` folder.

## Permissions

New actions: `files:read`, `files:write` (write covers upload, create folder, rename, move, trash, restore and permanent delete; starring is per-user and needs only read). Default roles: project Viewer and Analyst get `files:read`; Editor and Admin get both; platform `ADMIN` gets both on the general scope. Platform `USER` gets neither: `files:read`/`files:write` apply to every file in a scope, so general-scope access is granted to a role deliberately. The same migration adds the actions to existing roles (seeding never rewrites the policy of a role that already exists): `ADMIN` by name, and any other role that grants `docs:read` / `docs:write` in an Allow statement **confined to projects** (every resource under `project/`) gets the matching files action in that statement. A statement that can match `file/*`, such as resource `*`, is left alone, so the general scope is never derived from a docs grant.

- **Project scope**: `require.Project(files:read|write)` on `project/{projectId}` for every `/projects/{projectId}/files/...` route. Limiting a role to one folder (a per-folder resource kind with a parent attribute, like docs) is not supported. Routes that name a node in the Documentation subtree also require `docs:read|write` on the project (`RequireFileDocsArea`).
- **A task's files**: what is in a task's folder is the task's attachments, so every route that changes something there (create, upload, rename, move, trash, restore, delete for good) also requires `tasks:write` on that task (`RequireFileTask`), as the task's own attachment routes do. A task that was deleted has no attributes left, so a role whose conditions look at the task is refused there. Reading is unchanged: `files:read` in Files, `tasks:read` on the task.
- **General scope**: `files:read|write` on the platform root `file/*` (`iam.PlatformRootFor`, mirrored in the web `PLATFORM_ROOTS`, which a test keeps in sync), for the `/files/...` routes.
- **Global listing**: `GET /files/roots` is open to any signed-in caller and returns the general folder (when the caller holds `files:read` on `file/*`) plus one entry per project where they hold `files:read`, filtered in the handler like `GET /projects`.
- A node of another scope is reported as not found by the service, so an id from one project cannot be read through another project's route.

## API

Project scope under `/projects/{projectId}/files`, general scope under `/files`; handlers are shared. Lists take `page_size` (default 100, at most 500) and `offset` and answer `{items, total_count, page_size, offset, has_more}`.

| Method | Path | Purpose |
|---|---|---|
| GET | `/nodes?parent_id=&q=&type=&sort=&order=` | List children (the scope root when no `parent_id`), or search the whole scope by name |
| GET | `/nodes/{id}`, `/nodes/{id}/path` | Metadata / breadcrumb |
| POST | `/folders` | Create a folder `{parent_id, name}` |
| PATCH | `/nodes/{id}` | Rename and/or move `{name?, move?, parent_id?}` (`move` with a null `parent_id` moves to the root) |
| DELETE | `/nodes/{id}?force=` | Trash, or delete for good for files that something else uses. `force=true` is needed for a folder inside a task's folder that still has files |
| POST | `/nodes/{id}/restore` | Restore from the trash |
| DELETE | `/nodes/{id}/permanent` | Delete a trashed item for good |
| GET | `/trash`, `/starred`, `/recent` | The trashed roots, the caller's starred items, the caller's recently opened files |
| PUT | `/nodes/{id}/star` | Star or unstar `{starred}` (per user) |
| POST | `/uploads/initiate`, `/uploads/complete` | The same presigned flow as attachments; the file appears in the folder given at initiate once complete |
| GET | `/nodes/{id}/download-url?download=true` | Presigned GET, also recorded in the caller's recents |

Global: `GET /files/roots` returns `[{kind:"general"}, {kind:"project", project_id, name}...]`.

Storage key: `files/<project-or-general>/<fileId>/<safeName>`.

The browser uploads directly to the presigned URL. For bundled RustFS, keep uploads on the [same origin as the web app](../../deploy/README.md#manual-setup). If the object store has a separate origin, configure its CORS policy to allow `PUT` with `Content-Type` from the web origin and expose the `ETag` response header for multipart uploads.

## Preview

Most types are shown by **[file-viewer](https://github.com/flyfish-dev/file-viewer)** (`@file-viewer/*`, Apache-2.0). [`preview-kind.ts`](../../apps/web/src/components/files/preview/preview-kind.ts) decides what each file gets; [`file-preview.tsx`](../../apps/web/src/components/files/file-preview.tsx) is the full-screen dialog around it.

| Types | Shown by |
|---|---|
| Office (including 97–2003), OpenDocument, PDF, OFD, images, HEIC, TIFF, PSD, fonts, Markdown, code and text, HTML, JSON, XML, CSV, archives, email, EPUB, FB2 | file-viewer |
| Video, audio | The browser's own player, so only codecs the browser supports |
| Camera RAW, JPEG 2000, DXF | Converted in the browser to a picture, then shown by file-viewer. RAW shows the camera's embedded preview; DXF does not draw text entities |
| MOBI, AZW3 | `foliate-js` parser, sanitised, in a frame that cannot run script |
| Anything else, such as DWG or 3D models | A message offering the download |

**Uploaded files are hostile input.** A preview runs in the app's origin, so nothing in a file may run script, restyle the app or make a request. `apps/e2e/tests/files/file-preview-xss.spec.ts` checks this with files built by `__fixtures__/build.mjs`. Add a case there when adding a renderer, and run it when upgrading any `@file-viewer/*` package.

**Do not add `@file-viewer/preset-all`, `preset-engineering` or `renderer-cad`.** They pull in DWG engines licensed AGPL-3.0, which Paca (Apache-2.0) does not ship.

- The presigned URL is fetched for the file being shown only (not the whole folder), through a `resolveUrl` the caller can supply. The file manager uses `download-url`; task attachments and description files use the task attachment API, so access follows the task and not `files:read`.
- The viewers are loaded with `React.lazy` only when a preview opens.
- Workers, WASM and fonts are served from our own origin, so previews work offline and under a strict CSP. `bun run assets` (part of `dev` and `build`) copies them to `public/file-viewer/`, only for the renderers we ship.
- For cross-origin previews, the object store must also allow `GET` from the web origin because the viewers `fetch` the presigned URL.
- Files over 50 MiB skip the viewer and show a download prompt.
- Office documents are rendered client-side and are approximate for complex layouts. The fallback, if that proves insufficient, is a server-side PDF conversion (Gotenberg) behind the same URL resolver; nothing else would change.
- file-viewer requires Safari 27 or later on desktop (18.4 on iOS), Chrome 113, Edge 111 or Firefox 114.

## Web UI

The UI follows Google Drive, not the docs tree. There is **no folder tree** in a sidebar; folders are opened in the main pane.

- Routes: `/files` (general files plus one folder per accessible project) and `/projects/$projectId/files`, each with `recent`, `starred` and `trash`. All render one `FilesPage` that takes a scope. The folder is in the URL (`?folder=<id>`, plus `?scope=general|<projectId>` on the global page), so back/forward, links and refresh work.
- **Files section in the app sidebar**, a peer of Interactions and Documentation, with **Files**, **Recent**, **Starred** and **Trash**: per project inside a project, global outside one. There is no separate left rail. A project can hide its Files section through the Pages setting in project settings. That only covers the project's own Files pages: the global `/files` page still lists the project's folder to anyone who may read its files.
- **New** (New folder, File upload, Folder upload) is at the top right of the page header, next to search, the type filter and the list/grid toggle.
- Main pane:
  - Breadcrumb header (`Files > Project X > Specs`); each segment is clickable and a drop target.
  - **Grid and list views**; list has sortable Name, Owner, Last modified, Size columns.
  - Double click opens a folder or the preview; single click, Ctrl/Cmd and Shift click select. Default folders show a lock.
  - Right-click and the "⋮" button open the context menu: Open or Preview, Download, Star, Rename, Move to…, Details (a side sheet), Move to trash (Delete for files that something else uses, with a confirmation).
  - Items in a task's folder are offered that task's folders only in Move to…, and cannot be moved together with other items. Move to trash asks before it deletes a task's folder that still has files; "Force delete" trashes it with them.
  - Drop files or folders from the desktop to upload into the current folder; drag items onto a folder or breadcrumb segment to move them. Upload progress is shown in the shared toast (one loading toast per batch, with Cancel).
  - Name search across the scope with a file-type filter (documents, spreadsheets, presentations, PDFs, images, video, audio, archives).
  - Full-screen preview with previous/next across the folder's files.
  - Keyboard: Ctrl+A, Delete, F2, Enter, Escape.
- Recent, Starred and Trash show up to 100 items per scope (no paging). The global versions merge one request per project the caller can read.
- Strings are in the `files` namespace in all nine locales.

## Integrations

- **Folders in a task's attachments.** The Attachments section lists the task's folders first, then the files next to them. A folder opens in place and shows its own folders and files. Whoever may edit the task can make a folder, also in another one, and upload into one with its button or by dropping files on it. Renaming, moving and deleting folders is done in Files. An open task follows folder changes made there. If the folders cannot be loaded, the section lists all of the task's files.
- **Task detail.** Clicking a task attachment, an inline image or a file block in the description opens the preview instead of downloading, with previous/next across the description's media. Files from the project's Files are stored in a block as `files://{projectId}/{fileId}` and resolved to a fresh URL when shown (`attachment://` is the existing scheme for task attachments).
- **Description editor.** The file panel of image, video, audio and file blocks is replaced by one that matches the app: **Upload**, **From files** (a compact browser of the project's Files, narrowed to the block's type; shown only with `files:read`) and **Embed link**.

## Files in Documentation folders

Documentation is a folder of the project's Files, so a file in a documentation folder is simply a file whose folder is that folder (see [unified-documentation-files.md](unified-documentation-files.md)).

- **One file, one folder.** Upload from a folder's **Add** menu in the docs sidebar (it goes straight into that folder), or **Add from project files** to move an unmanaged file in. Task attachments, document files and annotation screenshots are managed and stay where they are.
- **Delete and move** follow the Files rules: **Move to trash** sends the file to the Files trash (30 days), **Move to…** picks another documentation folder.
- **Relationships.** `GET /projects/{projectId}/files/nodes/{nodeId}/relations` returns the task the file is attached to and the documents of the docs tree that mention it (`files://{projectId}/{fileId}`) or own it. The Files details sheet shows both as links.
- **Documents.** A document is the Markdown file `<title>.md`: it downloads as Markdown, is renamed and moved through the docs API, and is trashed and restored like a file (migration `000096`).
- **Permissions.** Anything in Documentation needs `docs:read|write` as well as `files:read|write`.

## Not included

- Avatars and workspace logos (see above).
- Per-folder permissions.
- Rubber-band selection, retry of a failed upload, and paging of Recent, Starred and Trash.
- Choosing from Files in editors other than the task description.
