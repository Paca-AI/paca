import { PacaAPIError } from "../../api/request.js";
import { changeTask } from "../../api/task-change.js";
import { resolveMembers } from "../../resolve/task-fields.js";
import type { Task, UpdateTaskInput } from "../../types/index.js";
import { findEmbeds } from "../../utils/embeds.js";
import { defineCommand } from "../command.js";
import { CliError } from "../errors.js";
import { readBody } from "../input.js";
import { jsonFlag, openTask, projectFlags } from "../session.js";
import {
	fieldFlags,
	printTask,
	resolveFields,
	warnAboutAgents,
} from "../task-flags.js";
import { lookUp } from "../values.js";

const changeFlags = {
	...fieldFlags,
	"add-assignee": {
		type: "string",
		multiple: true,
		value: "<member>",
		help: "Assign to a member or @me",
	},
	"remove-assignee": {
		type: "string",
		multiple: true,
		value: "<member>",
		help: "Take the task off a member or @me",
	},
	"add-tag": {
		type: "string",
		multiple: true,
		value: "<tag>",
		help: "Add a tag",
	},
	"remove-tag": {
		type: "string",
		multiple: true,
		value: "<tag>",
		help: "Remove a tag",
	},
} as const;

/** Which flag sets each field, or false when `paca api` is the way to it.
 *  Without an entry for a new field this does not compile. */
const _FIELDS = {
	title: "title",
	description: "body",
	status_id: "status",
	task_type_id: "type",
	sprint_id: "sprint",
	assignee_ids: "add-assignee",
	assignee_id: false,
	reporter_id: false,
	parent_task_id: "parent",
	importance: "importance",
	story_points: "points",
	tags: "add-tag",
	start_date: "start",
	due_date: "due",
	custom_fields: false,
} satisfies Record<keyof UpdateTaskInput, keyof typeof changeFlags | false>;

export const update = defineCommand({
	summary: "Change a task",
	args: ["<task>"],
	flags: {
		...projectFlags,
		...changeFlags,
		force: {
			type: "boolean",
			help: "Replace a description even if it has mentions or embeds",
		},
		...jsonFlag,
	},
	examples: [
		"paca task update ABC-123 --status Done --add-tag released",
		"paca task update ABC-123 --remove-assignee anna --due none",
	],
	notes: `Dates, --sprint, --parent and --points take "none", and --body takes "", to
clear the field. The project is needed only for a task's number or ID.`,
	async run(ctx, values, [ref]) {
		const names = Object.keys(changeFlags) as (keyof typeof changeFlags)[];
		if (names.every((name) => values[name] === undefined))
			throw new CliError(
				"Nothing to change: pass at least one field. See: paca task update --help",
			);
		const description = await readBody(ctx, values);
		const { session, client, extended, task, key } = await openTask(
			ctx,
			values,
			ref,
		);
		const project = task.project_id;
		const fields = await resolveFields(
			client,
			extended,
			project,
			() => client.getProject(project),
			values,
		);
		const members = (flag: "add-assignee" | "remove-assignee") =>
			lookUp(
				flag,
				"members",
				resolveMembers(client, extended, project, values[flag] ?? []),
			);
		const added = await members("add-assignee");
		const removed = await members("remove-assignee");
		const ids = (list: { id: string }[]) => list.map(({ id }) => id);

		const updated = await changeTask(client, task, (current) => {
			if (description !== undefined && !values.force)
				refuseToLoseEmbeds(current, key);
			return {
				...fields,
				description,
				assignee_ids: edit(current.assignee_ids, ids(added), ids(removed)),
				tags: edit(current.tags, values["add-tag"], values["remove-tag"]),
			};
		}).catch((err) => {
			throw explainBlocked(err, key);
		});
		warnAboutAgents(
			ctx,
			added.filter((member) => !task.assignee_ids?.includes(member.id)),
		);
		await printTask(ctx, extended, session.origin, updated, key, {
			done: "Updated",
			json: values.json,
		});
	},
});

/** The list with some items added and others removed, or undefined when there
 *  is nothing to do, which leaves the field out of the update. */
function edit(
	current: string[] = [],
	add: string[] = [],
	remove: string[] = [],
): string[] | undefined {
	if (add.length === 0 && remove.length === 0) return undefined;
	return [...new Set([...current, ...add])].filter(
		(item) => !remove.includes(item),
	);
}

/** Names the tasks that keep one from being closed; other errors stay as they
 *  are. Blocking tasks are always in the same project. */
function explainBlocked(err: unknown, key: string): unknown {
	const numbers =
		err instanceof PacaAPIError && err.details?.blocking_task_numbers;
	if (!numbers) return err;
	const blockers = numbers.split(",").map((n) => key.replace(/\d+$/, n));
	return new CliError(
		`${key} cannot be closed before the tasks that block it: ${blockers.join(", ")}. Nothing was saved.`,
	);
}

function refuseToLoseEmbeds(task: Task, key: string): void {
	const embeds = findEmbeds(task.description);
	if (embeds.length > 0)
		throw new CliError(
			`The description of ${key} has ${embeds.join(", ")}, which a new Markdown text would remove. Edit it in the browser (paca task view ${key} --web), or pass --force to replace it anyway.`,
		);
}
