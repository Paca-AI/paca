import type { Task, UpdateTaskInput } from "../types/index.js";
import type { PacaAPIClient } from "./client.js";
import { PacaAPIError } from "./request.js";

const RETRIES = 3;

/** Up to a quarter of a second, at random: scripts that collided once would
 *  otherwise retry in step and collide again. */
const pause = () =>
	new Promise<void>((done) => setTimeout(done, Math.random() * 250));

/**
 * Updates a task with a change worked out from its present state, such as one
 * more tag. The write only goes through if nobody changed the task in between;
 * otherwise the task is read again and `change` runs on the new state. After
 * three retries the 412 is thrown.
 */
export async function changeTask(
	client: PacaAPIClient,
	task: Task,
	change: (task: Task) => UpdateTaskInput,
	wait = pause,
): Promise<Task> {
	let current = task;
	for (let retry = 0; ; retry++) {
		try {
			return await client.updateTask(
				task.project_id,
				task.id,
				change(current),
				{ ifMatch: current.version },
			);
		} catch (err) {
			const conflict = err instanceof PacaAPIError && err.status === 412;
			if (!conflict || retry === RETRIES) throw err;
			await wait();
			current = await client.getTask(task.project_id, task.id);
		}
	}
}
