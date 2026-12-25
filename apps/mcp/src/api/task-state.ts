import type { Task, TaskFilters, TaskStatus } from "../types/index.js";
import type { PacaAPIClient } from "./client.js";
import { type Collected, collectPages } from "./paginate.js";

export const TASK_STATES = ["open", "closed", "all"] as const;
export type TaskState = (typeof TASK_STATES)[number];

/**
 * Lists tasks by state. A task is closed when its status is in the "done"
 * category and open otherwise, also when it has no status. The API has no
 * filter for "these statuses or none", so open tasks take two requests; the
 * ones without a status come last.
 */
export async function listTasksByState(
	client: PacaAPIClient,
	projectId: string,
	state: TaskState,
	statuses: TaskStatus[],
	options: TaskFilters & { include?: "assignees"[] },
	limit: number,
): Promise<Collected<Task>> {
	const list = (filters: TaskFilters, max: number) =>
		collectPages(
			(opts) =>
				client.listTasks(projectId, { ...options, ...filters, ...opts }),
			max,
		);
	const listStatuses = (closed: boolean): Promise<Collected<Task>> => {
		const statusIds = statuses
			.filter((status) => (status.category === "done") === closed)
			.map((status) => status.id);
		// An empty list would mean no filter at all.
		return statusIds.length > 0
			? list({ statusIds }, limit)
			: Promise.resolve({ items: [], more: false, total: 0 });
	};

	if (state === "all") return list({}, limit);
	if (state === "closed") return listStatuses(true);
	const open = await listStatuses(false);
	const room = limit - open.items.length;
	// With no room left, one row still tells whether there are more.
	const rest = await list({ withoutStatus: true }, Math.max(room, 1));
	return {
		items: [...open.items, ...rest.items].slice(0, limit),
		more: open.more || rest.more || rest.items.length > room,
		total:
			open.total === undefined || rest.total === undefined
				? undefined
				: open.total + rest.total,
	};
}
