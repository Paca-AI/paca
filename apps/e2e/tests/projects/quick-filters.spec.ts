// spec: features/projects/quick-filters.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	expect,
	type Locator,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_QF_";
const RUN_ID = newRunId();

// ─── API helpers ──────────────────────────────────────────────────────────────

interface ViewConfig {
	quick_filters?: string[];
	[key: string]: unknown;
}

interface InteractionView {
	id: string;
	config: ViewConfig;
	shared_config: ViewConfig;
	is_personalized: boolean;
}

async function postJson<T>(
	request: APIRequestContext,
	path: string,
	data: unknown,
): Promise<T> {
	const response = await request.post(`${API_URL}${path}`, { data });
	expect(response.ok(), `${path}: ${await response.text()}`).toBeTruthy();
	return (await response.json()).data as T;
}

async function createCustomField(
	request: APIRequestContext,
	projectId: string,
	field: { name: string; type: string; options?: string[] },
): Promise<void> {
	await postJson(request, `/projects/${projectId}/custom-fields`, {
		display_name: field.name,
		field_key: field.name.toLowerCase(),
		field_type: field.type,
		options: field.options ?? [],
		is_required: false,
	});
}

async function createTask(
	request: APIRequestContext,
	projectId: string,
	payload: Record<string, unknown>,
): Promise<{ id: string }> {
	return postJson(request, `/projects/${projectId}/tasks`, payload);
}

async function epicTypeId(
	request: APIRequestContext,
	projectId: string,
): Promise<string> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/task-types`,
	);
	const types = (await response.json()).data.items as {
		id: string;
		name: string;
	}[];
	const epic = types.find((type) => type.name === "Epic");
	expect(epic).toBeTruthy();
	return (epic as { id: string }).id;
}

async function backlogView(
	request: APIRequestContext,
	projectId: string,
): Promise<InteractionView> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/views?context=backlog`,
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.items[0] as InteractionView;
}

async function savePersonalConfig(
	request: APIRequestContext,
	projectId: string,
	viewId: string,
	config: ViewConfig,
): Promise<void> {
	const response = await request.put(
		`${API_URL}/projects/${projectId}/views/${viewId}/config`,
		{ data: { config } },
	);
	expect(response.ok(), await response.text()).toBeTruthy();
}

async function clearPersonalConfig(
	request: APIRequestContext,
	projectId: string,
	viewId: string,
): Promise<void> {
	await request.delete(
		`${API_URL}/projects/${projectId}/views/${viewId}/config`,
	);
}

// ─── Page helpers ─────────────────────────────────────────────────────────────

const backlogUrl = (projectId: string, search = "") =>
	`${BASE_URL}/projects/${projectId}/interactions/backlog${search}`;

const gotoBacklog = async (page: Page, projectId: string, search = "") => {
	await page.goto(backlogUrl(projectId, search));
	await expect(
		page.getByRole("heading", { name: "Product Backlog" }),
	).toBeVisible({ timeout: 30_000 });
};

/** The quick filter bar: a <fieldset> whose <legend> is "Quick filters". */
const bar = (page: Page): Locator =>
	page.getByRole("group", { name: "Quick filters" });
const barButton = (page: Page, name: string | RegExp): Locator =>
	bar(page).getByRole("button", { name });
const option = (page: Page, name: string): Locator =>
	page.getByRole("option", { name, exact: true });
const taskRow = (page: Page, title: string): Locator =>
	page.getByText(title, { exact: true });

const openSettings = async (page: Page) => {
	await page
		.getByRole("button", { name: "View settings", exact: true })
		.click();
	await expect(page.getByText("View settings", { exact: true })).toBeVisible();
};

const openQuickFiltersTab = async (page: Page) => {
	await page.getByRole("tab", { name: /^Quick filters/ }).click();
	await expect(
		page.getByRole("tab", { name: /^Quick filters/ }),
	).toHaveAttribute("aria-selected", "true");
};

const fieldCheckbox = (page: Page, label: string): Locator =>
	page
		.getByRole("tabpanel")
		.getByRole("checkbox", { name: label, exact: true });

/** Resolves once the list shows exactly the given tasks, out of the three seeded. */
async function expectListed(
	page: Page,
	listed: string[],
	all: string[],
): Promise<void> {
	for (const title of all) {
		if (listed.includes(title))
			await expect(taskRow(page, title)).toBeVisible();
		else await expect(taskRow(page, title)).toHaveCount(0);
	}
}

