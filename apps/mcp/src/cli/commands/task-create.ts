import { taskKey } from "../../resolve/task.js";
import { resolveMembers } from "../../resolve/task-fields.js";
import type { CreateTaskInput } from "../../types/index.js";
import { defineCommand } from "../command.js";
import { CliError } from "../errors.js";
import { readBody } from "../input.js";
import { jsonFlag, openProject, projectFlags } from "../session.js";
import {
	fieldFlags,
	printTask,
	resolveFields,
	warnAboutAgents,
} from "../task-flags.js";
import { lookUp } from "../values.js";

const flags = {
	...projectFlags,
	...fieldFlags,
	assignee: {
		type: "string",
		multiple: true,
		value: "<member>",
		help: "Assign to a member or @me",
	},
	tag: { type: "string", multiple: true, value: "<tag>", help: "Tag" },
	...jsonFlag,
} as const;

/** Which flag sets each field, or false when `paca api` is the way to it.
 *  Without an entry for a new field this does not compile. */
const _FIELDS = {
	project_id: "project",
	title: "title",
	description: "body",
	status_id: "status",
	task_type_id: "type",
	sprint_id: "sprint",
	assignee_ids: "assignee",
	assignee_id: false,
	parent_task_id: "parent",
	importance: "importance",
	story_points: "points",
	tags: "tag",
	start_date: "start",
	due_date: "due",
	custom_fields: false,
} satisfies Record<keyof CreateTaskInput, keyof typeof flags | false>;

export const create = defineCommand({
	summary: "Create a task and print its address",
	flags,
	examples: [
		'paca task create -p ABC -t "Fix the login" --assignee @me --tag api',
		'paca task create -t "Release notes" --body-file notes.md --due 2026-01-31',
	],
	async run(ctx, values) {
		if (!values.title) throw new CliError("Give the task a title: --title.");
		const description = await readBody(ctx, values);
		const { session, client, extended, project } = await openProject(
			ctx,
			values,
		);
		const fields = await resolveFields(
			client,
			extended,
			project.id,
			async () => project,
			values,
		);
		const assignees = await lookUp(
			"assignee",
			"members",
			resolveMembers(client, extended, project.id, values.assignee ?? []),
		);
		const task = await client.createTask({
			...fields,
			project_id: project.id,
			title: values.title,
			description,
			assignee_ids: assignees.map((member) => member.id),
			tags: values.tag,
		});
		warnAboutAgents(ctx, assignees);
		await printTask(
			ctx,
			extended,
			session.origin,
			task,
			taskKey(project, task.task_number),
			{ done: "Created", json: values.json },
		);
	},
});
