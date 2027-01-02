import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import {
	type PacaAPIClient,
	PacaAPIError,
	type PacaAPITaskExtendedClient,
	type PacaAPIViewsClient,
} from "../api/index.js";
import { moreNotice } from "../api/paginate.js";
import type { Task } from "../types/index.js";
import { formatList, formatTask, formatTaskDetail } from "../utils/index.js";

// The API's date filters take a real calendar date only and answer 400 to
// anything else, so check it here and say what is wrong.
const DATE_ONLY = "^\\d{4}-\\d{2}-\\d{2}$";
const dateOnly = z
	.string()
	.date("Use a date in the form YYYY-MM-DD.")
	.optional();

// The API's TaskCursor uses padded base64url. Agents sometimes drop the
// trailing '=' when copying it. Only repair a complete task cursor, since
// Buffer.from also accepts malformed input and unrelated opaque tokens.
function restoreTaskCursorPadding(cursor: string): string {
	const remainder = cursor.length % 4;
	if (remainder < 2) return cursor;

	const decoded = Buffer.from(cursor, "base64url");
	if (decoded.toString("base64url") !== cursor.replace(/=$/, "")) return cursor;
	try {
		const task = JSON.parse(decoded.toString());
		if (typeof task?.ca === "string" && typeof task.id === "string") {
			return cursor + "=".repeat(4 - remainder);
		}
	} catch {
		// Leave unrecognized cursors for the API to handle.
	}
	return cursor;
}

const ListTasksSchema = z.object({
	projectId: z.string(),
	cursor: z.string().transform(restoreTaskCursorPadding).optional(),
	pageSize: z.number().int().positive().max(200).optional(),
	sprintId: z.string().nullable().optional(),
	statusId: z.string().optional(),
	statusIds: z.array(z.string()).optional(),
	assigneeId: z.string().nullable().optional(),
	assigneeIds: z.array(z.string()).optional(),
	reporterIds: z.array(z.string()).optional(),
	taskTypeIds: z.array(z.string()).optional(),
	parentTaskId: z.string().optional(),
	tags: z.array(z.string()).optional(),
	dueDateBefore: dateOnly,
	dueDateAfter: dateOnly,
	startDateBefore: dateOnly,
	startDateAfter: dateOnly,
	storyPointsMin: z.number().int().optional(),
	storyPointsMax: z.number().int().optional(),
	includeDescription: z.boolean().optional(),
});

const dateFilter = (field: string, side: string) => ({
	type: "string",
	pattern: DATE_ONLY,
	description: `Only tasks whose ${field} is on or ${side} this date (YYYY-MM-DD, inclusive). Tasks with no ${field} are left out.`,
});

const GetTaskSchema = z.object({
	projectId: z.string(),
	taskId: z.string(),
});

const GetTaskByNumberSchema = z.object({
	projectId: z.string(),
	taskNumber: z.number(),
});

const CreateTaskSchema = z.object({
	projectId: z.string(),
	title: z.string(),
	description: z.string().optional(),
	statusId: z.string().optional(),
	typeId: z.string().optional(),
	sprintId: z.string().optional(),
	assigneeId: z.string().optional(),
	parentTaskId: z.string().optional(),
	importance: z.number().optional(),
	storyPoints: z.number().int().min(0).nullable().optional(),
	tags: z.array(z.string()).optional(),
	startDate: z.string().optional(),
	dueDate: z.string().optional(),
	customFields: z.record(z.string(), z.unknown()).optional(),
});

const UpdateTaskSchema = z.object({
	projectId: z.string(),
	taskId: z.string(),
	title: z.string().optional(),
	description: z.string().optional(),
	statusId: z.string().optional(),
	typeId: z.string().optional(),
	sprintId: z.string().nullable().optional(),
	assigneeId: z.string().nullable().optional(),
	parentTaskId: z.string().nullable().optional(),
	importance: z.number().optional(),
	storyPoints: z.number().int().min(0).nullable().optional(),
	tags: z.array(z.string()).optional(),
	startDate: z.string().nullable().optional(),
	dueDate: z.string().nullable().optional(),
	customFields: z.record(z.string(), z.unknown()).optional(),
});