// ─── Seed ─────────────────────────────────────────────────────────────────────

interface Seed {
	projectId: string;
	viewId: string;
	titles: { a: string; b: string; c: string };
}

/**
 * A project whose backlog holds three tasks that differ on every filterable
 * field, so each filter leaves exactly one of them:
 *   A  Critical · tag "urgent" · 8 points · due 2026-03-10 · Component Backend  · Review 2026-03-12
 *   B  Low      · tag "later"  · 2 points · due 2026-06-10 · Component Frontend · Review 2026-06-12
 *   C  None     · no tag · no points · no due date · Notes "api gateway"
 */
async function seedProject(
	request: APIRequestContext,
	label: string,
): Promise<Seed> {
	await authRequest(request);
	const projectId = await createProject(request, `${PREFIX}${label}_${RUN_ID}`);
	await createCustomField(request, projectId, {
		name: "Component",
		type: "select",
		options: ["Frontend", "Backend"],
	});
	await createCustomField(request, projectId, { name: "Notes", type: "text" });
	await createCustomField(request, projectId, { name: "Review", type: "date" });
	const titles = {
		a: `QF_A_${RUN_ID}`,
		b: `QF_B_${RUN_ID}`,
		c: `QF_C_${RUN_ID}`,
	};
	await createTask(request, projectId, {
		title: titles.a,
		importance: 150,
		tags: ["urgent"],
		story_points: 8,
		due_date: "2026-03-10T00:00:00Z",
		// The value the task page's date picker saves.
		custom_fields: { component: "Backend", review: "2026-03-12T00:00:00Z" },
	});
	await createTask(request, projectId, {
		title: titles.b,
		importance: 10,
		tags: ["later"],
		story_points: 2,
		due_date: "2026-06-10T00:00:00Z",
		custom_fields: { component: "Frontend", review: "2026-06-12T00:00:00Z" },
	});
	await createTask(request, projectId, {
		title: titles.c,
		custom_fields: { notes: "api gateway" },
	});
	const view = await backlogView(request, projectId);
	return { projectId, viewId: view.id, titles };
}

const ALL_FIELDS = [
	"assignee",
	"reporter",
	"type",
	"status",
	"epic",
	"sprint",
	"priority",
	"tags",
	"start_date",
	"due_date",
	"story_points",
	"cf:component",
	"cf:notes",
	"cf:review",
];

// Each test signs in afresh: the session global-setup saved is long gone (or
// revoked) by the time this spec runs late in the suite.
test.beforeEach(async ({ page }) => {
	await signIn(page);
});

test.afterAll(async ({ request }) => {
	await cleanupProjectsByPrefix(request, PREFIX);
});

// ===========================================================================
// Rule: The fields of the bar are chosen in the view settings
// ===========================================================================

