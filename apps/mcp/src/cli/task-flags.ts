import type { PacaAPIClient } from "../api/client.js";
import type { PacaAPIExtendedClient } from "../api/extended-client.js";
import { resolveTask } from "../resolve/task.js";
import { resolveNamed, resolveSprint } from "../resolve/task-fields.js";
import type { Project, ProjectMember, Task } from "../types/index.js";
import type { Context, Values } from "./command.js";
import { print, printError, printJSON } from "./output.js";
import { describeTask, taskURL } from "./task-output.js";
import { lookUp, parseDate, parseWholeNumber } from "./values.js";

/** The flags that `task create` and `task update` share. */
export const fieldFlags = {
	title: { type: "string", short: "t", value: "<text>", help: "Title" },
	body: {
		type: "string",
		value: "<markdown>",
		allowEmpty: true,
		help: "Description in Markdown",
	},
	"body-file": {
		type: "string",
		value: "<file>",
		help: "Read the description from a file, or - for stdin",
	},
	status: { type: "string", value: "<status>", help: "Status" },
	type: { type: "string", value: "<type>", help: "Task type" },
	sprint: { type: "string", value: "<sprint>", help: "Sprint, or none" },
	parent: { type: "string", value: "<task>", help: "Parent task, or none" },
	importance: {
		type: "string",
		value: "<n>",
		help: "Importance, a whole number; higher comes first",
	},
	points: { type: "string", value: "<n>", help: "Story points, or none" },
	start: { type: "string", value: "<date>", help: "Start date, or none" },
	due: { type: "string", value: "<date>", help: "Due date, or none" },
} as const;

type FieldValues = Values<typeof fieldFlags>;

/** The value of a flag that "none" clears. Undefined: the flag was not given. */
function orNone<T>(
	text: string | undefined,
	parse: (text: string) => T,
): T | null | undefined {
	if (text === undefined) return undefined;
	return text === "none" ? null : parse(text);
}

/** Turns the shared flags, except the body, into the API client's fields. */
export async function resolveFields(
	client: PacaAPIClient,
	extended: PacaAPIExtendedClient,
	projectId: string,
	openProject: () => Promise<Project>,
	values: FieldValues,
) {
	const date = (flag: "start" | "due") =>
		orNone(values[flag], (text) => `${parseDate(flag, text)}T00:00:00Z`);
	return {
		title: values.title,
		importance:
			values.importance === undefined
				? undefined
				: parseWholeNumber("importance", values.importance),
		story_points: orNone(values.points, (text) =>
			parseWholeNumber("points", text),
		),
		start_date: date("start"),
		due_date: date("due"),
		status_id:
			values.status === undefined
				? undefined
				: resolveNamed(
						"status",
						values.status,
						await lookUp(
							"status",
							"statuses",
							extended.listTaskStatuses(projectId),
						),
					).id,
		task_type_id:
			values.type === undefined
				? undefined
				: resolveNamed(
						"task type",
						values.type,
						await lookUp(
							"type",
							"task types",
							extended.listTaskTypes(projectId),
						),
					).id,
		sprint_id: await orNone(values.sprint, async (ref) => {
			const sprint = resolveSprint(client, projectId, ref);
			return (await lookUp("sprint", "sprints", sprint)).id;
		}),
		parent_task_id: await orNone(
			values.parent,
			async (ref) => (await resolveTask(client, ref, openProject)).task.id,
		),
	};
}

/** Agents act on what is assigned to them, which may come as a surprise. */
export function warnAboutAgents(ctx: Context, assigned: ProjectMember[]) {
	for (const member of assigned)
		if (member.member_type === "agent")
			printError(
				ctx,
				`${member.full_name || member.username} is an agent and may start working on the task.`,
			);
}

/** Reports a write: the task's address, or the task as JSON. */
export async function printTask(
	ctx: Context,
	extended: PacaAPIExtendedClient,
	origin: string,
	task: Task,
	key: string,
	{ done, json }: { done: string; json?: boolean },
) {
	printError(ctx, `${done} ${key}.`);
	if (!json) return print(ctx, taskURL(origin, task));
	const [statuses, types] = await Promise.all([
		extended.listTaskStatuses(task.project_id),
		extended.listTaskTypes(task.project_id),
	]);
	printJSON(ctx, describeTask(origin, task, key, { statuses, types }));
}
