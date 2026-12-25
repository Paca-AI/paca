import type { PacaAPIClient } from "../../api/client.js";
import type { PacaAPIExtendedClient } from "../../api/extended-client.js";
import {
	collectPages,
	type Page,
	type PageOptions,
} from "../../api/paginate.js";
import type {
	ProjectMember,
	Sprint,
	TaskStatus,
	TaskType,
} from "../../types/index.js";
import { defineCommand } from "../command.js";
import { listFlags, listLimit, reportExtent } from "../list-flags.js";
import { type Column, printJSON, printTable } from "../output.js";
import { jsonFlag, openProject, projectFlags } from "../session.js";
import { formatDate } from "../values.js";

interface Clients {
	client: PacaAPIClient;
	extended: PacaAPIExtendedClient;
}

/** A command that lists something a project has, for use in the flags of the
 *  task commands. */
function listCommand<T>(
	noun: string,
	columns: Column<T>[],
	fetchPage: (
		clients: Clients,
		projectId: string,
		opts: PageOptions,
	) => Promise<Page<T>>,
) {
	return defineCommand({
		summary: `List the ${noun} of a project`,
		flags: { ...projectFlags, ...listFlags, ...jsonFlag },
		async run(ctx, values) {
			const limit = listLimit(values);
			const { project, ...clients } = await openProject(ctx, values);
			const found = await collectPages(
				(opts) => fetchPage(clients, project.id, opts),
				limit,
			);
			if (values.json) printJSON(ctx, found.items);
			else printTable(ctx, columns, found.items);
			reportExtent(ctx, found, noun);
		},
	});
}

/** The endpoint returns the whole list at once. */
const onePage = <T>(items: T[]): Page<T> => ({ items, nextCursor: null });

export const lists = {
	status: {
		list: listCommand<TaskStatus>(
			"statuses",
			[
				{ header: "NAME", value: (status) => status.name },
				{ header: "CATEGORY", value: (status) => status.category },
				{ header: "ID", value: (status) => status.id },
			],
			async ({ extended }, projectId) =>
				onePage(await extended.listTaskStatuses(projectId)),
		),
	},
	type: {
		list: listCommand<TaskType>(
			"task types",
			[
				{ header: "NAME", value: (type) => type.name },
				{ header: "ID", value: (type) => type.id },
			],
			async ({ extended }, projectId) =>
				onePage(await extended.listTaskTypes(projectId)),
		),
	},
	sprint: {
		list: listCommand<Sprint>(
			"sprints",
			[
				{ header: "NAME", value: (sprint) => sprint.name, flexible: true },
				{ header: "STATUS", value: (sprint) => sprint.status },
				{ header: "START", value: (sprint) => formatDate(sprint.start_date) },
				{ header: "END", value: (sprint) => formatDate(sprint.end_date) },
				{ header: "ID", value: (sprint) => sprint.id },
			],
			({ client }, projectId, opts) => client.listSprints(projectId, opts),
		),
	},
	member: {
		list: listCommand<ProjectMember>(
			"members",
			[
				{ header: "USERNAME", value: (member) => member.username },
				{ header: "NAME", value: (member) => member.full_name, flexible: true },
				{ header: "KIND", value: (member) => member.member_type ?? "" },
				{ header: "ID", value: (member) => member.id },
			],
			({ extended }, projectId, opts) =>
				extended.listProjectMembers(projectId, opts),
		),
	},
};
