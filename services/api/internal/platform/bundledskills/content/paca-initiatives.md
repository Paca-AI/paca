---
name: paca-initiatives
description: Report on Paca initiatives across projects. Use for a portfolio update, progress toward a success metric, or the tasks behind an initiative.
compatibility: Requires Paca MCP server. Run /paca-setup if Paca tools are not available.
---

Use read-only Paca MCP calls. Initiatives belong to the workspace, so you can start without a project.

## Find the initiative

- Given a UUID or an `/initiatives/<uuid>` link, call `get_initiative` with `initiativeId` directly. Someone who can read one initiative may lack permission to list the workspace.
- For a name or portfolio question, call `list_initiatives`. Filter by `statuses` (for example, `["active", "paused"]`) or `ownerId` (user UUID) when requested. Use the summaries for a portfolio update. If titles collide, ask the user to choose by owner, target date or ID.
- If listing is denied, ask for a link or UUID. If reading that initiative is denied, explain that it requires platform-level `initiatives:read`. Project roles alone cannot grant it.

## Explain progress

Use `get_initiative` for the project breakdown. Lead with the recorded status, owner and target date when available. Completing all tasks does not change the initiative's status automatically.

1. **Success metric.** Give the baseline, current value, target, unit and last measurement date when present. Multiply `metric.progress` by 100 for the percentage of the intended change achieved. Keep negative values and values above 100%. A null ratio is unknown, and zero is a valid reading.
2. **Linked work.** Report `work.done` out of `work.total` distinct leaf tasks. When `work.partial` is true, say that some work is hidden and qualify every count as visible only. If the total is zero, say “no visible leaf tasks” and omit the percentage.

For example, “Latency fell from 200 ms to 80 ms against a 100 ms target (120% of the intended reduction). Three of five visible leaf tasks are done. Some linked work is hidden.”

## Trace the work when asked

Call `list_initiative_tasks` with `initiativeId` for readable direct links. Cite each task by its key and title. A parent and its child can both be linked, so never sum their subtree progress. Use the initiative's own counts. An empty page of direct links can coexist with visible work beneath a hidden parent.

Both lists return one page. To continue, pass `nextCursor` as `cursor` with the same filters or initiative ID until it is null. If you stop early, identify the result as a sample.

---

## If Paca MCP is not connected

> Paca MCP tools are not available. Run `/paca-setup` to configure the connection.

---

## Tool reference

`list_initiatives` · `get_initiative` · `list_initiative_tasks`
