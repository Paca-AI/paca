// spec: features/initiatives/initiatives-ui.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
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
	getInitiative,
	linkTask,
	listInitiatives,
} from "../helpers/initiatives";

const PREFIX = "E2E_INITUI_";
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

/** A day `offset` days from today, as initiatives store dates. */
const fromToday = (offset: number) =>
	new Date(Date.now() + offset * 86_400_000).toISOString().slice(0, 10);

test.describe("The list", () => {
	test("Rows are grouped by status, with progress and lateness", async ({
		page,
		request,
	}) => {
		await createInitiative(request, {
			title: name("LATE"),
			status: "active",
			target_date: fromToday(-10),
			metric: { baseline: 0, current: 3, target: 4 },
		});
		await createInitiative(request, {
			title: name("SHIPPED"),
			status: "completed",
			target_date: fromToday(-10),
		});
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives`);

		const active = page.getByRole("region", { name: "Active" });
		const completed = page.getByRole("region", { name: "Completed" });
		const late = active.getByRole("listitem").filter({ hasText: name("LATE") });
		await expect(late).toContainText("75%");
		await expect(late).toContainText("Overdue");
		// A finished initiative is not late.
		const shipped = completed
			.getByRole("listitem")
			.filter({ hasText: name("SHIPPED") });
		await expect(shipped).toBeVisible();
		await expect(shipped).not.toContainText("Overdue");

		await active.getByRole("button", { name: /^Active/ }).click();
		await expect(late).toHaveCount(0);
		await expect(shipped).toBeVisible();
	});

	test("A group's own button starts the initiative in that status", async ({
		page,
		request,
	}) => {
		await createInitiative(request, {
			title: name("SEED"),
			status: "paused",
		});
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives`);
		await page
			.getByRole("region", { name: "Paused" })
			.getByRole("button", { name: "New initiative" })
			.click();
		const dialog = page.getByRole("dialog");
		await dialog.getByRole("textbox", { name: "Title" }).fill(name("BORN"));
		await dialog.getByRole("button", { name: "Create initiative" }).click();
		await expect(
			page.getByRole("heading", { level: 1, name: name("BORN") }),
		).toBeVisible();

		const born = (await listInitiatives(request)).find(
			(i) => i.title === name("BORN"),
		);
		expect(born?.status).toBe("paused");
	});

	test("The create dialog needs a title and can be abandoned", async ({
		page,
		request,
	}) => {
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives`);
		await page.getByRole("button", { name: "New initiative" }).first().click();
		const dialog = page.getByRole("dialog");
		const create = dialog.getByRole("button", { name: "Create initiative" });
		const title = dialog.getByRole("textbox", { name: "Title" });

		await expect(create).toBeDisabled();
		await title.fill("   ");
		await expect(create).toBeDisabled();
		await title.fill(name("ABANDONED"));
		await dialog.getByRole("button", { name: "Cancel" }).click();
		await expect(dialog).toBeHidden();

		// The next opening starts empty.
		await page.getByRole("button", { name: "New initiative" }).first().click();
		await expect(title).toHaveValue("");
		const titles = (await listInitiatives(request)).map((i) => i.title);
		expect(titles).not.toContain(name("ABANDONED"));
	});

	test("Someone who owns nothing sees the empty state", async ({
		page,
		request,
	}) => {
		await createInitiative(request, { title: name("NOT_MINE") });
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives?status=canceled&owner=me`);
		await expect(page.getByText("No initiatives yet")).toBeVisible();
		await expect(
			page.getByRole("link", { name: name("NOT_MINE") }),
		).toHaveCount(0);
	});

	test("Dragging a bar on the portfolio timeline moves the initiative", async ({
		page,
		request,
	}) => {
		test.skip(
			test.info().project.name.startsWith("mobile"),
			"bars are dragged with a mouse",
		);
		const id = await createInitiative(request, {
			title: name("MOVE"),
			start_date: fromToday(-5),
			target_date: fromToday(20),
		});
		await signIn(page);
		await page.goto(`${BASE_URL}/initiatives?view=timeline`);
		const bar = page.locator(`[data-gantt-bar="${id}"]`);
		await bar.scrollIntoViewIfNeeded();
		const box = await bar.boundingBox();
		if (!box) throw new Error("the bar has no box");

		const save = page.waitForResponse(
			(r) =>
				r.url().endsWith(`/api/v1/initiatives/${id}`) &&
				r.request().method() === "PATCH",
		);
		const y = box.y + box.height / 2;
		await page.mouse.move(box.x + box.width / 2, y);
		await page.mouse.down();
		await page.mouse.move(box.x + box.width / 2 + 150, y, { steps: 10 });
		await page.mouse.up();
		expect((await save).status()).toBe(200);

		const stored = await getInitiative(request, id);
		expect(stored.start_date?.localeCompare(fromToday(-5))).toBeGreaterThan(0);
		expect(stored.target_date?.localeCompare(fromToday(20))).toBeGreaterThan(0);
	});
});