const DeleteTaskSchema = z.object({
	projectId: z.string(),
	taskId: z.string(),
});

/** Compact task summary (no description) used for list output. */
function formatTaskSummary(task: Task): string {
	const assignees =
		task.assignee_ids && task.assignee_ids.length > 0
			? task.assignee_ids.join(", ")
			: "Unassigned";
	return `Task #${task.task_number}: ${task.title}
ID: ${task.id}
Status: ${task.status_id || "None"}
Type: ${task.task_type_id || "None"}
Sprint: ${task.sprint_id || "None"}
Assignees: ${assignees}
Parent Task: ${task.parent_task_id || "None"}
Importance: ${task.importance}
Story Points: ${task.story_points ?? "None"}
Tags: ${task.tags && task.tags.length > 0 ? task.tags.join(", ") : "None"}
Due Date: ${task.due_date || "None"}
Created: ${task.created_at}
Updated: ${task.updated_at}`;
}

/**
 * Returns all task-related MCP tools.
 * @returns Array of task tools
 */
export function getTaskTools(): Tool[] {
	return [
		{
			name: "list_tasks",
			description: "List tasks in a project with optional filters",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					cursor: {
						type: "string",
						description:
							"Opaque pagination cursor returned as next_cursor from a previous call. Pass this to fetch the next page of tasks.",
					},
					pageSize: {
						type: "number",
						description:
							"Number of tasks to return per page (1–200, default 20). Use smaller values for faster responses when you only need a few tasks.",
					},
					sprintId: {
						type: ["string", "null"],
						description:
							"Filter tasks by sprint ID. Pass null to list backlog tasks.",
					},
					statusId: {
						type: "string",
						description: "Filter tasks by status ID.",
					},
					statusIds: {
						type: "array",
						items: { type: "string" },
						description:
							"Filter tasks to those in any of these statuses (status IDs from list_task_statuses). Overrides statusId.",
					},
					assigneeId: {
						type: ["string", "null"],
						description:
							"Filter tasks by assignee. This is the project MEMBER ID (not the user ID) — use list_project_members and read its 'Member ID' field. Pass null to list unassigned tasks; with assigneeIds, null lists unassigned tasks as well as theirs.",
					},
					assigneeIds: {
						type: "array",
						items: { type: "string" },
						description:
							"Filter tasks to those assigned to any of these members. These are project MEMBER IDs (not user IDs) — use list_project_members and read the 'Member ID' field. Overrides a member ID in assigneeId.",
					},
					reporterIds: {
						type: "array",
						items: { type: "string" },
						description:
							"Filter tasks to those reported by any of these members. These are project MEMBER IDs (not user IDs) — use list_project_members and read the 'Member ID' field.",
					},
					taskTypeIds: {
						type: "array",
						items: { type: "string" },
						description: "Filter tasks by one or more task type IDs.",
					},
					parentTaskId: {
						type: "string",
						description: "Filter to subtasks of a specific parent task ID.",
					},
					tags: {
						type: "array",
						items: { type: "string" },
						description:
							"Filter tasks to those with any of these tags (exact tag text). The API splits the list on commas, so a tag that contains a comma can't be matched.",
					},
					dueDateBefore: dateFilter("due date", "before"),
					dueDateAfter: dateFilter("due date", "after"),
					startDateBefore: dateFilter("start date", "before"),
					startDateAfter: dateFilter("start date", "after"),
					storyPointsMin: {
						type: "integer",
						description:
							"Only tasks with at least this many story points. Tasks with no estimate are left out.",
					},
					storyPointsMax: {
						type: "integer",
						description:
							"Only tasks with at most this many story points. Tasks with no estimate are left out.",
					},
					includeDescription: {
						type: "boolean",
						description:
							"Include full task descriptions (default false). The default compact summary keeps responses small so the pagination cursor is never truncated; use get_task for a task's full content.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "get_task",
			description:
				"Get comprehensive details of a specific task including all properties, subtasks, attachments, and activities - everything that users can see in the task detail component of the web app",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					taskId: {
						type: "string",
						description:
							"The technical UUID of the task (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_tasks to get the task ID.",
					},
				},
				required: ["projectId", "taskId"],
			},
		},
		{
			name: "get_task_by_number",
			description:
				"Get comprehensive details of a task by its number within a project including all properties, subtasks, attachments, and activities",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					taskNumber: {
						type: "number",
						description: "The task number",
					},
				},
				required: ["projectId", "taskNumber"],
			},
		},
		{
			name: "create_task",
			description: "Create a new task",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					title: {
						type: "string",
						description: "The title of the task",
					},
					description: {
						type: "string",
						description:
							"The description of the task (will be converted from markdown to BlockNote format). " +
							"A project member @-mentioned by username (e.g. '@alice') is notified. Mentioning an agent here does not start it; use a comment or the assignee for that.",
					},
					statusId: {
						type: "string",
						description:
							"The technical UUID of the task status (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_task_statuses to get the status ID.",
					},
					typeId: {
						type: "string",
						description:
							"The technical UUID of the task type (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_task_types to get the type ID.",
					},
					sprintId: {
						type: "string",
						description:
							"The technical UUID of the sprint (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_sprints to get the sprint ID.",
					},
					assigneeId: {
						type: "string",
						description:
							"The technical UUID of the project MEMBER to assign the task to (e.g., '550e8400-e29b-41d4-a716-446655440000') — NOT the user ID; a member has both, and they differ. Use list_project_members and read the 'Member ID' field (works for both human and agent members). Never assume or reuse an ID seen elsewhere for a named person without confirming it there first.",
					},
					parentTaskId: {
						type: "string",
						description:
							"The technical UUID of the parent task (e.g., '550e8400-e29b-41d4-a716-446655440000'). Story, Task, and Bug tasks can be nested under another Story, Task, or Bug. Epics cannot have a parent task.",
					},
					importance: {
						type: "number",
						description: "The importance of the task",
					},
					storyPoints: {
						type: ["number", "null"],
						description:
							"Story points estimate for the task (Fibonacci: 1, 2, 3, 5, 8, 13, ...)",
					},
					tags: {
						type: "array",
						items: { type: "string" },
						description: "Tags for the task",
					},
					startDate: {
						type: "string",
						description:
							"The start date as an RFC 3339 timestamp, e.g. 2026-10-31T00:00:00Z (a date-only value is rejected).",
					},
					dueDate: {
						type: "string",
						description:
							"The due date as an RFC 3339 timestamp, e.g. 2026-10-31T00:00:00Z (a date-only value is rejected).",
					},
					customFields: {
						type: "object",
						additionalProperties: true,
						description:
							"Initial custom-field values keyed by field key. Use list_custom_fields to discover keys and value types.",
					},
				},
				required: ["projectId", "title"],
			},
		},
		{
			name: "update_task",
			description: "Update an existing task",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					taskId: {
						type: "string",
						description:
							"The technical UUID of the task (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_tasks to get the task ID.",
					},
					title: {
						type: "string",
						description: "The new title of the task",
					},
					description: {
						type: "string",
						description:
							"The new description of the task (will be converted from markdown to BlockNote format). " +
							"Keep '@Name (id: <uuid>)' as get_task returned it, so that it stays a mention. People the description did not mention before, by '@username' or in that form, are notified.",
					},
					statusId: {
						type: "string",
						description:
							"The technical UUID of the task status (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_task_statuses to get the status ID.",
					},
					typeId: {
						type: "string",
						description:
							"The technical UUID of the task type (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_task_types to get the type ID.",
					},
					sprintId: {
						type: ["string", "null"],
						description:
							"The technical UUID of the sprint (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_sprints to get the sprint ID. Set to null to move the task out of its sprint and back to the backlog.",
					},
					assigneeId: {
						type: ["string", "null"],
						description:
							"The technical UUID of the project MEMBER to assign the task to (e.g., '550e8400-e29b-41d4-a716-446655440000') — NOT the user ID; a member has both, and they differ. Use list_project_members and read the 'Member ID' field (works for both human and agent members). Never assume or reuse an ID seen elsewhere for a named person without confirming it there first. Set to null to unassign the task. Any assignee change made here also switches the task to manual assignment mode.",
					},
					parentTaskId: {
						type: ["string", "null"],
						description:
							"The technical UUID of the parent task. Use this to set or change the epic/parent for a task. Set to null to remove the parent relationship.",
					},
					importance: {
						type: "number",
						description: "The importance of the task",
					},
					storyPoints: {
						type: ["number", "null"],
						description:
							"Story points estimate for the task (set to null to clear)",
					},
					tags: {
						type: "array",
						items: { type: "string" },
						description: "Tags for the task",
					},
					startDate: {
						type: ["string", "null"],
						description:
							"The start date as an RFC 3339 timestamp, e.g. 2026-10-31T00:00:00Z (a date-only value is rejected). Set to null to clear it.",
					},
					dueDate: {
						type: ["string", "null"],
						description:
							"The due date as an RFC 3339 timestamp, e.g. 2026-10-31T00:00:00Z (a date-only value is rejected). Set to null to clear it.",
					},
					customFields: {
						type: "object",
						additionalProperties: true,
						description:
							"Custom-field values keyed by field key. The API merges these entries into the existing values; use list_custom_fields to discover keys and value types.",
					},
				},
				required: ["projectId", "taskId"],
			},
		},
		{
			name: "delete_task",
			description: "Delete a task",
			inputSchema: {
				type: "object",
				properties: {
					projectId: {
						type: "string",
						description:
							"The technical UUID of the project (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_projects to get the project ID. Do NOT use the project name.",
					},
					taskId: {
						type: "string",
						description:
							"The technical UUID of the task (e.g., '550e8400-e29b-41d4-a716-446655440000'). Use list_tasks to get the task ID.",
					},
				},
				required: ["projectId", "taskId"],
			},
		},
	];
}

