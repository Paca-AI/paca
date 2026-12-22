// spec: features/projects/task-view-loading.feature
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
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_TVIEW_";

// Swimlane keys of the priority buckets the seeded importances fall in.
const LOW = "1";
const HIGH = "3";

interface Seed {
	projectId: string;
	/** The status holding 5 low and 5 high priority tasks. */
	busy: string;
	/** The status holding one low priority task. */
	quiet: string;
	typeId: string;
}

async function createTask(
	request: APIRequestContext,
	seed: Pick<Seed, "projectId" | "typeId">,
	data: Record<string, unknown>,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${seed.projectId}/tasks`,
		{ data: { task_type_id: seed.typeId, ...data } },
	);
	expect(response.ok(), await response.text()).toBeTruthy();
}

async function createView(
	request: APIRequestContext,
	projectId: string,
	name: string,
	viewType: "board" | "table",
	config: Record<string, unknown>,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/views?context=backlog`,
		{
			data: {
				name,
				view_type: viewType,
				// Saved filters, as a view has once opened: without them the app
				// writes the user's default ones on first open and reads it again.
				config: {
					initial_page_size: 2,
					page_size: 2,
					filters: {},
					...config,
				},
			},
		},
	);
	expect(response.ok(), await response.text()).toBeTruthy();
}

async function seedProject(request: APIRequestContext): Promise<Seed> {
	await authRequest(request);
	await cleanupProjectsByPrefix(request, PREFIX);
	const projectId = await createProject(request, `${PREFIX}${newRunId()}`);
	const list = async <T>(path: string): Promise<T[]> =>
		(
			await (
				await request.get(`${API_URL}/projects/${projectId}/${path}`)
			).json()
		).data.items;
	const statuses = (
		await list<{ id: string; category: string; position: number }>(
			"task-statuses",
		)
	)
		.filter((s) => s.category !== "done")
		.sort((a, b) => a.position - b.position);
	const types = await list<{ id: string; name: string }>("task-types");
	const type = types.find((t) => t.name !== "Epic");
	if (!type || statuses.length < 2) throw new Error("unexpected defaults");
	const seed = {
		projectId,
		busy: statuses[0].id,
		quiet: statuses[1].id,
		typeId: type.id,
	};

	// One at a time: with no saved positions a cell lists by creation order.
	for (let i = 1; i <= 5; i++) {
		await createTask(request, seed, {
			title: `Low ${i}`,
			status_id: seed.busy,
			importance: 10,
		});
		await createTask(request, seed, {
			title: `High ${i}`,
			status_id: seed.busy,
			importance: 60,
		});
	}
	await createTask(request, seed, {
		title: "Quiet low",
		status_id: seed.quiet,
		importance: 10,
		tags: ["alpha", "beta"],
	});

	const lanes = { column_by: "status", swimlanes: "importance" };
	await createView(request, projectId, "Lanes board", "board", lanes);
	await createView(request, projectId, "Lanes table", "table", lanes);
	await createView(request, projectId, "Plain table", "table", {
		column_by: "status",
	});
	await createView(request, projectId, "Tags board", "board", {
		column_by: "tags",
	});
	return seed;
}

/** The query strings of the requests that read the project's tasks. */
function trackTaskReads(page: Page, projectId: string) {
	const reads = { view: [] as URL[], columns: [] as URL[], list: [] as URL[] };
	page.on("request", (request) => {
		const url = new URL(request.url());
		const base = `/api/v1/projects/${projectId}/tasks`;
		if (url.pathname === `${base}/view`) reads.view.push(url);
		else if (url.pathname === `${base}/columns`) reads.columns.push(url);
		// Lists narrowed to a group: a column's own list or its next page.
		else if (url.pathname === base && url.searchParams.has("group_by"))
			reads.list.push(url);
	});
	return reads;
}

async function openView(page: Page, projectId: string, name: string) {
	await signIn(page);
	await page.goto(`/projects/${projectId}/interactions/backlog`);
	await page.getByRole("button", { name, exact: true }).click();
}

/** A column × swimlane cell of a board, or a group's band in a table. */
const zone = (page: Page, column: string, lane = "") =>
	page.locator(`[data-drag-zone="${column}|${lane}"]`);

const cards = (page: Page, column: string, lane = "") =>
	zone(page, column, lane).locator("[data-task-id]");

const rows = (page: Page, column: string, lane = "") =>
	zone(page, column, lane).getByText(/^(Low|High) \d$|^Quiet low$/);

const viewMore = (page: Page, column: string, lane = "") =>
	zone(page, column, lane).getByRole("button", { name: "View more" });