test.describe("Choosing the quick filter fields", () => {
	let seed: Seed;

	test.beforeAll(async ({ request }) => {
		seed = await seedProject(request, "FIELDS");
	});

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await clearPersonalConfig(request, seed.projectId, seed.viewId);
	});

	test("The Quick filters tab lists every filterable field", async ({
		page,
	}) => {
		await gotoBacklog(page, seed.projectId);
		await openSettings(page);
		await openQuickFiltersTab(page);

		// The default set is on, and an epic-less project still lists "Epic".
		for (const label of ["Assignee", "Type", "Status", "Epic"]) {
			await expect(fieldCheckbox(page, label)).toBeChecked();
		}
		for (const label of [
			"Reporter",
			"Sprint",
			"Priority",
			"Tags",
			"Start Date",
			"Due Date",
			"Story Points",
			"Component",
			"Notes",
		]) {
			await expect(fieldCheckbox(page, label)).not.toBeChecked();
		}
	});

	test("Adding fields to the bar and saving them for yourself", async ({
		page,
		request,
	}) => {
		await gotoBacklog(page, seed.projectId);
		await expect(barButton(page, "Priority")).toHaveCount(0);

		await openSettings(page);
		await openQuickFiltersTab(page);
		await fieldCheckbox(page, "Priority").check();
		await fieldCheckbox(page, "Component").check();
		await page.getByRole("button", { name: "Save only for me" }).click();
		// The panel closes once the save has landed (the button alone turns into
		// "Saving…" straight away).
		await expect(page.getByText("View settings", { exact: true })).toBeHidden();

		await expect(barButton(page, "Priority")).toBeVisible();
		await expect(barButton(page, "Component")).toBeVisible();

		await expect
			.poll(
				async () =>
					(await backlogView(request, seed.projectId)).is_personalized,
			)
			.toBe(true);
		const saved = await backlogView(request, seed.projectId);
		expect(saved.config.quick_filters).toEqual([
			"assignee",
			"type",
			"status",
			"epic",
			"priority",
			"cf:component",
		]);
		// The team default is untouched.
		expect(saved.shared_config.quick_filters ?? []).toEqual([]);

		await page.reload();
		await expect(barButton(page, "Priority")).toBeVisible();
		await expect(barButton(page, "Component")).toBeVisible();
	});

	test("The bar always lists at least one field", async ({ page, request }) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["status"],
		});
		await gotoBacklog(page, seed.projectId);
		await openSettings(page);
		await openQuickFiltersTab(page);

		await fieldCheckbox(page, "Status").click();
		await expect(fieldCheckbox(page, "Status")).toBeChecked();
	});

	test("Use default fields returns the bar to its default set", async ({
		page,
		request,
	}) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["tags"],
		});
		await gotoBacklog(page, seed.projectId);
		await expect(barButton(page, "Tags")).toBeVisible();
		await expect(barButton(page, "Type")).toHaveCount(0);

		await openSettings(page);
		await openQuickFiltersTab(page);
		await page.getByRole("button", { name: "Use default fields" }).click();
		// The button only shows while a list is saved.
		await expect(
			page.getByRole("button", { name: "Use default fields" }),
		).toBeHidden();
		await expect(barButton(page, "Type")).toBeVisible();
		await expect(barButton(page, "Tags")).toHaveCount(0);
	});

	test("A bar saved with only a deleted custom field falls back to the defaults", async ({
		page,
		request,
	}) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["cf:deleted_long_ago"],
		});
		await gotoBacklog(page, seed.projectId);
		await expect(barButton(page, "Type")).toBeVisible();
		await expect(barButton(page, "Status")).toBeVisible();
	});

	test("The bar lists the fields in the order the view saved", async ({
		page,
		request,
	}) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["status", "type"],
		});
		await gotoBacklog(page, seed.projectId);
		await expect(barButton(page, "Status")).toBeVisible();
		await expect(barButton(page, "Type")).toBeVisible();

		const names = await bar(page)
			.getByRole("button")
			.evaluateAll((buttons) =>
				buttons.map((button) => button.textContent?.trim() ?? ""),
			);
		const status = names.indexOf("Status");
		const type = names.indexOf("Type");
		expect(status).toBeGreaterThanOrEqual(0);
		expect(status).toBeLessThan(type);
	});

	test("The API drops blank and repeated keys but keeps the order", async ({
		request,
	}) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["status", " status", "", "cf:notes"],
		});
		const saved = await backlogView(request, seed.projectId);
		expect(saved.config.quick_filters).toEqual(["status", "cf:notes"]);
	});
});

// ===========================================================================
// Rule: Each field narrows the view
// ===========================================================================