/**
 * Appends a hint pointing to list_task_statuses when a create_task or
 * update_task call with statusId fails due to a rejected status_id.
 */
function withStatusIdHint(err: unknown, statusId: string | undefined): unknown {
	if (!statusId || !(err instanceof Error)) return err;
	const msg = err.message;
	if (!msg.includes("status_id")) {
		return err;
	}
	if (msg.includes("list_task_statuses")) return err;
	const nextMessage = `${msg} (Verify that statusId belongs to this project using list_task_statuses.)`;
	if (err instanceof PacaAPIError) {
		return new PacaAPIError(nextMessage, err.status, err.code, err.details);
	}
	return new Error(nextMessage);
}

/**
 * Handles task-related tool calls.
 * @param toolName - Name of the tool being called
 * @param args - Tool arguments
 * @param client - Paca API client instance
 * @returns Tool response
 */
export async function handleTaskTool(
	toolName: string,
	args: any,
	client: PacaAPIClient,
	extendedClient?: PacaAPITaskExtendedClient,
	viewsClient?: PacaAPIViewsClient,
): Promise<any> {
	switch (toolName) {
		case "list_tasks": {
			const { projectId, includeDescription, ...filters } =
				ListTasksSchema.parse(args);
			const result = await client.listTasks(projectId, filters);
			const formatted = formatList(
				result.items,
				includeDescription ? formatTask : formatTaskSummary,
			);
			const hasMore = Boolean(result.nextCursor);
			const totalNote =
				result.total !== undefined ? `, ${result.total} total` : "";
			// Pagination metadata goes first, before the (potentially large) task
			// list, so a response-size limit can never cut the cursor off.
			const header = `Tasks (${result.items.length} returned${totalNote}${hasMore ? ", more available" : ""}):`;
			const cursorLine = hasMore
				? `\nnext_cursor: ${result.nextCursor}\n(Call list_tasks again with the same projectId, filters (including statusId) and pageSize. Pass next_cursor verbatim as cursor, including any trailing '='.)`
				: "";
			return {
				content: [
					{
						type: "text",
						text: `${header}${cursorLine}\n\n${formatted}`,
					},
				],
			};
		}

		case "get_task": {
			const { projectId, taskId } = GetTaskSchema.parse(args);
			return await getTaskDetail(
				projectId,
				taskId,
				client,
				extendedClient,
				viewsClient,
			);
		}

		case "get_task_by_number": {
			const { projectId, taskNumber } = GetTaskByNumberSchema.parse(args);
			const task = await client.getTaskByNumber(projectId, taskNumber);
			return await getTaskDetail(
				projectId,
				task.id,
				client,
				extendedClient,
				viewsClient,
			);
		}

		case "create_task": {
			const {
				projectId,
				title,
				description,
				statusId,
				typeId,
				sprintId,
				assigneeId,
				parentTaskId,
				importance,
				storyPoints,
				tags,
				startDate,
				dueDate,
				customFields,
			} = CreateTaskSchema.parse(args);
			let task: Task;
			try {
				task = await client.createTask({
					project_id: projectId,
					title,
					description,
					status_id: statusId,
					task_type_id: typeId,
					sprint_id: sprintId,
					assignee_id: assigneeId,
					parent_task_id: parentTaskId,
					importance,
					story_points: storyPoints,
					tags,
					start_date: startDate,
					due_date: dueDate,
					custom_fields: customFields,
				});
			} catch (err) {
				throw withStatusIdHint(err, statusId);
			}
			return {
				content: [
					{
						type: "text",
						text: `Task created successfully:\n\n${formatTask(task)}`,
					},
				],
			};
		}

		case "update_task": {
			const {
				projectId,
				taskId,
				title,
				description,
				statusId,
				typeId,
				sprintId,
				assigneeId,
				parentTaskId,
				importance,
				storyPoints,
				tags,
				startDate,
				dueDate,
				customFields,
			} = UpdateTaskSchema.parse(args);
			let task: Task;
			try {
				task = await client.updateTask(projectId, taskId, {
					title,
					description,
					status_id: statusId,
					task_type_id: typeId,
					sprint_id: sprintId,
					assignee_id: assigneeId,
					parent_task_id: parentTaskId,
					importance,
					story_points: storyPoints,
					tags,
					start_date: startDate,
					due_date: dueDate,
					custom_fields: customFields,
				});
			} catch (err) {
				throw withStatusIdHint(err, statusId);
			}
			return {
				content: [
					{
						type: "text",
						text: `Task updated successfully:\n\n${formatTask(task)}`,
					},
				],
			};
		}

		case "delete_task": {
			const { projectId, taskId } = DeleteTaskSchema.parse(args);
			await client.deleteTask(projectId, taskId);
			return {
				content: [
					{
						type: "text",
						text: `Task ${taskId} deleted successfully`,
					},
				],
			};
		}

		default:
			throw new Error(`Unknown task tool: ${toolName}`);
	}
}

