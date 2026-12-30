// spec: features/initiatives/initiatives.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithPassword,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import {
	cleanupInitiativesByPrefix,
	createInitiative,
	createTaskWith,
	doneStatusId,
	getInitiative,
	linkTask,
	listInitiatives,
	type SeededTask,
} from "../helpers/initiatives";

const PREFIX = "E2E_INIT_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await cleanupInitiativesByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	await context.clearCookies();
});

test.afterEach(async ({ request }) => {
	await authRequest(request);
	await cleanup(request);
});

async function openInitiative(page: Page, id: string, title: string) {
	await page.goto(`${BASE_URL}/initiatives/${id}`);
	await expect(
		page.getByRole("heading", { level: 1, name: title }),
	).toBeVisible();
}

/** Waits for the save a UI action triggers. */
async function saved(page: Page, id: string, action: () => Promise<unknown>) {
	const response = page.waitForResponse(
		(r) =>
			r.url().endsWith(`/api/v1/initiatives/${id}`) &&
			r.request().method() === "PATCH",
	);
	await action();
	expect((await response).status()).toBe(200);
}

test.describe("Creating and editing", () => {
	test("Creating an initiative from the list", async ({ page, request }) => {
		const title = name("CREATE");
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives`);
		await page.getByRole("button", { name: "New initiative" }).first().click();

		const dialog = page.getByRole("dialog");
		await dialog.getByRole("textbox", { name: "Title" }).fill(title);
		await dialog
			.getByRole("textbox", { name: "Metric", exact: true })
			.fill("Reply rate");
		await dialog.getByRole("textbox", { name: "Unit" }).fill("%");
		await dialog.getByRole("spinbutton", { name: "Baseline" }).fill("10");
		await dialog.getByRole("spinbutton", { name: "Current" }).fill("15");
		await dialog.getByRole("spinbutton", { name: "Target" }).fill("20");
		await dialog.getByRole("button", { name: "Create initiative" }).click();

		await expect(page).toHaveURL(/\/initiatives\/[0-9a-f-]{36}$/);
		await expect(
			page.getByRole("heading", { level: 1, name: title }),
		).toBeVisible();
		await expect(page.getByText("50% of the way")).toBeVisible();

		const stored = (await listInitiatives(request)).find(
			(i) => i.title === title,
		);
		expect(stored?.status).toBe("proposed");
		expect(stored?.metric.progress).toBe(0.5);
	});

	test("Every field is edited on the page", async ({
		page,
		request,
		playwright,
	}) => {
		const owner = name("OWNER");
		await createUserWithPassword(request, playwright, {
			username: owner,
			fullName: owner,
		});
		const id = await createInitiative(request, { title: name("EDIT") });
		const title = name("RENAMED");

		await signIn(page);
		await openInitiative(page, id, name("EDIT"));

		await test.step("title", async () => {
			await page.getByRole("button", { name: name("EDIT") }).click();
			const input = page.getByRole("textbox", { name: "Title" });
			await input.fill(title);
			await saved(page, id, () => input.press("Enter"));
		});

		await test.step("status and importance", async () => {
			await page.getByRole("button", { name: "Status" }).click();
			await saved(page, id, () =>
				page.getByRole("menuitem", { name: "Active" }).click(),
			);
			await page.getByRole("button", { name: "Importance" }).click();
			await saved(page, id, () =>
				page.getByRole("menuitem", { name: "High" }).click(),
			);
		});

		await test.step("owner, searched for", async () => {
			await page.getByRole("button", { name: "Owner" }).click();
			await page.getByPlaceholder("Search…").fill(owner);
			await saved(page, id, () =>
				page.getByRole("option", { name: owner }).click(),
			);
		});

		await test.step("dates", async () => {
			await page.getByRole("button", { name: /Start date/ }).click();
			// The calendar opens on this month; pick its 10th and then its 20th.
			const today = new Date();
			const day = (date: number) =>
				new Date(
					today.getFullYear(),
					today.getMonth(),
					date,
				).toLocaleDateString("en-US");
			await page
				.locator(`[data-day="${day(10)}"]`)
				.first()
				.click();
			await saved(page, id, () =>
				page
					.locator(`[data-day="${day(20)}"]`)
					.first()
					.click(),
			);
		});

		await test.step("description", async () => {
			await page.getByRole("button", { name: "Add a description" }).click();
			await page.locator('.bn-editor[contenteditable="true"]').click();
			await page.keyboard.type("Why this matters");
			await saved(page, id, () =>
				page.getByRole("button", { name: "Save" }).click(),
			);
		});

		await test.step("metric and its current value", async () => {
			await page.getByRole("button", { name: "Set a metric" }).click();
			await page
				.getByRole("textbox", { name: "Metric", exact: true })
				.fill("Signups");
			await page.getByRole("spinbutton", { name: "Baseline" }).fill("0");
			await page.getByRole("spinbutton", { name: "Target" }).fill("200");
			await saved(page, id, () =>
				page.getByRole("button", { name: "Save" }).click(),
			);
			// The editor closes once the page has refetched.
			await expect(
				page.getByRole("spinbutton", { name: "Target" }),
			).toBeHidden();
			await page.getByRole("button", { name: "Update value" }).click();
			await page.getByRole("spinbutton", { name: "Current" }).fill("50");
			await saved(page, id, () =>
				page.getByRole("button", { name: "Save" }).click(),
			);
		});

		await page.reload();
		await expect(
			page.getByRole("heading", { level: 1, name: title }),
		).toBeVisible();
		await expect(page.getByText("Why this matters")).toBeVisible();
		await expect(page.getByText("25% of the way")).toBeVisible();
		await expect(page.getByText("Created at")).toBeVisible();

		const stored = await getInitiative(request, id);
		expect(stored.title).toBe(title);
		expect(stored.status).toBe("active");
		expect(stored.importance).toBeGreaterThanOrEqual(50);
		expect(stored.owner?.name).toBe(owner);
		expect(stored.start_date).toMatch(/-10$/);
		expect(stored.target_date).toMatch(/-20$/);
		expect(stored.metric).toMatchObject({
			name: "Signups",
			baseline: 0,
			current: 50,
			target: 200,
		});

		await page.getByRole("button", { name: "More actions" }).click();
		await expect(page.getByRole("menuitem")).toHaveText(["Delete"]);
	});

	test("Deleting an initiative", async ({ page, request }) => {
		const id = await createInitiative(request, { title: name("DELETE") });
		await signIn(page);
		await openInitiative(page, id, name("DELETE"));

		await page.getByRole("button", { name: "More actions" }).click();
		await page.getByRole("menuitem", { name: "Delete" }).click();
		await page
			.getByRole("alertdialog")
			.getByRole("button", { name: "Delete" })
			.click();

		await expect(page).toHaveURL(/\/initiatives$/);
		await expect(page.getByRole("link", { name: name("DELETE") })).toHaveCount(
			0,
		);
		const gone = await request.get(`${API_URL}/initiatives/${id}`);
		expect(gone.status()).toBe(404);
	});

	test("Filtering the list", async ({ page, request }) => {
		const me = await request.get(`${API_URL}/users/me`);
		const adminId = (await me.json()).data.id as string;
		await createInitiative(request, {
			title: name("MINE"),
			status: "active",
			owner_id: adminId,
		});
		await createInitiative(request, { title: name("NOBODYS") });
		const mine = page.getByRole("link", { name: name("MINE") });
		const nobodys = page.getByRole("link", { name: name("NOBODYS") });

		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives?status=proposed`);
		await expect(nobodys).toBeVisible();
		await expect(mine).toHaveCount(0);

		await page.goto(`${BASE_URL}/initiatives?owner=me`);
		await expect(mine).toBeVisible();
		await expect(nobodys).toHaveCount(0);

		// The chips write the same filters.
		await page.goto(`${BASE_URL}/initiatives`);
		await expect(nobodys).toBeVisible();
		await page.getByRole("button", { name: "Status" }).click();
		await page.getByRole("menuitem", { name: "Active" }).click();
		await expect(page).toHaveURL(/status=active/);
		await expect(mine).toBeVisible();
		await expect(nobodys).toHaveCount(0);
	});
});

