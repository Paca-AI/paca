// spec: features/projects/task-detail-tabs.feature
// seed: tests/seed.spec.ts
//
// The installed plugin list (GET /plugins) and the plugin's frontend bundle are
// stubbed with page.route: the bundle below is a minimal Module Federation
// container, so the app's real loader runs without a plugin being installed.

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
	createUserWithProjectPermissions,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_TASKTABS_";
const RUN_ID = newRunId();
const PLUGIN_NAME = "E2E Tabs Plugin";
const REMOTE_ENTRY = "/plugins/e2e-task-tabs/assets/remoteEntry.js";

const TIME = { component: "Time", label: "Time", order: 10 };
const NOTES = { component: "Notes", label: "Notes", order: 20 };

// Shows its props and an input, so a test can tell what the host passed and
// whether the component was remounted.
const BUNDLE = `
	let React;
	export async function init(scope) {
		const mod = await (await scope.react["19.0.0"].get())();
		React = mod.default ?? mod;
	}
	export async function get(name) {
		return () => ({
			default: (props) =>
				React.createElement("div", null,
					React.createElement("output", null, JSON.stringify(props)),
					React.createElement("input", { "aria-label": name.slice(2) + " form" })),
		});
	}
`;

interface Registration {
	component: string;
	label: string;
	order: number;
	requiredPermission?: string;
}

/** Must run before the app loads. Returns how often the bundle was requested. */
async function stubPlugin(
	page: Page,
	registrations: Registration[],
	opts: { hidden?: boolean; broken?: boolean; after?: Promise<void> } = {},
): Promise<() => number> {
	let requests = 0;
	const id = "00000000-0000-4000-8000-00000000e2e7";
	await page.route(/\/api\/v1\/plugins(\?.*)?$/, async (route) => {
		await opts.after;
		await route.fulfill({
			json: {
				success: true,
				data: {
					plugins: [
						{
							id,
							name: "e2e-task-tabs",
							version: "1.0.0",
							enabled: true,
							installed_at: "2026-01-01T00:00:00Z",
							updated_at: "2026-01-01T00:00:00Z",
							manifest: {
								id: "com.example.e2e-task-tabs",
								displayName: PLUGIN_NAME,
								version: "1.0.0",
								frontend: {
									remoteEntryUrl: REMOTE_ENTRY,
									extensionPoints: registrations.map((r) => ({
										point: "task.detail.tab",
										...r,
									})),
								},
							},
							extension_settings: opts.hidden
								? [
										{
											id,
											plugin_id: id,
											extension_point: "task.detail.tab",
											settings: { hidden: true },
											updated_at: "2026-01-01T00:00:00Z",
										},
									]
								: [],
						},
					],
				},
			},
		});
	});
	await page.route(`**${REMOTE_ENTRY}`, (route) => {
		requests += 1;
		return opts.broken
			? route.fulfill({ status: 404, body: "" })
			: route.fulfill({ contentType: "text/javascript", body: BUNDLE });
	});
	return () => requests;
}

