// spec: features/initiatives/initiatives-rules.feature
// seed: tests/seed.spec.ts

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithPassword,
	newRunId,
} from "../helpers/e2e-api";
import {
	cleanupInitiativesByPrefix,
	createInitiative,
	createTaskWith,
	doneStatusId,
	getInitiative,
	linkTask,
} from "../helpers/initiatives";

const PREFIX = "E2E_INITRULE_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;
const UNKNOWN = "00000000-0000-4000-8000-000000000000";

async function cleanup(request: APIRequestContext) {
	await cleanupInitiativesByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request }) => {
	await authRequest(request);
	await cleanup(request);
});

test.afterEach(async ({ request }) => {
	await authRequest(request);
	await cleanup(request);
});

const work = async (request: APIRequestContext, id: string) => {
	const { total, done } = (await getInitiative(request, id)).work;
	return { total, done };
};

test.describe("Fields", () => {
	test("Invalid fields are refused and nothing is created", async ({
		request,
	}) => {
		const title = name("BAD");
		const cases: Array<[Record<string, unknown>, string]> = [
			[{ title: "   " }, "INITIATIVE_TITLE_INVALID"],
			[{ title: "x".repeat(256) }, "INITIATIVE_TITLE_INVALID"],
			[{ title, status: "done" }, "INITIATIVE_STATUS_INVALID"],
			[{ title, owner_id: UNKNOWN }, "BAD_REQUEST"],
			[{ title, metric: { name: "n".repeat(121) } }, "BAD_REQUEST"],
			[{ title, metric: { unit: "u".repeat(25) } }, "BAD_REQUEST"],
		];
		for (const [data, code] of cases) {
			const response = await request.post(`${API_URL}/initiatives`, { data });
			expect(response.status(), code).toBe(400);
			expect((await response.json()).error_code).toBe(code);
		}
		const list = await request.get(`${API_URL}/initiatives?page_size=100`);
		const titles = (await list.json()).data.items.map(
			(i: { title: string }) => i.title,
		);
		expect(titles).not.toContain(title);
	});

	test("A change keeps what it does not name and null clears", async ({
		request,
	}) => {
		const me = await request.get(`${API_URL}/users/me`);
		const id = await createInitiative(request, {
			title: name("PATCH"),
			status: "active",
			importance: 70,
			owner_id: (await me.json()).data.id,
			start_date: "2027-01-10",
			target_date: "2027-02-10",
			metric: { name: "Signups", baseline: 0, current: 1, target: 10 },
		});
		const url = `${API_URL}/initiatives/${id}`;

		// A date is checked against the one already stored.
		const reversed = await request.patch(url, {
			data: { target_date: "2027-01-01" },
		});
		expect(reversed.status()).toBe(400);
		expect((await getInitiative(request, id)).target_date).toBe("2027-02-10");

		await request.patch(url, { data: { title: name("PATCHED") } });
		expect(await getInitiative(request, id)).toMatchObject({
			title: name("PATCHED"),
			status: "active",
			importance: 70,
			start_date: "2027-01-10",
			metric: { name: "Signups", current: 1 },
		});

		const cleared = await request.patch(url, {
			data: {
				owner_id: null,
				start_date: null,
				target_date: null,
				metric: null,
			},
		});
		expect(cleared.status()).toBe(200);
		expect(await getInitiative(request, id)).toMatchObject({
			owner: null,
			start_date: null,
			target_date: null,
			metric: { name: null, baseline: null, current: null, progress: null },
		});
	});

	test("Progress follows the direction of the metric", async ({ request }) => {
		const id = await createInitiative(request, {
			title: name("FALLING"),
			// Lower is better: from 40 down to 10.
			metric: { baseline: 40, target: 10, current: 25 },
		});
		const progressAt = async (current: number) => {
			await request.patch(`${API_URL}/initiatives/${id}`, {
				data: { metric: { current } },
			});
			return (await getInitiative(request, id)).metric.progress;
		};
		expect((await getInitiative(request, id)).metric.progress).toBe(0.5);
		expect(await progressAt(4)).toBe(1.2);
		expect(await progressAt(55)).toBe(-0.5);

		await request.patch(`${API_URL}/initiatives/${id}`, {
			data: { metric: { target: 40 } },
		});
		expect((await getInitiative(request, id)).metric.progress).toBeNull();
	});

	test("The owner's account going away does not block other edits", async ({
		request,
		playwright,
	}) => {
		const userId = await createUserWithPassword(request, playwright, {
			username: name("GONE"),
			fullName: name("GONE"),
		});
		const id = await createInitiative(request, {
			title: name("ORPHAN"),
			owner_id: userId,
		});
		const removed = await request.delete(`${API_URL}/admin/users/${userId}`);
		expect(removed.ok()).toBeTruthy();

		const renamed = await request.patch(`${API_URL}/initiatives/${id}`, {
			data: { title: name("STILL_EDITABLE") },
		});
		expect(renamed.status()).toBe(200);
	});

	test("Pages of the list and of the linked tasks do not repeat or skip", async ({
		request,
		playwright,
	}) => {
		const owner = await createUserWithPassword(request, playwright, {
			username: name("PAGER"),
			fullName: name("PAGER"),
		});
		const created: string[] = [];
		for (let i = 1; i <= 5; i++) {
			created.push(
				await createInitiative(request, {
					title: name(`PAGE${i}`),
					owner_id: owner,
				}),
			);
		}
		const walk = async (path: string) => {
			const ids: string[] = [];
			let cursor = "";
			let pages = 0;
			do {
				const response = await request.get(
					`${API_URL}${path}${cursor ? `&cursor=${encodeURIComponent(cursor)}` : ""}`,
				);
				expect(response.status()).toBe(200);
				const data = (await response.json()).data;
				ids.push(...data.items.map((i: { id: string }) => i.id));
				cursor = data.next_cursor ?? "";
				pages++;
			} while (cursor && pages < 10);
			return { ids, pages };
		};
		// Filtering by a fresh owner keeps other tests' initiatives out; newest first.
		expect(await walk(`/initiatives?owner_id=${owner}&page_size=2`)).toEqual({
			ids: [...created].reverse(),
			pages: 3,
		});

		const project = await createProject(request, name("PAGES"));
		const tasks: string[] = [];
		for (let i = 1; i <= 3; i++) {
			const task = await createTaskWith(request, project, {
				title: name(`T${i}`),
			});
			await linkTask(request, created[0], project, task.id);
			tasks.push(task.id);
		}
		expect(
			await walk(`/initiatives/${created[0]}/tasks?page_size=1`),
		).toMatchObject({ ids: tasks });

		const bad = await request.get(`${API_URL}/initiatives?cursor=not-a-cursor`);
		expect(bad.status()).toBe(400);
	});
});

