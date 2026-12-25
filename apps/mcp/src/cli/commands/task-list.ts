import type { PacaAPIClient } from "../../api/client.js";
import type { PacaAPIExtendedClient } from "../../api/extended-client.js";
import {
	listTasksByState,
	TASK_STATES,
	type TaskState,
} from "../../api/task-state.js";
import { resolveTask, taskKey } from "../../resolve/task.js";
import {
	resolveMembers,
	resolveNamed,
	resolveSprint,
} from "../../resolve/task-fields.js";
import type { Project, TaskFilters, TaskStatus } from "../../types/index.js";
import { defineCommand, type Values } from "../command.js";
import { CliError } from "../errors.js";
import { listFlags, listLimit, reportExtent } from "../list-flags.js";
import { printJSON, printTable } from "../output.js";
import { jsonFlag, openProject, projectFlags } from "../session.js";
import { describeTask } from "../task-output.js";
import { formatDate, lookUp, parseDate } from "../values.js";

const filterFlags = {
	state: {
		type: "string",
		value: "<state>",
		help: "open (default), closed or all",
	},
	status: {
		type: "string",
		multiple: true,
		value: "<status>",
		help: "In this status, open or closed",
	},
	assignee: {
		type: "string",
		multiple: true,
		value: "<member>",
		help: "Assigned to a member, @me or none",
	},
	reporter: {
		type: "string",
		multiple: true,
		value: "<member>",
		help: "Reported by a member or @me",
	},
	type: {
		type: "string",
		multiple: true,
		value: "<type>",
		help: "Of this task type",
	},
	tag: {
		type: "string",
		multiple: true,
		value: "<tag>",
		help: "With any of these tags",
	},
	sprint: {
		type: "string",
		value: "<sprint>",
		help: "In this sprint, or none",
	},
	parent: { type: "string", value: "<task>", help: "Subtasks of this task" },
	search: { type: "string", value: "<text>", help: "With this in the title" },
	"due-after": { type: "string", value: "<date>", help: "Due on or after" },
	"due-before": { type: "string", value: "<date>", help: "Due on or before" },
} as const;

/** Which flag sets each filter the API client has, or false when `paca api` is
 *  the way to it. Without an entry for a new filter this does not compile. */
const _FILTERS = {
	statusIds: "status",
	withoutStatus: "state",
	assigneeId: "assignee",
	assigneeIds: "assignee",
	reporterIds: "reporter",
	taskTypeIds: "type",
	tags: "tag",
	sprintId: "sprint",
	parentTaskId: "parent",
	search: "search",
	dueDateAfter: "due-after",
	dueDateBefore: "due-before",
	statusId: false,
	searchContent: false,
	startDateBefore: false,
	startDateAfter: false,
	storyPointsMin: false,
	storyPointsMax: false,
} satisfies Record<keyof TaskFilters, keyof typeof filterFlags | false>;

export const list = defineCommand({
	summary: "List tasks, by default the open ones",
	flags: { ...projectFlags, ...filterFlags, ...listFlags, ...jsonFlag },
	examples: [
		'paca task list -p ABC --status "In progress" --assignee @me',
		"paca task list --state all --tag api --json",
	],
	async run(ctx, values) {
		const limit = listLimit(values);
		const state = parseState(values);
		const { session, client, extended, project } = await openProject(
			ctx,
			values,
		);
		const listed = extended.listTaskStatuses(project.id);
		const statuses = await (values.status
			? lookUp("status", "statuses", listed)
			: listed);
		const filters = await resolveFilters(
			client,
			extended,
			project,
			statuses,
			values,
		);
		const found = await listTasksByState(
			client,
			project.id,
			state,
			statuses,
			{ ...filters, ...(values.json ? {} : { include: ["assignees"] }) },
			limit,
		);
		if (values.json) {
			const types = await extended.listTaskTypes(project.id);
			printJSON(
				ctx,
				found.items.map((task) =>
					describeTask(
						session.origin,
						task,
						taskKey(project, task.task_number),
						{ statuses, types },
					),
				),
			);
		} else {
			const statusNames = new Map(statuses.map(({ id, name }) => [id, name]));
			printTable(
				ctx,
				[
					{
						header: "KEY",
						value: (task) => taskKey(project, task.task_number),
					},
					{
						header: "STATUS",
						value: (task) => statusNames.get(task.status_id ?? "") ?? "",
					},
					{ header: "TITLE", value: (task) => task.title, flexible: true },
					{
						header: "ASSIGNEES",
						value: (task) =>
							(task.assignees ?? [])
								.map((member) => member.full_name || member.username)
								.join(", "),
					},
					{ header: "DUE", value: (task) => formatDate(task.due_date) },
				],
				found.items,
			);
		}
		reportExtent(ctx, found, state === "all" ? "tasks" : `${state} tasks`);
	},
});

type FilterValues = Values<typeof filterFlags>;

/** Statuses say more than a state, so --status looks at all tasks. */
function parseState({ state, status }: FilterValues): TaskState {
	if (status) {
		if (state !== undefined)
			throw new CliError("Use either --status or --state, not both.");
		return "all";
	}
	const known = TASK_STATES.find((name) => name === (state ?? "open"));
	if (!known)
		throw new CliError(
			`--state must be ${TASK_STATES.join(", ")}, not "${state}".`,
		);
	return known;
}

async function resolveFilters(
	client: PacaAPIClient,
	extended: PacaAPIExtendedClient,
	project: Project,
	statuses: TaskStatus[],
	values: FilterValues,
): Promise<TaskFilters> {
	const filters: TaskFilters = {
		search: values.search,
		tags: values.tag?.map(checkTag),
	};
	if (values["due-after"] !== undefined)
		filters.dueDateAfter = parseDate("due-after", values["due-after"]);
	if (values["due-before"] !== undefined)
		filters.dueDateBefore = parseDate("due-before", values["due-before"]);
	filters.statusIds = values.status?.map(
		(ref) => resolveNamed("status", ref, statuses).id,
	);
	if (values.type) {
		const types = await lookUp(
			"type",
			"task types",
			extended.listTaskTypes(project.id),
		);
		filters.taskTypeIds = values.type.map(
			(ref) => resolveNamed("task type", ref, types).id,
		);
	}
	const memberIds = async (flag: string, refs: string[]) => {
		const members = resolveMembers(client, extended, project.id, refs);
		return (await lookUp(flag, "members", members)).map(({ id }) => id);
	};
	if (values.assignee?.includes("none")) {
		if (values.assignee.length > 1)
			throw new CliError(
				"--assignee none cannot be combined with another --assignee.",
			);
		filters.assigneeId = null;
	} else if (values.assignee)
		filters.assigneeIds = await memberIds("assignee", values.assignee);
	if (values.reporter)
		filters.reporterIds = await memberIds("reporter", values.reporter);
	if (values.sprint !== undefined)
		filters.sprintId =
			values.sprint === "none"
				? null
				: (
						await lookUp(
							"sprint",
							"sprints",
							resolveSprint(client, project.id, values.sprint),
						)
					).id;
	if (values.parent !== undefined)
		filters.parentTaskId = (
			await resolveTask(client, values.parent, async () => project)
		).task.id;
	return filters;
}

/** The API splits the list of tags on commas, so it cannot look for one. */
function checkTag(tag: string): string {
	if (tag.includes(","))
		throw new CliError(
			`--tag "${tag}" cannot contain a comma. Repeat --tag to look for several tags.`,
		);
	return tag;
}
