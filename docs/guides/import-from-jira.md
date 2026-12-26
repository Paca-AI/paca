# Import a project from Jira

Paca can read a Jira Cloud project into a new Paca project: its issues with their comments, attachments, sprints, custom fields and links. Nothing changes in Jira.

Jira Server and Data Center are not supported, and neither is importing into a project that already exists.

## What you need

- **Permission in Paca** to create and import projects (`projects:create` and `projects:import`). Without both, **Import from Jira** is not shown. See [Roles and policies](roles-and-policies.md).
- **An Atlassian account that can see the whole project.** Paca imports what this account can see: issues hidden from it are not imported, and nothing tells Paca they exist.
- **An API token** of that account, from [Atlassian's account settings](https://id.atlassian.com/manage-profile/security/api-tokens).
- **`ENCRYPTION_KEY`** set on the server. The token is kept encrypted while the import runs and deleted when it finishes.

For people to be matched by themselves, their Paca account should have the same email address as their Atlassian account.

## Run the import

1. On the home page, choose **Import from Jira**.
2. **Connect.** Enter your site (`your-site.atlassian.net`), the account's email address, the API token and the project key: `OPS` for issues like `OPS-12`.
3. **Project.** Check the issue types and statuses, and choose the new project's name and prefix. Imported tasks keep their Jira numbers. Wait for the import to finish before you add tasks of your own: an issue whose number a task already has gets a new one, and the report names it.
4. **People.** Choose who each Jira person is in Paca. People with the same email address are already matched. Everyone you match joins the project as an Editor.
5. Choose **Start import**. It runs in the background, so you can leave the page and come back to its address.

If the import stops, for example because Jira could not be reached, choose **Retry**. It continues where it stopped and imports nothing twice.

## What comes across

| Jira | Paca |
|---|---|
| Issue number, summary, description | Task number, title, description |
| Issue type, status | The type or status with the same name, created if there is none |
| Priority | Importance |
| Assignee, reporter | The matched person, or no one |
| Labels | Tags |
| Story points | Story points, rounded to a whole number |
| Start date, due date | Start date, due date |
| Sprint | The current sprint. Earlier sprints of the issue are not kept |
| Parent, issue links | Parent, task links. Link types Paca does not have become "relates to" |
| Comments | Comments, with their author and time |
| Attachments | Attachments, up to 5 GB each |
| Components, fix versions, affects versions, resolution, environment | Custom fields |
| Custom fields | Custom fields (see below) |

### Custom fields

A custom field is created only if an issue in the project has a value for it.

| Jira field | Paca field |
|---|---|
| Short text | Text |
| Paragraph | Long text, with formatting written as Markdown |
| URL | URL |
| Number | Number |
| Date, date and time | Date, without the time |
| Select list, radio buttons | Select |
| Cascading select | Select, as `Parent / Child` |
| Multi-select, checkboxes, labels | Multi-select |
| One person, group or project | Text, with the name |
| Several people or groups | Multi-select, with the names |
| Version, team | Select. Several versions become a multi-select |

Other kinds, such as service desk SLAs and fields added by Marketplace apps in their own format, are left out and counted in the report.

## What stays in Jira

These are counted in the report, so you can see whether they matter to you:

- comments restricted to a role or group, and internal service desk notes
- estimates and logged work, watchers and votes
- links to issues in other projects, and parents in other projects
- attachments over 5 GB, or that Jira would not provide
- issues deleted while the import runs, or that Jira could not send

These are never imported, and the report does not count them:

- change history
- web links, and linked branches, commits and pull requests
- boards, filters, dashboards, workflows and automation rules
- release dates and descriptions of versions, and leads of components
- Confluence pages

> **Restricted issues become visible.** Paca has no security levels for single tasks. An issue that only some people could see in Jira is visible to everyone in the new project. The report lists these first. If that is a problem, import with an account that cannot see them.

## Read the report

When the import is done, its page shows what was imported and a report:

- **Left out or changed.** Each line says what happened and how many times.
- **Not matched to a Paca user.** These people's issues have no assignee, and their comments are posted under the name of whoever ran the import, starting with the person's own name.
