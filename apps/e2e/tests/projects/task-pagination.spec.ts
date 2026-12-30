// spec: features/projects/task-pagination.feature
// seed: tests/seed.spec.ts

import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	createProject,
	newRunId,
} from "../helpers/e2e-api";
import { createTask, errorCode, listTasks } from "../helpers/iam";

test("task lists reject a truncated cursor and the original still works", async ({
	request,
}) => {
	await authRequest(request);
	const projectId = await createProject(request, `E2E_CURSOR_${newRunId()}`);
	try {
		const one = await createTask(request, projectId, "First task");
		const two = await createTask(request, projectId, "Second task");
		const first = await listTasks(request, projectId, "page_size=1");
		expect(first.ids).toHaveLength(1);
		if (!first.nextCursor) throw new Error("Expected a second page");

		// A copied cursor can lose its last character, including a trailing "=".
		const cursor = first.nextCursor.slice(0, -1);
		for (const path of [`/projects/${projectId}/tasks`, "/users/me/tasks"]) {
			const response = await request.get(`${API_URL}${path}`, {
				params: { page_size: 1, cursor },
			});
			expect(response.status(), path).toBe(400);
			expect(await errorCode(response), path).toBe("BAD_REQUEST");
		}

		const second = await listTasks(
			request,
			projectId,
			`page_size=1&cursor=${encodeURIComponent(first.nextCursor)}`,
		);
		expect([...first.ids, ...second.ids].sort()).toEqual([one, two].sort());
	} finally {
		await request.delete(`${API_URL}/projects/${projectId}`);
	}
});