test.describe("Views load in one request, paged per cell", () => {
	let seed: Seed;

	test.beforeEach(async ({ request }) => {
		seed = await seedProject(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	test("A board with swimlanes pages each cell on its own", async ({
		page,
	}) => {
		const reads = trackTaskReads(page, seed.projectId);
		await openView(page, seed.projectId, "Lanes board");

		await expect(cards(page, seed.busy, LOW)).toHaveCount(2);
		await expect(cards(page, seed.busy, HIGH)).toHaveCount(2);
		await expect(cards(page, seed.quiet, LOW)).toHaveCount(1);
		await expect(cards(page, seed.quiet, HIGH)).toHaveCount(0);
		await expect(viewMore(page, seed.quiet, LOW)).toHaveCount(0);

		const boardReads = reads.view.filter(
			(url) => url.searchParams.get("swimlane_by") === "importance",
		);
		expect(boardReads).toHaveLength(1);
		expect(boardReads[0].searchParams.get("limit")).toBe("2");
		expect(reads.columns).toHaveLength(0);
		expect(reads.list).toHaveLength(0);

		await viewMore(page, seed.busy, LOW).click();
		await expect(cards(page, seed.busy, LOW)).toHaveCount(4);
		await expect(cards(page, seed.busy, HIGH)).toHaveCount(2);
		expect(reads.list).toHaveLength(1);
		const next = reads.list[0].searchParams;
		expect(next.get("group_key")).toBe(seed.busy);
		expect(next.get("swimlane_key")).toBe(LOW);
		expect(next.get("page_size")).toBe("2");

		// The last page takes the button away.
		await viewMore(page, seed.busy, LOW).click();
		await expect(cards(page, seed.busy, LOW)).toHaveCount(5);
		await expect(viewMore(page, seed.busy, LOW)).toHaveCount(0);
		await expect(
			cards(page, seed.busy, LOW).filter({ hasText: /Low [1-5]/ }),
		).toHaveCount(5);
	});

	test("An expanded cell keeps its size when the view is read again", async ({
		page,
		request,
	}) => {
		const reads = trackTaskReads(page, seed.projectId);
		await openView(page, seed.projectId, "Lanes board");
		await viewMore(page, seed.busy, LOW).click();
		await expect(cards(page, seed.busy, LOW)).toHaveCount(4);

		await authRequest(request);
		await createTask(request, seed, {
			title: "Added elsewhere",
			status_id: seed.quiet,
			importance: 60,
		});

		// The change arrives over the realtime connection and the view is re-read.
		await expect(cards(page, seed.quiet, HIGH)).toHaveCount(1, {
			timeout: 30_000,
		});
		await expect(cards(page, seed.busy, LOW)).toHaveCount(4);
		await expect(cards(page, seed.busy, HIGH)).toHaveCount(2);
		const limits = reads.view.at(-1)?.searchParams.get("cell_limits");
		expect(JSON.parse(limits ?? "[]")).toEqual([
			{ column: seed.busy, swimlane: LOW, limit: 4 },
		]);
	});

	test("A table with swimlanes pages each band on its own", async ({
		page,
	}) => {
		await openView(page, seed.projectId, "Lanes table");

		await expect(rows(page, seed.busy, LOW)).toHaveCount(2);
		await expect(rows(page, seed.busy, HIGH)).toHaveCount(2);

		await viewMore(page, seed.busy, HIGH).click();
		await expect(rows(page, seed.busy, HIGH)).toHaveCount(4);
		await expect(rows(page, seed.busy, LOW)).toHaveCount(2);
	});

	test("A table without swimlanes pages each group on its own", async ({
		page,
	}) => {
		const reads = trackTaskReads(page, seed.projectId);
		await openView(page, seed.projectId, "Plain table");

		await expect(rows(page, seed.busy)).toHaveCount(2);
		await expect(rows(page, seed.quiet)).toHaveCount(1);
		expect(reads.columns).toHaveLength(0);
		expect(reads.list).toHaveLength(0);

		const more = page.getByRole("button", { name: "View more" });
		await expect(more).toHaveCount(1);
		await more.click();
		await expect(rows(page, seed.busy)).toHaveCount(4);
		expect(reads.list).toHaveLength(1);
		expect(reads.list[0].searchParams.has("swimlane_by")).toBe(false);
	});

	test("Columns that come from the data arrive with the view", async ({
		page,
	}) => {
		const reads = trackTaskReads(page, seed.projectId);
		await openView(page, seed.projectId, "Tags board");

		for (const tag of ["alpha", "beta"]) {
			await expect(cards(page, tag, "__all")).toHaveText([/Quiet low/]);
		}
		// Untagged tasks: the initial size, or more where the column had room to
		// load the next page by itself.
		await expect(cards(page, "__none", "__all").first()).toBeVisible();
		expect(reads.columns).toHaveLength(0);
	});

	test.describe("Dragging between swimlanes", () => {
		// The tall viewport below at a phone's 3x pixel ratio is over 20 million
		// pixels a frame: too slow to sign in and drag inside the test's timeout.
		test.use({ deviceScaleFactor: 1 });

		test("A card dragged to another swimlane stays there", async ({ page }) => {
			// Both lanes on screen: a drag can't cross a scroll.
			await page.setViewportSize({ width: 1280, height: 2000 });
			await openView(page, seed.projectId, "Lanes board");
			const card = (lane: string) =>
				cards(page, seed.quiet, lane).filter({ hasText: "Quiet low" });
			await expect(card(LOW)).toBeVisible();

			const saved = page.waitForResponse(
				(r) => r.request().method() === "PATCH" && r.url().includes("/tasks/"),
			);
			await card(LOW).dragTo(zone(page, seed.quiet, HIGH));
			expect((await saved).ok()).toBeTruthy();

			await expect(card(HIGH)).toBeVisible();
			await expect(card(LOW)).toHaveCount(0);

			await page.reload();
			await page
				.getByRole("button", { name: "Lanes board", exact: true })
				.click();
			await expect(card(HIGH)).toBeVisible();
			await expect(card(LOW)).toHaveCount(0);
		});
	});
});
