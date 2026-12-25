import type { PacaAPIClient } from "../../api/client.js";
import type { PacaAPIExtendedClient } from "../../api/extended-client.js";
import { toMarkdown } from "../../api/markdown.js";
import { collectPages } from "../../api/paginate.js";
import { PacaAPIError } from "../../api/request.js";
import { PacaAPITaskExtendedClient } from "../../api/task-extended-client.js";
import type { Task } from "../../types/index.js";
import { openInBrowser } from "../browser.js";
import { type Context, defineCommand } from "../command.js";
import {
	print,
	printError,
	printFields,
	printJSON,
	printText,
} from "../output.js";
import { apiConfig, jsonFlag, openTask, projectFlags } from "../session.js";
import { describeTask, taskURL } from "../task-output.js";
import { formatDate } from "../values.js";

export const view = defineCommand({
	summary: "Show a task",
	args: ["<task>"],
	flags: {
		...projectFlags,
		comments: { type: "boolean", help: "Show the comments too" },
		web: { type: "boolean", help: "Open the task in the browser" },
		...jsonFlag,
	},
	examples: [
		"paca task view ABC-123 --comments",
		"paca task view 123 -p ABC --web",
	],
	notes: "The project is needed only for a task's number or ID.",
	async run(ctx, values, [ref]) {
		const { session, client, extended, task, key } = await openTask(
			ctx,
			values,
			ref,
		);
		if (values.web) {
			const url = taskURL(session.origin, task);
			printError(ctx, `Opening ${url}`);
			return openInBrowser(url);
		}

		const [statuses, types, description, comments] = await Promise.all([
			extended.listTaskStatuses(task.project_id),
			extended.listTaskTypes(task.project_id),
			toMarkdown(task.description),
			values.comments
				? loadComments(new PacaAPITaskExtendedClient(apiConfig(session)), task)
				: undefined,
		]);
		const shown = describeTask(session.origin, task, key, { statuses, types });
		if (values.json)
			return printJSON(ctx, {
				...shown,
				description_markdown: description,
				...(comments ? { comments } : {}),
			});

		const { people, sprint, parent } = await loadNames(client, extended, task);
		const fields: [string, string | undefined][] = [
			["Task", key],
			["Title", task.title],
			["Status", shown.status_name ?? undefined],
			["Type", shown.type_name ?? undefined],
			["Assignees", task.assignee_ids?.map(people).join(", ")],
			["Reporter", task.reporter_id ? people(task.reporter_id) : undefined],
			["Sprint", sprint],
			["Parent", parent],
			["Importance", String(task.importance)],
			["Story points", task.story_points?.toString()],
			["Tags", task.tags?.join(", ")],
			["Start", formatDate(task.start_date)],
			["Due", formatDate(task.due_date)],
			["URL", shown.url],
		];
		printFields(
			ctx,
			fields.filter((field): field is [string, string] => Boolean(field[1])),
		);
		if (description) {
			print(ctx, "");
			printText(ctx, description);
		}
		if (comments) printComments(ctx, comments);
	},
});

/** The comments of a task, oldest first. */
async function loadComments(client: PacaAPITaskExtendedClient, task: Task) {
	const { items } = await collectPages((opts) =>
		client.listTaskActivities(task.project_id, task.id, opts),
	);
	return Promise.all(
		items
			.filter((activity) => activity.activity_type === "comment")
			.reverse()
			.map(async (activity) => ({
				...activity,
				content_markdown: await toMarkdown(activity.content),
			})),
	);
}

function printComments(
	ctx: Context,
	comments: Awaited<ReturnType<typeof loadComments>>,
) {
	if (comments.length === 0) printError(ctx, "No comments.");
	for (const comment of comments) {
		const author = comment.actor_name || comment.actor_username;
		const time = comment.created_at.slice(0, 16).replace("T", " ");
		print(ctx, "");
		printText(ctx, `--- ${author}, ${time} UTC`);
		printText(ctx, comment.content_markdown);
	}
}

/** Names for the IDs in a task. Members and sprints have permissions of their
 *  own; without them the ID is shown rather than nothing at all. */
async function loadNames(
	client: PacaAPIClient,
	extended: PacaAPIExtendedClient,
	task: Task,
) {
	const ids = [...(task.assignee_ids ?? []), task.reporter_id].filter(
		(id) => id != null,
	);
	const {
		project_id: project,
		sprint_id: sprint,
		parent_task_id: parent,
	} = task;
	const [members, sprintName, parentName] = await Promise.all([
		ids.length > 0
			? readable(extended.listProjectMembers(project, { ids, pageSize: 100 }))
			: undefined,
		sprint ? readable(client.getSprint(project, sprint)) : undefined,
		parent ? readable(client.getTask(project, parent)) : undefined,
	]);
	return {
		people: (id: string) => {
			const member = members?.items.find((item) => item.id === id);
			return member?.full_name || member?.username || id;
		},
		sprint: sprintName?.name ?? sprint ?? undefined,
		parent: parentName
			? `#${parentName.task_number} ${parentName.title}`
			: (parent ?? undefined),
	};
}

/** The answer, or nothing when the caller may not read it. */
async function readable<T>(request: Promise<T>): Promise<T | undefined> {
	try {
		return await request;
	} catch (err) {
		if (err instanceof PacaAPIError && [403, 404].includes(err.status))
			return undefined;
		throw err;
	}
}