test.describe("The page", () => {
	test("Abandoned edits change nothing", async ({ page, request }) => {
		const title = name("KEEP");
		const id = await createInitiative(request, { title });
		await signIn(page);
		await openInitiative(page, id, title);
		let writes = 0;
		page.on("request", (r) => {
			if (r.url().includes(`/initiatives/${id}`) && r.method() !== "GET") {
				writes++;
			}
		});
		const heading = page.getByRole("button", { name: title });
		const input = page.getByRole("textbox", { name: "Title" });

		await heading.click();
		await input.fill(name("TYPED"));
		await input.press("Escape");
		await expect(heading).toBeVisible();

		// An emptied title is not saved.
		await heading.click();
		await input.fill("");
		await input.press("Enter");
		await expect(heading).toBeVisible();

		await page.getByRole("button", { name: "More actions" }).click();
		await page.getByRole("menuitem", { name: "Delete" }).click();
		await page
			.getByRole("alertdialog")
			.getByRole("button", { name: "Cancel" })
			.click();
		await expect(page.getByRole("alertdialog")).toBeHidden();

		await page.getByRole("button", { name: "Add a description" }).click();
		await page.locator('.bn-editor[contenteditable="true"]').click();
		await page.keyboard.type("never saved");
		await page.getByRole("button", { name: "Cancel" }).click();
		await expect(page.getByText("never saved")).toHaveCount(0);

		expect(writes).toBe(0);
		expect((await getInitiative(request, id)).title).toBe(title);
	});

	test("Owner, dates and metric can be taken away again", async ({
		page,
		request,
		playwright,
	}) => {
		const userId = await createUserWithPassword(request, playwright, {
			username: name("OWNER"),
			fullName: name("OWNER"),
		});
		const id = await createInitiative(request, {
			title: name("CLEAR"),
			owner_id: userId,
			start_date: fromToday(1),
			target_date: fromToday(30),
			metric: { name: "Signups", baseline: 0, current: 1, target: 10 },
		});
		await signIn(page);
		await openInitiative(page, id, name("CLEAR"));
		const stored = () => getInitiative(request, id);

		await page.getByRole("button", { name: "Owner" }).click();
		await page.getByRole("option", { name: "No owner" }).click();
		await expect.poll(async () => (await stored()).owner).toBeNull();

		await page
			.getByRole("button", { name: /[A-Z][a-z]{2} \d/ })
			.first()
			.click();
		await page.getByRole("button", { name: "Clear dates" }).click();
		await expect.poll(async () => (await stored()).target_date).toBeNull();
		expect((await stored()).start_date).toBeNull();

		await page.getByRole("button", { name: "Edit metric" }).click();
		await page.getByRole("textbox", { name: "Metric", exact: true }).clear();
		for (const field of ["Baseline", "Current", "Target"]) {
			await page.getByRole("spinbutton", { name: field }).clear();
		}
		await page.getByRole("button", { name: "Save" }).click();
		await expect(
			page.getByRole("button", { name: "Set a metric" }),
		).toBeVisible();
		await expect(page.getByText("No success metric yet")).toBeVisible();
	});

	test("The progress card says where the initiative stands in time", async ({
		page,
		request,
	}) => {
		const bare = await createInitiative(request, { title: name("BARE") });
		const late = await createInitiative(request, {
			title: name("LATE"),
			status: "active",
			start_date: fromToday(-30),
			target_date: fromToday(-10),
		});
		await signIn(page);
		const card = page.getByRole("region", { name: "Progress" });

		await openInitiative(page, bare, name("BARE"));
		await expect(card.getByText("No success metric yet")).toBeVisible();
		await expect(card.getByText("No linked work yet")).toBeVisible();
		await expect(card.getByText("No target date").first()).toBeVisible();

		await openInitiative(page, late, name("LATE"));
		// Browser and server may disagree by a day around midnight.
		await expect(card.getByText(/\b(9|10|11) days overdue/)).toBeVisible();

		await page.getByRole("button", { name: "Status" }).click();
		await page.getByRole("menuitem", { name: "Completed" }).click();
		await expect(card.getByText(/days overdue/)).toHaveCount(0);
	});

	test("An initiative that does not exist leads back to the list", async ({
		page,
	}) => {
		await signIn(page);
		await page.goto(
			`${BASE_URL}/initiatives/00000000-0000-4000-8000-000000000000`,
		);
		await expect(
			page.getByText("This initiative does not exist or you cannot open it."),
		).toBeVisible();
		await page.getByRole("link", { name: "Back to initiatives" }).click();
		await expect(page).toHaveURL(/\/initiatives$/);
	});

	test("Adding work from a project heading starts in that project", async ({
		page,
		request,
	}) => {
		const project = await createProject(request, name("ADD"));
		const linked = await createTaskWith(request, project, {
			title: name("LINKED"),
		});
		const free = await createTaskWith(request, project, {
			title: name("FREE"),
		});
		const id = await createInitiative(request, { title: name("MORE") });
		await linkTask(request, id, project, linked.id);
		await signIn(page);
		await openInitiative(page, id, name("MORE"));

		await page
			.getByRole("button", { name: `Add work from ${name("ADD")}` })
			.click();
		const dialog = page.getByRole("dialog");
		await expect(
			dialog.getByRole("button", { name: `${linked.title} is linked` }),
		).toBeDisabled();
		await expect(
			dialog.getByRole("button", { name: `Link ${free.title}` }),
		).toBeEnabled();

		await dialog
			.getByRole("searchbox", { name: "Search tasks" })
			.fill("nothing is called this");
		await expect(dialog.getByText("No tasks found")).toBeVisible();
	});

	test("The linked work's view is kept in the address", async ({
		page,
		request,
	}) => {
		const project = await createProject(request, name("VIEW"));
		const task = await createTaskWith(request, project, {
			title: name("T"),
			start_date: `${fromToday(0)}T00:00:00Z`,
			due_date: `${fromToday(3)}T00:00:00Z`,
		});
		const id = await createInitiative(request, { title: name("VIEWS") });
		await linkTask(request, id, project, task.id);
		await signIn(page);
		await openInitiative(page, id, name("VIEWS"));

		await page.getByRole("button", { name: "Timeline" }).click();
		await expect(page).toHaveURL(/view=timeline/);
		await page.reload();
		await expect(page.locator(`[data-gantt-bar="${task.id}"]`)).toBeVisible();

		await page.getByRole("button", { name: "List" }).click();
		await expect(page).not.toHaveURL(/view=/);
		await expect(page.getByRole("link", { name: task.title })).toBeVisible();

		await page.getByRole("link", { name: task.title }).click();
		await expect(page).toHaveURL(
			new RegExp(`/projects/${project}/tasks/${task.id}$`),
		);
	});
});
