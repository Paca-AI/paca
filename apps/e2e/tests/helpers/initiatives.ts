import { type APIRequestContext, expect } from "@playwright/test";
import { API_URL, authRequest } from "./e2e-api";

export interface ApiInitiative {
	id: string;
	title: string;
	status: string;
	importance: number;
	owner: { id: string; name: string } | null;
	start_date: string | null;
	target_date: string | null;
	description?: unknown[] | null;
	metric: {
		name: string | null;
		unit: string | null;
		baseline: number | null;
		target: number | null;
		current: number | null;
		progress: number | null;
	};
	work: {
		total: number;
		done: number;
		partial: boolean;
		projects: Array<{ project_id: string; total: number; done: number }>;
	};
}

export async function createInitiative(
	request: APIRequestContext,
	data: Record<string, unknown> & { title: string },
): Promise<string> {
	const response = await request.post(`${API_URL}/initiatives`, { data });
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data.id as string;
}

export async function getInitiative(
	request: APIRequestContext,
	id: string,
): Promise<ApiInitiative> {
	const response = await request.get(`${API_URL}/initiatives/${id}`);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data as ApiInitiative;
}

/** Every initiative the caller is shown, following the cursor. */
export async function listInitiatives(
	request: APIRequestContext,
): Promise<ApiInitiative[]> {
	const all: ApiInitiative[] = [];
	let cursor = "";
	do {
		const response = await request.get(
			`${API_URL}/initiatives?page_size=100${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
		);
		expect(response.status()).toBe(200);
		const data = (await response.json()).data;
		all.push(...data.items);
		cursor = data.next_cursor ?? "";
	} while (cursor);
	return all;
}

export async function linkTask(
	request: APIRequestContext,
	initiativeId: string,
	projectId: string,
	taskId: string,
): Promise<void> {
	const response = await request.put(
		`${API_URL}/initiatives/${initiativeId}/projects/${projectId}/tasks/${taskId}`,
	);
	expect(response.status()).toBe(204);
}

/** Initiatives belong to no project, so deleting projects leaves them behind. */
export async function cleanupInitiativesByPrefix(
	request: APIRequestContext,
	prefix: string,
): Promise<void> {
	await authRequest(request);
	const mine = (await listInitiatives(request)).filter((i) =>
		i.title.startsWith(prefix),
	);
	await Promise.all(
		mine.map((i) => request.delete(`${API_URL}/initiatives/${i.id}`)),
	);
}

export interface SeededTask {
	id: string;
	title: string;
}

export async function createTaskWith(
	request: APIRequestContext,
	projectId: string,
	data: Record<string, unknown> & { title: string },
): Promise<SeededTask> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/tasks`,
		{ data },
	);
	expect(response.ok(), await response.text()).toBeTruthy();
	return { id: (await response.json()).data.id as string, title: data.title };
}

/** The id of a project's first status in the "done" category. */
export async function doneStatusId(
	request: APIRequestContext,
	projectId: string,
): Promise<string> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/task-statuses`,
	);
	expect(response.ok()).toBeTruthy();
	const data = (await response.json()).data;
	const statuses: Array<{ id: string; category: string }> = data.items ?? data;
	const done = statuses.find((s) => s.category === "done");
	expect(done, "the project has a done status").toBeTruthy();
	return done?.id ?? "";
}