/** Items per section the task detail loads; the rest is one tool call away. */
const DETAIL_PAGE_SIZE = 20;

async function getTaskDetail(
	projectId: string,
	taskId: string,
	client: PacaAPIClient,
	extendedClient?: PacaAPITaskExtendedClient,
	viewsClient?: PacaAPIViewsClient,
): Promise<any> {
	const task = await client.getTask(projectId, taskId);

	// Only the people this task names are looked up (by id); the long lists
	// below load their first page and point at the tool for the rest.
	const memberIds = [
		...new Set([
			...(task.assignee_ids ?? []),
			...(task.reporter_id ? [task.reporter_id] : []),
		]),
	];
	const emptyPage = { items: [], nextCursor: null };
	const [
		project,
		statuses,
		taskTypes,
		sprint,
		membersPage,
		subtasksPage,
		attachmentsPage,
		activitiesPage,
		customFields,
		linksPage,
	] = await Promise.all([
		client.getProject(projectId).catch(() => undefined),
		extendedClient?.listTaskStatuses(projectId)?.catch(() => []) ||
			Promise.resolve([]),
		extendedClient?.listTaskTypes(projectId)?.catch(() => []) ||
			Promise.resolve([]),
		task.sprint_id
			? client.getSprint(projectId, task.sprint_id).catch(() => undefined)
			: Promise.resolve(undefined),
		memberIds.length > 0
			? extendedClient
					?.listProjectMembers(projectId, { ids: memberIds })
					?.catch(() => emptyPage) || Promise.resolve(emptyPage)
			: Promise.resolve(emptyPage),
		extendedClient
			?.listSubtasks(projectId, taskId, { pageSize: DETAIL_PAGE_SIZE })
			?.catch(() => emptyPage) || Promise.resolve(emptyPage),
		viewsClient
			?.listTaskAttachments(projectId, taskId, { pageSize: DETAIL_PAGE_SIZE })
			?.catch(() => emptyPage) || Promise.resolve(emptyPage),
		extendedClient
			?.listTaskActivities(projectId, taskId, { pageSize: DETAIL_PAGE_SIZE })
			?.catch(() => emptyPage) || Promise.resolve(emptyPage),
		viewsClient?.listCustomFieldDefinitions(projectId)?.catch(() => []) ||
			Promise.resolve([]),
		extendedClient
			?.listTaskLinks(projectId, taskId, { pageSize: DETAIL_PAGE_SIZE })
			?.catch(() => emptyPage) || Promise.resolve(emptyPage),
	]);
	const members: any[] = membersPage.items;
	const subtasks: any[] = subtasksPage.items;
	const attachments: any[] = attachmentsPage.items;
	const activities: any[] = activitiesPage.items;
	const links: any[] = linksPage.items;

	const status = statuses.find((s: any) => s.id === task.status_id);
	const taskType = taskTypes.find((t: any) => t.id === task.task_type_id);
	const assignees = members.filter((m: any) =>
		task.assignee_ids?.includes(m.id),
	);
	const reporter = members.find((m: any) => m.id === task.reporter_id);
	let parentTask: Task | undefined;
	if (task.parent_task_id) {
		try {
			parentTask = await client.getTask(projectId, task.parent_task_id);
		} catch (_e) {
			parentTask = undefined;
		}
	}

	const formatted = formatTaskDetail(
		task,
		project,
		status,
		taskType,
		sprint,
		assignees,
		reporter,
		parentTask,
		subtasks,
		attachments,
		activities,
		customFields,
		links,
	);

	// A section that got only its first page says how to read the rest.
	const more = [
		["Subtasks", subtasksPage, `list_tasks (with parentTaskId=${taskId})`],
		["Attachments", attachmentsPage, "list_task_attachments"],
		["Activities", activitiesPage, "list_task_activities"],
		["Links", linksPage, "list_task_links"],
	]
		.map(([label, page, tool]) => {
			const notice = moreNotice(page as any, tool as string);
			return notice
				? `\n_${label}: ${notice.trim().replace(/^_|_$/g, "")}_`
				: "";
		})
		.join("");

	return {
		content: [
			{
				type: "text",
				text: `${formatted}${more}`,
			},
		],
	};
}
