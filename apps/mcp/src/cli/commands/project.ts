import { collectPages } from "../../api/paginate.js";
import { resolveProject } from "../../resolve/project.js";
import type { Project } from "../../types/index.js";
import { defineCommand } from "../command.js";
import { loadConfig, saveConfig } from "../config.js";
import { CliError } from "../errors.js";
import { listFlags, listLimit, reportExtent } from "../list-flags.js";
import { printError, printFields, printJSON, printTable } from "../output.js";
import {
	connect,
	jsonFlag,
	openProject,
	savedHost,
	serverFlags,
} from "../session.js";

const withURL = (origin: string, project: Project) => ({
	...project,
	url: `${origin}/projects/${project.id}`,
});

const list = defineCommand({
	summary: "List the projects you can see",
	flags: { ...listFlags, ...jsonFlag, ...serverFlags },
	async run(ctx, values) {
		const limit = listLimit(values);
		const { session, client } = await connect(ctx, values);
		const found = await collectPages(
			(opts) => client.listProjects(opts),
			limit,
		);
		if (values.json)
			printJSON(
				ctx,
				found.items.map((project) => withURL(session.origin, project)),
			);
		else
			printTable(
				ctx,
				[
					{ header: "PREFIX", value: (project) => project.task_id_prefix },
					{ header: "NAME", value: (project) => project.name, flexible: true },
					{ header: "ID", value: (project) => project.id },
				],
				found.items,
			);
		reportExtent(ctx, found, "projects");
	},
});

const view = defineCommand({
	summary: "Show a project (default: the one commands use)",
	args: ["[project]"],
	flags: { ...jsonFlag, ...serverFlags },
	async run(ctx, values, [ref]) {
		const { session, project } = await openProject(ctx, {
			...values,
			project: ref,
		});
		const shown = withURL(session.origin, project);
		if (values.json) return printJSON(ctx, shown);
		printFields(ctx, [
			["Name", shown.name],
			["Prefix", shown.task_id_prefix],
			["Description", shown.description],
			["ID", shown.id],
			["URL", shown.url],
		]);
	},
});

const use = defineCommand({
	summary: "Save the project that commands use without -p",
	args: ["<project>"],
	flags: serverFlags,
	async run(ctx, values, [ref]) {
		const { session, client } = await connect(ctx, values);
		const project = await resolveProject(client, ref);
		const config = await loadConfig(ctx.env);
		const host = savedHost(config, session.origin);
		if (!host)
			throw new CliError(
				`The default project is saved with your sign-in, and you have none for ${session.origin}. Run paca auth login, or set PACA_PROJECT_ID.`,
			);
		host.project = project.id;
		await saveConfig(ctx.env, config);
		printError(ctx, `Commands on ${session.origin} now use ${project.name}.`);
		if (ctx.env.PACA_PROJECT_ID)
			printError(
				ctx,
				"Note: PACA_PROJECT_ID is set in the environment and is used instead.",
			);
	},
});

export const project = { list, view, use };
