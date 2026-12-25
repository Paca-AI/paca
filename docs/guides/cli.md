# Command Line

`paca` is the command line of Paca. Use it to list, create and change tasks from a terminal, a script or a CI job. It works with any Paca server you have an API key for, and it can do only what the owner of the key may do.

- [Install](#install)
- [Sign in](#sign-in)
- [Choose a project](#choose-a-project)
- [Everyday commands](#everyday-commands)
- [Output and scripting](#output-and-scripting)
- [CI](#ci)
- [Any other request: `paca api`](#any-other-request-paca-api)
- [Private certificate authority](#private-certificate-authority)
- [Where the key is stored](#where-the-key-is-stored)
- [The MCP server](#the-mcp-server)
- [Troubleshooting](#troubleshooting)

## Install

You need Node.js 20.19 or later in the 20 series, 22.13 or later in the 22 series, or 24 or later.

```bash
npm install -g @paca-ai/paca-mcp
paca --help
```

The command line and the [MCP server](mcp-server-setup.md) are one package, which is why it is called `paca-mcp`. Version 0.24.0 and earlier have only the MCP server, `pull` and `push`.

To run a command without installing anything, put `npx -y @paca-ai/paca-mcp` in place of `paca`:

```bash
npx -y @paca-ai/paca-mcp task list -p WEB
```

`paca --help` lists the commands. `paca <command> --help`, such as `paca task list --help`, lists the options of one.

## Sign in

```bash
paca auth login --url https://paca.example.com
```

The command shows the address of the page where you create an API key (`/account/api-keys` on your server). Create one and paste it. The key is not shown while you paste it. `paca` checks the key before it saves it.

To pass the key from a file or a password manager, send it on stdin:

```bash
paca auth login --url https://paca.example.com --with-token < key.txt
```

There is no option that takes the key itself, because it would end up in your shell history.

```bash
paca auth status    # the server, the account and the default project in use
paca auth logout    # remove the saved key from this computer
```

`auth logout` does not revoke the key. Do that on the API keys page.

### Several servers

Sign in to each server once. The last one you signed in to is the current one.

```bash
paca auth login --url https://paca.example.com
paca auth login --url https://paca-test.example.com
paca auth switch https://paca.example.com
```

`--url` picks another server for one command:

```bash
paca task list -p WEB --url https://paca-test.example.com
```

## Choose a project

```bash
paca project list
paca project use WEB
```

`project use` saves the default project for the current server. The examples below rely on it. To work in another project, add `-p`:

```bash
paca task list -p API
```

You can name a project by its task prefix, its name or its ID. `-p` wins over the `PACA_PROJECT_ID` environment variable, which wins over the saved default.

## Everyday commands

### Find tasks

```bash
paca task list
paca task list --assignee @me
paca task list --status "In progress" --status Todo
paca task list --type Bug --tag api --due-before 2026-01-31
paca task list --search login --state all
paca task list --assignee none --sprint "Sprint 1"
```

- `task list` shows open tasks: all except those with a status in the "done" category. `--state closed` shows the others, and `--state all` shows both.
- `--status` looks at open and closed tasks, so it cannot be combined with `--state`.
- Repeat `--status`, `--assignee`, `--reporter`, `--type` or `--tag` to match any of several values.
- `@me` is you.
- A list stops at 30 entries and says so. Use `--limit 100` or `--all` for more.

Statuses, types, sprints and members can be given by name or ID. Upper and lower case do not matter. These commands show what the project has:

```bash
paca status list
paca type list
paca sprint list
paca member list
```

### Read a task

```bash
paca task view WEB-1
paca task view WEB-1 --comments
paca task view WEB-1 --web    # open it in the browser
```

A key like `WEB-1` works from any project. If you add `-p`, the task must be in that project. A number such as `1` needs the project: `-p` or the default.

### Create a task

```bash
paca task create -t "Fix the login"
paca task create -t "Fix the login" --type Bug --assignee @me --tag api --due 2026-01-31
paca task create -t "Release notes" --body-file notes.md --parent WEB-1
```

Descriptions are Markdown. `--body` takes the text, `--body-file` takes a file, and `--body-file -` reads stdin. The command prints the address of the new task.

### Change a task

```bash
paca task update WEB-1 --status Done --add-tag released
paca task update WEB-1 --add-assignee @me --points 3
paca task update WEB-1 --due none --sprint none
paca task update WEB-1 --body ""
```

- `none` clears `--start`, `--due`, `--sprint`, `--parent` and `--points`. An empty `--body` clears the description.
- `--body` replaces the whole description. If it has mentions, images or other embeds, which Markdown would lose, the command refuses. Edit such a description in the browser, or add `--force` to replace it anyway.
- Assigning a task to an AI agent may start it working. The command tells you when that is the case.

### Comment on a task

```bash
paca task comment WEB-1 --body "Deployed to staging"
git log -1 --format=%B | paca task comment WEB-1 --body-file -
```

`@username` in a comment mentions that member.

### Documents

`paca pull` copies a project's documents to Markdown files, and `paca push` writes a file back. They use the same sign-in and default project. See [`pull` and `push`](../../apps/mcp/README.md#command-line-pull-and-push).

## Output and scripting

Data goes to stdout. Messages, such as `Created WEB-1.`, go to stderr. In a terminal a list is a table. In a pipe it has one line for each entry, with tabs between the columns and no header:

```bash
paca task list --all | cut -f1
```

`--json` prints what the API returns, and adds `key`, `url`, `status_name` and `type_name` to a task. `task view --json` also adds `description_markdown`. A list is always an array. These examples use [jq](https://jqlang.org):

```bash
# Key and title of every open task
paca task list --all --json | jq -r '.[] | [.key, .title] | @tsv'

# Story points left
paca task list --all --json | jq 'map(.story_points // 0) | add'

# Create a task and keep its key
key=$(paca task create -t "Nightly build failed" --tag ci --json | jq -r .key)

# Close every open task with a tag
paca task list --all --tag ci | cut -f1 | while read -r key; do
  paca task update "$key" --status Done
done
```

Use `--json` when you need more than the first column. It names every field, and a new column in the table does not break your script.

### Exit codes

| Code | Meaning |
|---|---|
| 0 | Done. An empty list is not an error. |
| 1 | Error: a wrong option, a task that does not exist, or something you may not do. |
| 2 | Conflict: someone else kept changing the same thing. Nothing was saved, so run the command again. |
| 3 | The server could not be reached, did not answer in time, or the connection was lost. |
| 4 | Not signed in, or the server refused the key. |

`paca` never asks a question when its input is not a terminal. It fails with a message instead.

## CI

Set these environment variables. No sign-in is needed.

| Variable | Value |
|---|---|
| `PACA_API_URL` | Address of the server, such as `https://paca.example.com` |
| `PACA_API_KEY` | API key, from the secret store of your CI system |
| `PACA_PROJECT_ID` | Optional default project: its prefix, name or ID. |

Always set the URL and the key together. The key from the environment is sent only to `PACA_API_URL`, and a saved key only to the server it was saved for. While the variables are set, they are used instead of a saved sign-in.

Use a service account rather than the key of a person:

1. Create it under **Administration → Service Accounts**, and create an API key for it there.
2. Add it to the project as a member, with a role that allows only what the job does.

`@me` does not work with such a key. Name a member instead. See [Service accounts](../api/service-accounts.md).

A GitHub Actions step that reports a failed build:

```yaml
- name: Report the failure
  if: failure()
  env:
    PACA_API_URL: https://paca.example.com
    PACA_API_KEY: ${{ secrets.PACA_API_KEY }}
    PACA_PROJECT_ID: WEB
  run: npx -y @paca-ai/paca-mcp task create -t "Build $GITHUB_RUN_NUMBER failed" --tag ci
```

## Any other request: `paca api`

`paca api` sends one request to the [HTTP API](../api/http-design.md) with your sign-in and prints the answer. Use it for what has no command of its own. `/projects` is short for `/api/v1/projects`.

```bash
paca api /projects

project=$(paca project view --json | jq -r .id)
paca api "/projects/$project/tasks" -X GET -f search=login
paca api "/projects/$project/sprints" -f name="Sprint 1"

task=$(paca task view WEB-1 --json | jq -r .id)
echo '{"story_points": 5}' | paca api "/projects/$project/tasks/$task" -X PATCH --input -
paca api "/projects/$project/tasks/$task" -X DELETE
```

- `-f key=value` adds a field to the JSON body, or to the query with `-X GET`. The value is always a string. For numbers, lists and other types, send JSON with `--input <file>`, or `--input -` for stdin.
- The method is GET, or POST when you pass `-f` or `--input`. `-X` sets another one.
- The answer is not changed: the data is under `.data`. If the request fails, the answer is still printed and the exit code is not 0.
- `DELETE` does not ask for confirmation.

## Private certificate authority

If your server's certificate comes from a private certificate authority, Node.js does not trust it. Point Node.js to the CA certificate, a PEM file:

```bash
export NODE_EXTRA_CA_CERTS=/path/to/ca.pem
paca auth login --url https://paca.example.com
```

Set the variable for every `paca` command, for example in your shell profile. Do not turn off certificate checks with `NODE_TLS_REJECT_UNAUTHORIZED=0`: anyone on the network could then read your key.

## Where the key is stored

| System | File |
|---|---|
| Linux, macOS | `~/.config/paca/config.json`, or `$XDG_CONFIG_HOME/paca/config.json` if that is set |
| Windows | `%APPDATA%\paca\config.json` |

The file holds your keys as plain text, along with the default projects. Do not commit or share it.

On Linux and macOS only your user can read the file (mode 0600). On Windows, `paca` sets no such protection: the file has the permissions of the folder it is in. Every program that runs as you can read it on any system. On a shared computer, use environment variables, or run `paca auth logout` when you are done.

## The MCP server

The command line is for people and scripts. The [MCP server](mcp-server-setup.md) in the same package gives AI agents tools for the same API.

- `paca mcp` starts the MCP server.
- `paca` without a command prints its help in a terminal. When a program starts it, as MCP clients do, it is the MCP server. Existing MCP configurations keep working.
- The MCP server that `paca` starts takes its key only from `PACA_API_KEY`. It never uses the key saved by `paca auth login`.

## Troubleshooting

**`PACA_API_KEY environment variable is required`**
You started the MCP server. Either you ran `paca` without a command in a script, or your version is 0.24.0 or earlier. Update with `npm install -g @paca-ai/paca-mcp@latest`.

**`You are not signed in`** (exit code 4)
Run `paca auth login`. If the message names an unexpected server, `PACA_API_URL` is set: `paca auth status` and `echo $PACA_API_URL` show what is in use.

**`PACA_API_KEY is set without PACA_API_URL`**
Set both, or `unset PACA_API_KEY` to use your saved sign-in.

**`Paca refused the API key`** (exit code 4)
The key is wrong, expired or revoked. Create a new one and sign in again.

**`WEB-1 not found, or you have no access to it`**
The server does not say which, so that nobody can probe for tasks. Check the key, and check with `paca auth status` that you use the right account and server.

**`There is no project "WEB"`**
The message lists the projects you can see. If yours is missing, ask for access to it. A new service account sees no project until it is added to one.

**`is not encrypted`**
`auth login` refuses a remote `http://` address, because others could read the key on the way. Use the `https://` address. Pass `--insecure-http` only on a network you trust.

**`redirects to`**
`paca` does not follow redirects, so that your key is not sent to another server. Sign in with the address in the message.

**`does not look like a Paca API`**
The address leads to something else, such as a proxy's sign-in page. Use the address you open Paca with in the browser.

**`cannot reach the Paca server`** (exit code 3)
Check the address and your network. If the message mentions a certificate, see [Private certificate authority](#private-certificate-authority).