test.describe("Linked work", () => {
	let project: string;
	let id: string;

	test.beforeEach(async ({ request }) => {
		project = await createProject(request, name("P"));
		id = await createInitiative(request, { title: name("COUNT") });
	});

	test("A task reached twice is counted once", async ({ request }) => {
		const epic = await createTaskWith(request, project, { title: name("E") });
		const story = await createTaskWith(request, project, {
			title: name("S"),
			parent_task_id: epic.id,
		});
		await linkTask(request, id, project, epic.id);
		await linkTask(request, id, project, story.id);
		await linkTask(request, id, project, story.id);
		expect(await work(request, id)).toEqual({ total: 1, done: 0 });

		// Unlinking the story leaves it counted through its epic.
		const unlinked = await request.delete(
			`${API_URL}/initiatives/${id}/tasks/${story.id}`,
		);
		expect(unlinked.status()).toBe(204);
		expect(await work(request, id)).toEqual({ total: 1, done: 0 });
	});

	test("Counts follow what happens to the tasks in their project", async ({
		request,
	}) => {
		const task = await createTaskWith(request, project, { title: name("T") });
		await linkTask(request, id, project, task.id);
		const tasks = `${API_URL}/projects/${project}/tasks`;

		const finished = await request.patch(`${tasks}/${task.id}`, {
			data: { status_id: await doneStatusId(request, project) },
		});
		expect(finished.status()).toBe(200);
		expect(await work(request, id)).toEqual({ total: 1, done: 1 });
		// Finishing the work does not finish the initiative.
		expect((await getInitiative(request, id)).status).toBe("proposed");

		// With subtasks the task is no longer a leaf: they are counted instead.
		const children = [];
		for (const label of ["A", "B"]) {
			children.push(
				await createTaskWith(request, project, {
					title: name(label),
					parent_task_id: task.id,
				}),
			);
		}
		expect(await work(request, id)).toEqual({ total: 2, done: 0 });

		await request.delete(`${tasks}/${children[0].id}`);
		expect(await work(request, id)).toEqual({ total: 1, done: 0 });

		await request.delete(`${tasks}/${task.id}`);
		expect((await getInitiative(request, id)).work.total).toBe(0);
	});

	test("A deleted project drops out of the initiative", async ({ request }) => {
		const task = await createTaskWith(request, project, { title: name("T") });
		await linkTask(request, id, project, task.id);

		await request.delete(`${API_URL}/projects/${project}`);

		const { work: after } = await getInitiative(request, id);
		expect(after).toMatchObject({ total: 0, projects: [], partial: false });
	});

	test("A project can take part before any of its tasks does", async ({
		request,
	}) => {
		const url = `${API_URL}/initiatives/${id}/projects/${project}`;
		expect((await request.put(url)).status()).toBe(204);
		expect((await request.put(url)).status()).toBe(204);

		const { work: after } = await getInitiative(request, id);
		expect(after.projects).toMatchObject([
			{ project_id: project, total: 0, done: 0 },
		]);
	});

	test("A link to something that is not there is refused", async ({
		request,
	}) => {
		const elsewhere = await createProject(request, name("ELSE"));
		const task = await createTaskWith(request, project, { title: name("T") });
		const put = (path: string) => request.put(`${API_URL}/initiatives/${path}`);

		// The task is not in the project the path names.
		expect(
			(await put(`${id}/projects/${elsewhere}/tasks/${task.id}`)).status(),
		).toBe(404);
		expect(
			(await put(`${id}/projects/${project}/tasks/${UNKNOWN}`)).status(),
		).toBe(404);
		expect(
			(await put(`${UNKNOWN}/projects/${project}/tasks/${task.id}`)).status(),
		).toBe(404);
		expect((await getInitiative(request, id)).work.projects).toEqual([]);
	});
});
