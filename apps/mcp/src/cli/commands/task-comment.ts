import { PacaAPITaskExtendedClient } from "../../api/task-extended-client.js";
import { defineCommand } from "../command.js";
import { CliError } from "../errors.js";
import { readBody } from "../input.js";
import { print, printError, printJSON } from "../output.js";
import { apiConfig, jsonFlag, openTask, projectFlags } from "../session.js";
import { taskURL } from "../task-output.js";

export const comment = defineCommand({
	summary: "Comment on a task",
	args: ["<task>"],
	flags: {
		...projectFlags,
		body: {
			type: "string",
			value: "<markdown>",
			allowEmpty: true, // for the message below
			help: "Comment in Markdown; @username mentions a member",
		},
		"body-file": {
			type: "string",
			value: "<file>",
			help: "Read the comment from a file, or - for stdin",
		},
		...jsonFlag,
	},
	examples: [
		'paca task comment ABC-123 --body "Deployed to staging"',
		"git log -1 --format=%B | paca task comment ABC-123 --body-file -",
	],
	async run(ctx, values, [ref]) {
		const body = await readBody(ctx, values);
		if (!body?.trim())
			throw new CliError("Write the comment with --body or --body-file.");
		const { session, task, key } = await openTask(ctx, values, ref);
		const added = await new PacaAPITaskExtendedClient(
			apiConfig(session),
		).addTaskComment(task.project_id, task.id, { content: body });
		printError(ctx, `Commented on ${key}.`);
		if (values.json) printJSON(ctx, added);
		else print(ctx, taskURL(session.origin, task));
	},
});