test.describe("Linked work across projects", () => {
	let web: string;
	let api: string;
	let epic: SeededTask;
	let done: SeededTask;
	let open: SeededTask;
	let other: SeededTask;
	let id: string;

	test.beforeEach(async ({ request }) => {
		web = await createProject(request, name("WEB"));
		api = await createProject(request, name("API"));
		epic = await createTaskWith(request, web, { title: name("EPIC") });
		done = await createTaskWith(request, web, {
			title: name("DONE_STORY"),
			parent_task_id: epic.id,
			status_id: await doneStatusId(request, web),
		});
		open = await createTaskWith(request, web, {
			title: name("OPEN_STORY"),
			parent_task_id: epic.id,
		});
		other = await createTaskWith(request, api, {
			title: name("OTHER"),
			status_id: await doneStatusId(request, api),
		});
		id = await createInitiative(request, { title: name("WORK") });
	});

	test("Linking work from the page", async ({ page, request }) => {
		await signIn(page);
		await openInitiative(page, id, name("WORK"));

		for (const [project, task] of [
			[name("WEB"), epic],
			[name("API"), other],
		] as const) {
			await page
				.getByRole("button", { name: "Add work", exact: true })
				.first()
				.click();
			const dialog = page.getByRole("dialog");
			await dialog.getByRole("combobox", { name: "Choose a project" }).click();
			await page.getByRole("option", { name: project, exact: true }).click();
			await dialog
				.getByRole("searchbox", { name: "Search tasks" })
				.fill(task.title);
			await dialog.getByRole("button", { name: `Link ${task.title}` }).click();
			await expect(
				dialog.getByRole("button", { name: `${task.title} is linked` }),
			).toBeDisabled();
			await page.keyboard.press("Escape");
			await expect(dialog).toBeHidden();
		}

		// Two stories under the epic and the other project's task; two are done.
		await expect(page.getByText("2 of 3 tasks")).toBeVisible();
		const inWeb = page.getByRole("region", { name: name("WEB") });
		const inApi = page.getByRole("region", { name: name("API") });
		await expect(inWeb.getByText("1/2").first()).toBeVisible();
		await expect(inApi.getByRole("link", { name: other.title })).toBeVisible();

		await inWeb
			.getByRole("button", { name: `Subtasks of ${epic.title}` })
			.click();
		await expect(inWeb.getByRole("link", { name: done.title })).toBeVisible();
		await expect(inWeb.getByRole("link", { name: open.title })).toBeVisible();

		const stored = await getInitiative(request, id);
		expect(stored.work).toMatchObject({ total: 3, done: 2, partial: false });
	});

	test("Task details prefer a direct initiative link over an inherited one", async ({
		page,
		request,
	}) => {
		const inherited = await createInitiative(request, {
			title: name("PARENT"),
		});
		await linkTask(request, inherited, web, epic.id);
		await linkTask(request, id, web, epic.id);
		await linkTask(request, id, web, open.id);

		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${web}/tasks/${open.id}`);
		const chips = page.getByRole("list", { name: "Initiatives" });
		await expect(chips.getByRole("link")).toHaveCount(2);
		const direct = chips.getByRole("link", { name: name("WORK"), exact: true });
		await expect(direct).toHaveAttribute("href", `/initiatives/${id}`);
		await expect(
			chips.getByRole("link", { name: `${name("PARENT")} (Inherited)` }),
		).toHaveAttribute("href", `/initiatives/${inherited}`);

		const removed = await request.delete(
			`${API_URL}/initiatives/${id}/tasks/${open.id}`,
		);
		expect(removed.status()).toBe(204);
		await page.reload();
		await expect(chips.getByRole("link")).toHaveCount(2);
		await chips
			.getByRole("link", { name: `${name("WORK")} (Inherited)` })
			.click();
		await expect(page).toHaveURL(`${BASE_URL}/initiatives/${id}`);
		await expect(
			page.getByRole("heading", { level: 1, name: name("WORK") }),
		).toBeVisible();
	});

	test("Unlinking a task and removing a project", async ({ page, request }) => {
		await linkTask(request, id, web, epic.id);
		await linkTask(request, id, api, other.id);
		await signIn(page);
		await openInitiative(page, id, name("WORK"));
		const inWeb = page.getByRole("region", { name: name("WEB") });
		const inApi = page.getByRole("region", { name: name("API") });

		await inApi.getByRole("button", { name: `Unlink ${other.title}` }).click();
		await expect(
			inApi.getByText("Nothing linked from this project yet"),
		).toBeVisible();

		const remove = inWeb.getByRole("button", { name: `Remove ${name("WEB")}` });
		const confirm = page.getByRole("alertdialog");
		await remove.click();
		await confirm.getByRole("button", { name: "Cancel" }).click();
		await expect(inWeb.getByRole("link", { name: epic.title })).toBeVisible();
		expect((await getInitiative(request, id)).work.total).toBe(2);

		await remove.click();
		const removal = page.waitForResponse(
			(r) =>
				r.url().endsWith(`/initiatives/${id}/projects/${web}`) &&
				r.request().method() === "DELETE",
		);
		await confirm.getByRole("button", { name: "Remove" }).click();
		expect((await removal).status()).toBe(204);
		// The open dialog hides the page from role queries, so wait for it first.
		await expect(confirm).toBeHidden();
		await expect(inWeb).toHaveCount(0);

		const stored = await getInitiative(request, id);
		expect(stored.work.projects.map((p) => p.project_id)).toEqual([api]);
		expect(stored.work.total).toBe(0);
		const kept = await request.get(
			`${API_URL}/projects/${web}/tasks/${epic.id}`,
		);
		expect(kept.status()).toBe(200);
	});
});

test.describe("Timelines", () => {
	/** A day of the current month, as tasks store dates. */
	const day = (date: number) => {
		const now = new Date();
		const month = String(now.getUTCMonth() + 1).padStart(2, "0");
		return `${now.getUTCFullYear()}-${month}-${String(date).padStart(2, "0")}T00:00:00Z`;
	};

	test("Dragging a linked task saves it in its own project", async ({
		page,
		request,
	}) => {
		test.skip(
			test.info().project.name.startsWith("mobile"),
			"bars are dragged with a mouse",
		);
		const web = await createProject(request, name("TLWEB"));
		const api = await createProject(request, name("TLAPI"));
		// The chart opens centred on today, so the bars start there. A fixed
		// day of the month can sit under the sticky task column, where the
		// press lands on the title and opens the task instead of dragging.
		const fromToday = (days: number) => {
			const date = new Date(Date.now() + days * 86_400_000);
			return `${date.toISOString().slice(0, 10)}T00:00:00Z`;
		};
		const dates = { start_date: fromToday(0), due_date: fromToday(4) };
		const moved = await createTaskWith(request, web, {
			title: name("MOVED"),
			...dates,
		});
		const still = await createTaskWith(request, api, {
			title: name("STILL"),
			...dates,
		});
		const id = await createInitiative(request, { title: name("GANTT") });
		await linkTask(request, id, web, moved.id);
		await linkTask(request, id, api, still.id);

		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives/${id}?view=timeline`);
		const bar = page.locator(`[data-gantt-bar="${moved.id}"]`);
		await expect(page.locator(`[data-gantt-bar="${still.id}"]`)).toBeVisible();
		await bar.scrollIntoViewIfNeeded();
		const box = await bar.boundingBox();
		if (!box) throw new Error("the bar has no box");

		const save = page.waitForResponse(
			(r) =>
				r.url().endsWith(`/projects/${web}/tasks/${moved.id}`) &&
				r.request().method() === "PATCH",
		);
		await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
		await page.mouse.down();
		await page.mouse.move(box.x + box.width / 2 + 150, box.y + box.height / 2, {
			steps: 10,
		});
		await page.mouse.up();
		expect((await save).status()).toBe(200);

		const startOf = async (projectId: string, taskId: string) => {
			const response = await request.get(
				`${API_URL}/projects/${projectId}/tasks/${taskId}`,
			);
			return (await response.json()).data.start_date as string;
		};
		expect(Date.parse(await startOf(web, moved.id))).toBeGreaterThan(
			Date.parse(dates.start_date),
		);
		expect(Date.parse(await startOf(api, still.id))).toBe(
			Date.parse(dates.start_date),
		);
	});

	test("The portfolio timeline shows each initiative as a bar", async ({
		page,
		request,
	}) => {
		const id = await createInitiative(request, {
			title: name("PORTFOLIO"),
			start_date: day(5).slice(0, 10),
			target_date: day(25).slice(0, 10),
		});
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives`);
		await page.getByRole("button", { name: "Timeline" }).click();
		await expect(page).toHaveURL(/view=timeline/);
		await expect(page.locator(`[data-gantt-bar="${id}"]`)).toBeVisible();
	});
});
