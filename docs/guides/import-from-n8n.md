# Import a workflow from n8n

Paca can turn one exported n8n workflow into an automation. Nothing in the file is run, no address in it is contacted, and credentials are not imported.

You need `workflows:write` in the project.

## Run the import

1. In n8n, open the workflow and choose **Download** from its menu.
2. In Paca, open the project's **Automation** page and choose **Import from n8n**.
3. Choose the file. The preview lists each n8n node with the Paca node it becomes, the connections, warnings and the secrets you will have to enter again. Nothing is saved yet.
4. Choose **Import**. The automation is created **inactive**.
5. Open it, enter the secrets, choose a target task if the steps need one, and activate it.

If an automation with the same name exists, enter another name. An import never changes an existing automation.

A workflow is imported completely or not at all. If a part of it is not supported, the preview names the node and the reason, and you can change it in n8n and export it again.

## What comes across

| n8n node | Paca node | Supported |
|---|---|---|
| Schedule Trigger | Cron schedule | One schedule: minutes, hours and months that divide the hour, day or year evenly, every day, every week, or a cron expression without seconds |
| Webhook | Webhook | `POST`, answering immediately. Callers need the new URL and token; the request body is not read |
| If | Condition | See below |
| Switch (version 3) | Condition | Rules, with or without an extra fallback output. Not "send data to all matching outputs" |
| HTTP Request (version 3 and 4) | Call API | `GET`, `POST`, `PUT`, `PATCH` and `DELETE` with a fixed URL, query, headers and a JSON, form or raw body |
| Wait | Wait | A time interval of whole minutes |
| Edit Fields (Set, version 3) | Update task | Fixed values for `title`, `importance`, `story_points`, `tags`, `start_date` and `due_date` |

Anything else is reported: other nodes, other options of these nodes, disabled nodes, retries, and expressions, except the ones described next. Sticky notes, pinned data and most workflow settings are left out with a warning.

### Conditions

An n8n condition reads the data passed from node to node. A Paca condition reads the task the automation runs for. A condition is imported when its left side is a single field, such as `{{ $json.title }}` or `{{ $json.body.title }}`, with the name of one of the six task fields above, and its right side is a fixed value. It then checks **the field of the task in Paca**.

After an HTTP Request or Edit Fields node, `$json` is the output of that node, so a condition there is not supported.

### Time zone

The schedule runs in the time zone set in the workflow's settings. If the workflow sets none, it runs in the time zone of the Paca server, and the preview says so.

### Secrets

Credentials are not part of an n8n export, but a token can be typed into a header, an address or a body. Paca leaves out values whose name or form looks like a credential and lists where they were. A secret in the path of an address is replaced by `REMOVED`.

## API

`POST /api/v1/projects/{projectId}/config-bundles/n8n/preview` and `.../n8n/apply` take the same body:

```json
{ "workflow": "<the exported file, as text>", "name": "Optional new name" }
```

The preview returns `can_apply`, `nodes`, `edges`, `warnings`, `unsupported` (each with `node`, `type` and `message`), `secrets_required` and `name_conflict`. Apply checks everything again, and answers `400` without writing anything if the preview would not allow it.