test.describe("Filtering with the quick filter bar", () => {
	let seed: Seed;
	let all: string[];

	test.beforeAll(async ({ request }) => {
		seed = await seedProject(request, "FILTER");
		all = Object.values(seed.titles);
	});

	test.beforeEach(async ({ page, request }) => {
		await authRequest(request);
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ALL_FIELDS,
		});
		await gotoBacklog(page, seed.projectId);
		await expectListed(page, all, all);
	});

	test("Priority", async ({ page }) => {
		await barButton(page, "Priority").click();
		await option(page, "Critical").click();
		await expectListed(page, [seed.titles.a], all);
		await expect(page).toHaveURL(/priority=/);
		await expect(barButton(page, /^Priority/)).toHaveText("Priority1");

		// The address bar alone carries the filter, so a reload keeps it.
		await page.reload();
		await expectListed(page, [seed.titles.a], all);
		await expect(barButton(page, /^Priority/)).toHaveText("Priority1");
	});

	test("Tags", async ({ page }) => {
		// The menu lists the project's tags in use; picking one filters by it.
		await barButton(page, "Tags").click();
		await expect(option(page, "later")).toBeVisible();
		await option(page, "urgent").click();
		await expectListed(page, [seed.titles.a], all);
		await expect(barButton(page, /^Tags/)).toHaveText("Tags1");
	});

	test("Due date range", async ({ page }) => {
		await barButton(page, "Due Date").click();
		await page.getByPlaceholder("Min").fill("2026-06-01");
		await expectListed(page, [seed.titles.b], all);
		await expect(page).toHaveURL(/due=/);

		await page.getByPlaceholder("Max").fill("2026-06-05");
		await expectListed(page, [], all);
	});

	test("Story points range", async ({ page }) => {
		await barButton(page, "Story Points").click();
		await page.getByPlaceholder("Min").fill("5");
		await expectListed(page, [seed.titles.a], all);
		await expect(page).toHaveURL(/points=/);
	});

	test("A select custom field", async ({ page }) => {
		await barButton(page, "Component").click();
		await option(page, "Frontend").click();
		await expectListed(page, [seed.titles.b], all);

		// Picking a second option widens the filter to either.
		await option(page, "Backend").click();
		await expectListed(page, [seed.titles.a, seed.titles.b], all);
	});

	test("A text custom field", async ({ page }) => {
		await barButton(page, "Notes").click();
		await page.getByRole("textbox").fill("gateway");
		await expectListed(page, [seed.titles.c], all);
	});

	test("A date custom field", async ({ page }) => {
		await barButton(page, "Review").click();
		await page.getByPlaceholder("Min").fill("2026-06-01");
		await expectListed(page, [seed.titles.b], all);

		await page.getByPlaceholder("Max").fill("2026-06-05");
		await expectListed(page, [], all);

		// Both ends are inclusive.
		await page.getByPlaceholder("Max").fill("2026-06-12");
		await expectListed(page, [seed.titles.b], all);
	});

	test("Sprint narrows the list to the picked sprint's tasks", async ({
		page,
		request,
	}) => {
		// The default backlog is grouped by sprint, where the groups already are
		// the sprints (see the next test), so group by status here.
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			column_by: "status",
			quick_filters: ALL_FIELDS,
		});
		const sprintName = `QF_SPRINT_${RUN_ID}`;
		const sprint = await postJson<{ id: string }>(
			request,
			`/projects/${seed.projectId}/sprints`,
			{ name: sprintName, status: "active" },
		);
		const inSprint = `QF_IN_SPRINT_${RUN_ID}`;
		await createTask(request, seed.projectId, {
			title: inSprint,
			sprint_id: sprint.id,
		});
		const everything = [...all, inSprint];
		await gotoBacklog(page, seed.projectId);
		await expectListed(page, everything, everything);

		await barButton(page, "Sprint").click();
		await option(page, sprintName).click();
		await expectListed(page, [inSprint], everything);
		await expect(page).toHaveURL(/sprint=/);
		await expect(barButton(page, /^Sprint/)).toHaveText("Sprint1");
	});

	test("Sprint is not offered on a view grouped by sprint", async ({
		page,
		request,
	}) => {
		// Each group is a sprint, so a sprint filter would have nothing to narrow.
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			column_by: "sprint",
			quick_filters: ["sprint", "status"],
		});
		await gotoBacklog(page, seed.projectId);
		await expect(barButton(page, "Status")).toBeVisible();
		await expect(barButton(page, "Sprint")).toHaveCount(0);
	});

	test("Several fields narrow together, and Clear filters resets them all", async ({
		page,
	}) => {
		await barButton(page, "Priority").click();
		await option(page, "Critical").click();
		await page.keyboard.press("Escape");
		await barButton(page, "Component").click();
		await option(page, "Backend").click();
		await page.keyboard.press("Escape");
		await expectListed(page, [seed.titles.a], all);

		await bar(page).getByRole("button", { name: "Clear filters" }).click();
		await expectListed(page, all, all);
		await expect(page).not.toHaveURL(/priority=|cf=/);
		await expect(
			bar(page).getByRole("button", { name: "Clear filters" }),
		).toHaveCount(0);
	});
});

// ===========================================================================
// Rule: A link reproduces the filtered list
// ===========================================================================

test.describe("Quick filters in the address bar", () => {
	let seed: Seed;
	let all: string[];

	test.beforeAll(async ({ request }) => {
		seed = await seedProject(request, "LINK");
		all = Object.values(seed.titles);
	});

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await clearPersonalConfig(request, seed.projectId, seed.viewId);
	});

	test("A link with a quick filter applies it", async ({ page, request }) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["priority"],
		});
		await gotoBacklog(page, seed.projectId, "?priority=4");
		await expectListed(page, [seed.titles.a], all);
		await expect(barButton(page, /^Priority/)).toHaveText("Priority1");
	});

	test("A link for a field the bar does not list is ignored", async ({
		page,
		request,
	}) => {
		await savePersonalConfig(request, seed.projectId, seed.viewId, {
			quick_filters: ["status"],
		});
		await gotoBacklog(page, seed.projectId, "?priority=4");
		await expectListed(page, all, all);
		await expect(
			bar(page).getByRole("button", { name: "Clear filters" }),
		).toHaveCount(0);
	});
});

