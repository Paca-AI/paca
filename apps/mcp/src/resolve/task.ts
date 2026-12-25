import type { PacaAPIClient } from "../api/client.js";
import { PacaAPIError } from "../api/request.js";
import type { Project, Task } from "../types/index.js";
import { isUUID } from "./match.js";

/** "ABC-12", or "#12" in a project without a prefix. */
export function taskKey(
	project: Pick<Project, "task_id_prefix">,
	taskNumber: number,
): string {
	return project.task_id_prefix
		? `${project.task_id_prefix}-${taskNumber}`
		: `#${taskNumber}`;
}

/**
 * Finds a task by its key ("ABC-12"), its number ("12", "#12") or its ID.
 *
 * @param openProject - Asked for the project only when `ref` does not name it
 */
export async function resolveTask(
	client: PacaAPIClient,
	ref: string,
	openProject: () => Promise<Project>,
): Promise<{ task: Task; key: string }> {
	const prefix = /^([a-z0-9]{1,10})-\d+$/i.exec(ref)?.[1].toUpperCase();
	if (prefix) {
		const key = ref.toUpperCase();
		const task = await found(key, client.getTaskByKey(key));
		return { task, key: `${prefix}-${task.task_number}` };
	}
	const number = /^#?(\d+)$/.exec(ref)?.[1];
	if (!number && !isUUID(ref))
		throw new Error(
			`"${ref}" is not a task. Use a key like ABC-12, or a number or an ID together with the project.`,
		);
	const project = await openProject();
	const task = await found(
		`Task ${ref} in ${project.name}`,
		number
			? client.getTaskByNumber(project.id, Number(number))
			: client.getTask(project.id, ref),
	);
	return { task, key: taskKey(project, task.task_number) };
}

/** The API answers 403 for a task that does not exist, so that nobody can
 *  probe for tasks they may not see. */
async function found(what: string, request: Promise<Task>): Promise<Task> {
	try {
		return await request;
	} catch (err) {
		if (err instanceof PacaAPIError && [403, 404].includes(err.status))
			throw new Error(`${what} not found, or you have no access to it.`);
		throw err;
	}
}
