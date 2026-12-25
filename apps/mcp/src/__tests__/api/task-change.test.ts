import { expect, it, vi } from "vitest";
import type { PacaAPIClient } from "../../api/client.js";
import { PacaAPIError } from "../../api/request.js";
import { changeTask } from "../../api/task-change.js";
import type { Task } from "../../types/index.js";

it("waits before each retry of a write that collided", async () => {
	const steps: string[] = [];
	const task = { id: "t", project_id: "p", version: 1 } as Task;
	const client = {
		updateTask: vi.fn(async () => {
			steps.push("write");
			throw new PacaAPIError("changed", 412);
		}),
		getTask: vi.fn(async () => {
			steps.push("read");
			return task;
		}),
	} as unknown as PacaAPIClient;
	const wait = vi.fn(async () => {
		steps.push("wait");
	});
	await expect(changeTask(client, task, () => ({}), wait)).rejects.toThrow(
		"changed",
	);
	const retry = ["wait", "read", "write"];
	expect(steps).toEqual(["write", ...retry, ...retry, ...retry]);
});