// ===========================================================================
// Rule: The Epic filter is the task detail's epic dropdown
// ===========================================================================

test.describe("Epic quick filter", () => {
	let seed: Seed;
	let all: string[];
	let epicOneId: string;
	let epicTwoId: string;
	const epicOne = `QF_EPIC_ONE_${RUN_ID}`;
	const epicTwo = `QF_EPIC_TWO_${RUN_ID}`;

	test.beforeAll(async ({ request }) => {
		await authRequest(request);
		const projectId = await createProject(request, `${PREFIX}EPIC_${RUN_ID}`);
		const typeId = await epicTypeId(request, projectId);
		epicOneId = (
			await createTask(request, projectId, {
				title: epicOne,
				task_type_id: typeId,
			})
		).id;
		epicTwoId = (
			await createTask(request, projectId, {
				title: epicTwo,
				task_type_id: typeId,
			})
		).id;
		const titles = {
			a: `QF_A_${RUN_ID}`,
			b: `QF_B_${RUN_ID}`,
			c: `QF_C_${RUN_ID}`,
		};
		await createTask(request, projectId, {
			title: titles.a,
			parent_task_id: epicOneId,
		});
		await createTask(request, projectId, {
			title: titles.b,
			parent_task_id: epicTwoId,
		});
		await createTask(request, projectId, { title: titles.c });
		seed = {
			projectId,
			viewId: (await backlogView(request, projectId)).id,
			titles,
		};
		all = Object.values(titles);
	});

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await clearPersonalConfig(request, seed.projectId, seed.viewId);
	});

	test("Picking an epic in the bar", async ({ page }) => {
		await gotoBacklog(page, seed.projectId);
		await barButton(page, "Epic").click();

		// The same search box the task detail's epic dropdown has.
		await expect(page.getByPlaceholder("Search epics…")).toBeVisible();
		await expect(
			page.getByRole("menuitemcheckbox", { name: epicTwo }),
		).toBeVisible();
		await page.getByRole("menuitemcheckbox", { name: epicOne }).click();
		await expectListed(page, [seed.titles.a], all);
		await expect(page).toHaveURL(/epic=/);
	});

	test("Tasks under no epic", async ({ page }) => {
		await gotoBacklog(page, seed.projectId);
		await barButton(page, "Epic").click();
		await page.getByRole("menuitemcheckbox", { name: "No epic" }).click();
		await expectListed(page, [seed.titles.c], all);
	});

	test("Searching the epics", async ({ page }) => {
		await gotoBacklog(page, seed.projectId);
		await barButton(page, "Epic").click();
		await page.getByPlaceholder("Search epics…").fill("TWO");
		await expect(
			page.getByRole("menuitemcheckbox", { name: epicTwo }),
		).toBeVisible();
		await expect(
			page.getByRole("menuitemcheckbox", { name: epicOne }),
		).toHaveCount(0);
		// "No epic" is not an epic, so it is left out while searching.
		await expect(
			page.getByRole("menuitemcheckbox", { name: "No epic" }),
		).toHaveCount(0);
	});

	test("The task detail's epic field uses the same dropdown", async ({
		page,
		request,
	}) => {
		const tasks = await request.get(
			`${API_URL}/projects/${seed.projectId}/tasks?page_size=50`,
		);
		const items = (await tasks.json()).data.items as {
			id: string;
			title: string;
		}[];
		const taskA = items.find((task) => task.title === seed.titles.a);
		expect(taskA).toBeTruthy();
		const taskId = (taskA as { id: string }).id;

		await page.goto(`${BASE_URL}/projects/${seed.projectId}/tasks/${taskId}`);
		await page.getByRole("button", { name: epicOne }).click();
		await expect(page.getByPlaceholder("Search epics…")).toBeVisible();
		await expect(
			page.getByRole("menuitem", { name: "Remove epic" }),
		).toBeVisible();
		await page.getByRole("menuitem", { name: epicTwo }).click();

		await expect
			.poll(async () => {
				const response = await request.get(
					`${API_URL}/projects/${seed.projectId}/tasks/${taskId}`,
				);
				return (await response.json()).data.parent_task_id;
			})
			.toBe(epicTwoId);
	});
});