async function createTask(
	request: APIRequestContext,
	projectId: string,
	title: string,
	parentTaskId?: string,
): Promise<string> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/tasks`,
		{ data: { title, parent_task_id: parentTaskId } },
	);
	expect(response.ok()).toBeTruthy();
	return (await response.json()).data.id as string;
}

async function addComment(
	request: APIRequestContext,
	projectId: string,
	taskId: string,
	text: string,
): Promise<void> {
	const response = await request.post(
		`${API_URL}/projects/${projectId}/tasks/${taskId}/activities/comments`,
		{
			data: {
				content: [
					{ type: "paragraph", content: [{ type: "text", text, styles: {} }] },
				],
			},
		},
	);
	expect(response.ok()).toBeTruthy();
}

async function openTask(page: Page, projectId: string, taskId: string) {
	await page.goto(`${BASE_URL}/projects/${projectId}/tasks/${taskId}`);
	await expect(page.getByTestId("task-title")).toBeVisible();
}

const tab = (page: Page, name: string) =>
	page.getByRole("tab", { name, exact: true });
const comment = (page: Page) =>
	page.locator('fieldset [contenteditable="true"]').first();

const timeline = (page: Page) =>
	page
		.locator('[data-slot="scroll-area-viewport"]')
		.filter({ hasText: "comment 15 of 15" });

async function expectTimelineAtEnd(page: Page) {
	await expect
		.poll(() =>
			timeline(page).evaluate((el) =>
				Math.round(el.scrollHeight - el.clientHeight - el.scrollTop),
			),
		)
		.toBeLessThanOrEqual(1);
}

async function expectTabs(page: Page, names: string[]) {
	await expect(page.getByRole("tab")).toHaveText(names);
	await expect(tab(page, "Activity")).toHaveAttribute("aria-selected", "true");
}

test.describe("Plugin tabs in the task detail", () => {
	// Every test signs in itself, one of them as another user.
	test.use({ storageState: { cookies: [], origins: [] } });

	let projectId: string;
	let taskId: string;

	async function cleanup(request: APIRequestContext) {
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
	}

	test.beforeAll(async ({ request }) => {
		await cleanup(request);
		projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
		taskId = await createTask(request, projectId, `${PREFIX}TASK_${RUN_ID}`);
	});

	test.afterAll(async ({ request }) => {
		await cleanup(request);
	});

	test("The pane keeps its plain title when no plugin adds a tab", async ({
		page,
	}) => {
		await stubPlugin(page, []);
		await signIn(page);
		await openTask(page, projectId, taskId);
		await expect(comment(page)).toBeVisible();
		await expect(page.getByRole("tab")).toHaveCount(0);
		await expect(
			page.getByText("Activity", { exact: true }).last(),
		).toBeVisible();
	});

	test("Tabs follow Activity by order, and nothing is loaded until opened", async ({
		page,
	}) => {
		const bundleRequests = await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await openTask(page, projectId, taskId);
		await expectTabs(page, ["Activity", "Time", "Notes"]);
		await expect(comment(page)).toBeVisible();
		expect(bundleRequests()).toBe(0);
	});

	test("Opening a tab loads the component with the task's context", async ({
		page,
	}) => {
		const bundleRequests = await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await openTask(page, projectId, taskId);
		await tab(page, "Time").click();
		const panel = page.getByRole("tabpanel", { name: "Time" });
		await expect(panel.locator("output")).toHaveText(
			JSON.stringify({ projectId, taskId, canEdit: true }),
		);
		await expect(comment(page)).toBeHidden();
		expect(bundleRequests()).toBe(1);
	});

	test("An unsent comment and a half-filled plugin form survive switching", async ({
		page,
	}) => {
		await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await openTask(page, projectId, taskId);
		await comment(page).click();
		await page.keyboard.type("not sent yet");
		await tab(page, "Time").click();
		await page.getByLabel("Time form").fill("2 hours");
		await tab(page, "Activity").click();
		await expect(comment(page)).toHaveText("not sent yet");
		await expect(page.getByLabel("Time form")).toBeHidden();
		await tab(page, "Time").click();
		await expect(page.getByLabel("Time form")).toHaveValue("2 hours");
	});

	test("The timeline is still at its newest entry after switching tabs", async ({
		page,
		request,
		isMobile,
	}) => {
		test.skip(isMobile, "On phones the pane scrolls with the page");
		await authRequest(request);
		const busyTask = await createTask(
			request,
			projectId,
			`${PREFIX}BUSY_${RUN_ID}`,
		);
		for (let i = 1; i <= 15; i++) {
			await addComment(request, projectId, busyTask, `comment ${i} of 15`);
		}
		await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await openTask(page, projectId, busyTask);
		await expect(page.getByText("comment 15 of 15")).toBeInViewport();
		await tab(page, "Time").click();
		await expect(page.getByLabel("Time form")).toBeVisible();
		await addComment(request, projectId, busyTask, "added meanwhile");
		await expect(page.getByText("added meanwhile")).toBeAttached();
		await tab(page, "Activity").click();
		await expect(page.getByText("added meanwhile")).toBeInViewport();
		await expectTimelineAtEnd(page);
		await expect(page.getByText("comment 1 of 15")).not.toBeInViewport();
	});

	test("Tabs arriving after the timeline leave it at its newest entry", async ({
		page,
		request,
		isMobile,
	}) => {
		test.skip(isMobile, "On phones the pane scrolls with the page");
		await authRequest(request);
		const busyTask = await createTask(
			request,
			projectId,
			`${PREFIX}LATE_${RUN_ID}`,
		);
		for (let i = 1; i <= 15; i++) {
			await addComment(request, projectId, busyTask, `comment ${i} of 15`);
		}
		let release = () => {};
		await stubPlugin(
			page,
			// Enough of them to push the filter onto a second row.
			[NOTES, TIME, { ...NOTES, label: "A third, longer label", order: 30 }],
			{
				after: new Promise((resolve) => {
					release = resolve;
				}),
			},
		);
		await signIn(page);
		await openTask(page, projectId, busyTask);
		await expect(page.getByText("comment 15 of 15")).toBeInViewport();
		await expect(comment(page)).toBeVisible();
		const heightBefore = await timeline(page).evaluate((el) => el.clientHeight);
		release();
		await expect(page.getByRole("tab")).toHaveCount(4);
		expect(await timeline(page).evaluate((el) => el.clientHeight)).toBeLessThan(
			heightBefore,
		);
		await expectTimelineAtEnd(page);
	});

	test("The task dialog has the tabs, and another task opens on Activity", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		const other = `${PREFIX}OTHER_${RUN_ID}`;
		await createTask(request, projectId, other);
		await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/interactions/backlog`);
		const first = `${PREFIX}TASK_${RUN_ID}`;
		await page.getByText(first, { exact: true }).click();
		await expect(page.getByRole("dialog", { name: first })).toBeVisible();
		await expectTabs(page, ["Activity", "Time", "Notes"]);
		await tab(page, "Time").click();
		await expect(page.getByLabel("Time form")).toBeVisible();
		await page.keyboard.press("Escape");
		await page.getByText(other, { exact: true }).click();
		await expect(page.getByRole("dialog", { name: other })).toBeVisible();
		await expectTabs(page, ["Activity", "Time", "Notes"]);
		await expect(comment(page)).toBeVisible();
	});

	test("Going from a task to its subtask opens on Activity", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		const parent = await createTask(
			request,
			projectId,
			`${PREFIX}PARENT_${RUN_ID}`,
		);
		const childTitle = `${PREFIX}CHILD_${RUN_ID}`;
		const child = await createTask(request, projectId, childTitle, parent);
		await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await openTask(page, projectId, parent);
		await tab(page, "Time").click();
		await page.getByLabel("Time form").fill("for the parent");
		await page.getByText(childTitle, { exact: true }).click();
		await expect(page.getByTestId("task-title")).toHaveText(childTitle);
		await expectTabs(page, ["Activity", "Time", "Notes"]);
		await tab(page, "Time").click();
		await expect(page.getByLabel("Time form")).toHaveValue("");
		await expect(
			page.getByRole("tabpanel", { name: "Time" }).locator("output"),
		).toContainText(child);
	});

	test("A plugin that fails to load does not break the pane", async ({
		page,
	}) => {
		await stubPlugin(page, [TIME], { broken: true });
		await signIn(page);
		await openTask(page, projectId, taskId);
		await tab(page, "Time").click();
		await expect(
			page.getByRole("tabpanel", { name: "Time" }).getByText(PLUGIN_NAME),
		).toBeVisible();
		await tab(page, "Activity").click();
		await expect(comment(page)).toBeVisible();
	});

	test("A tab hidden by the administrator is not listed", async ({ page }) => {
		await stubPlugin(page, [NOTES, TIME], { hidden: true });
		await signIn(page);
		await openTask(page, projectId, taskId);
		await expect(comment(page)).toBeVisible();
		await expect(page.getByRole("tab")).toHaveCount(0);
	});

	test("A tab needing a permission is listed only for those who hold it", async ({
		page,
		request,
		playwright,
		context,
	}) => {
		await authRequest(request);
		const viewer = `${PREFIX}VIEWER_${RUN_ID}`;
		const editor = `${PREFIX}EDITOR_${RUN_ID}`;
		for (const [username, permissions] of [
			[viewer, { "tasks:read": true }],
			[editor, { "tasks:read": true, "tasks:write": true }],
		] as const) {
			await createUserWithProjectPermissions(request, playwright, {
				projectId,
				username,
				roleName: username,
				permissions,
			});
		}
		await stubPlugin(page, [
			NOTES,
			{ ...TIME, requiredPermission: "tasks:write" },
		]);

		await signIn(page, viewer, RESTRICTED_PASSWORD);
		await openTask(page, projectId, taskId);
		await expectTabs(page, ["Activity", "Notes"]);
		await tab(page, "Notes").click();
		await expect(
			page.getByRole("tabpanel", { name: "Notes" }).locator("output"),
		).toHaveText(JSON.stringify({ projectId, taskId, canEdit: false }));

		await context.clearCookies();
		await signIn(page, editor, RESTRICTED_PASSWORD);
		await openTask(page, projectId, taskId);
		await expectTabs(page, ["Activity", "Time", "Notes"]);
	});

	test("The tabs are listed in the plugin settings", async ({ page }) => {
		await stubPlugin(page, [NOTES, TIME]);
		await signIn(page);
		await page.goto(`${BASE_URL}/admin/plugins`);
		await tab(page, "Extension Point Layout").click();
		const items = page.getByRole("listitem").filter({ hasText: PLUGIN_NAME });
		await expect(items).toHaveText([
			`Time${PLUGIN_NAME} · Task Detail Tab`,
			`Notes${PLUGIN_NAME} · Task Detail Tab`,
		]);
	});
});
