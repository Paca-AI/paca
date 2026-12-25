import type { Task, TaskStatus, TaskType } from "../types/index.js";

export function taskURL(origin: string, task: Task): string {
	return `${origin}/projects/${task.project_id}/tasks/${task.id}`;
}

/** A task as --json prints it: the API's object and what people need with it. */
export function describeTask(
	origin: string,
	task: Task,
	key: string,
	{ statuses, types }: { statuses: TaskStatus[]; types: TaskType[] },
) {
	const name = (items: { id: string; name: string }[], id?: string | null) =>
		items.find((item) => item.id === id)?.name ?? null;
	return {
		...task,
		key,
		url: taskURL(origin, task),
		status_name: name(statuses, task.status_id),
		type_name: name(types, task.task_type_id),
	};
}
