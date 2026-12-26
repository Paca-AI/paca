// spec: features/projects/import-jira.feature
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
	cleanupGlobalRolesByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithGlobalPermissions,
	createUserWithPassword,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { stackReachable } from "../helpers/git-stack";
import { seedProjectImport } from "../helpers/imports";

const PREFIX = "E2E_JIRAIMPORT_";
const RUN_ID = newRunId();
const CREATOR = `${PREFIX}CREATOR_${RUN_ID}`;
const COLLEAGUE = `${PREFIX}COLLEAGUE_${RUN_ID}`;

const connection = {
	site: "acme",
	email: "ana@example.com",
	api_token: "not-a-real-token",
	project_key: "OPS",
};

let colleagueId: string;

async function cleanup(request: APIRequestContext) {
	await authRequest(request);
	// Users must go first: a global role that still has members can't be deleted.
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalRolesByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
}

test.beforeAll(async ({ request, playwright }) => {
	await cleanup(request);
	await createUserWithGlobalPermissions(request, playwright, {
		username: CREATOR,
		roleName: `${PREFIX}ROLE_${RUN_ID}`,
		permissions: { "projects:create": true },
	});
	colleagueId = await createUserWithPassword(request, playwright, {
		username: COLLEAGUE,
		fullName: COLLEAGUE,
	});
});

test.afterAll(async ({ request }) => {
	await cleanup(request);
});

// Every test signs in with its own session.
test.use({ storageState: { cookies: [], origins: [] } });

const importButton = (page: Page) =>
	page.getByRole("button", { name: "Import from Jira" });

const importUrl = (projectId: string, importId: string) =>
	`${BASE_URL}/import/jira?project=${projectId}&import=${importId}`;

/** The number shown under a label of the import's page. */
const count = (page: Page, label: string) =>
	page
		.getByRole("term")
		.filter({ hasText: new RegExp(`^${label}$`) })
		.locator("xpath=following-sibling::dd");

async function connect(page: Page, site: string) {
	await page.getByLabel("Jira site").fill(site);
	await page.getByLabel("Atlassian account email").fill(connection.email);
	await page.getByLabel("API token").fill(connection.api_token);
	await page.getByLabel("Jira project key").fill("ops");
	await page.getByRole("button", { name: "Continue" }).click();
}

// ===========================================================================
// Rule: Who can import
// ===========================================================================

test.describe("Who can import", () => {
	test("Creating projects isn't enough to import one", async ({ page }) => {
		await signIn(page, CREATOR, RESTRICTED_PASSWORD);
		await expect(
			page.getByRole("button", { name: "New Project" }).first(),
		).toBeVisible();
		await expect(importButton(page)).toHaveCount(0);

		await page.goto(`${BASE_URL}/import/jira`);
		await expect(
			page.getByText("You need permission to create and import projects."),
		).toBeVisible();
		await expect(page.getByLabel("Jira site")).toHaveCount(0);

		// The server stays the authority.
		for (const path of ["/imports/jira/preview", "/imports/jira"]) {
			const response = await page.request.post(`${API_URL}${path}`, {
				data: connection,
			});
			expect(response.status(), path).toBe(403);
		}
	});
});

// ===========================================================================
// Rule: What the API refuses
// ===========================================================================

test.describe("What the API refuses", () => {
	for (const site of [
		"jira.example.com",
		"http://127.0.0.1:8080",
		"atlassian.net.example.com",
	]) {
		test(`A site that isn't Jira Cloud: ${site}`, async ({ request }) => {
			await authRequest(request);
			const response = await request.post(`${API_URL}/imports/jira/preview`, {
				data: { ...connection, site },
			});
			expect(response.status()).toBe(422);
			expect((await response.json()).error_code).toBe("IMPORT_SOURCE_INVALID");
		});
	}

	test("A Paca user who doesn't exist", async ({ request }) => {
		await authRequest(request);
		const name = `${PREFIX}UNKNOWN_USER_${RUN_ID}`;
		const response = await request.post(`${API_URL}/imports/jira`, {
			data: {
				...connection,
				name,
				people: { "acc-1": "00000000-0000-4000-8000-000000000000" },
			},
		});
		expect(response.status()).toBe(400);
		expect((await response.json()).error).toContain("acc-1");

		const projects = await request.get(
			`${API_URL}/projects?page_size=100&search=${name}`,
		);
		const items: Array<{ name: string }> = (await projects.json()).data.items;
		expect(items.filter((p) => p.name === name)).toHaveLength(0);
	});
});

// ===========================================================================
// Rule: The wizard
// ===========================================================================

test.describe("The wizard", () => {
	test("The home page leads to the wizard, which explains a wrong site", async ({
		page,
	}) => {
		await signIn(page);
		await importButton(page).click();
		await expect(
			page.getByRole("heading", { name: "Import from Jira" }),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "Continue" })).toBeDisabled();

		await connect(page, "jira.example.com");
		await expect(page.getByRole("alert")).toContainText(
			"Use your Jira Cloud address",
		);
		// The key is typed in capitals, and nothing typed is lost.
		await expect(page.getByLabel("Jira project key")).toHaveValue("OPS");
		await expect(page.getByLabel("Jira site")).toHaveValue("jira.example.com");
	});

	test("From the connection to the finished import", async ({
		page,
		request,
	}) => {
		test.skip(!stackReachable(), "needs `docker` access to the e2e Postgres");
		await authRequest(request);
		const projectId = await createProject(request, `${PREFIX}WIZARD_${RUN_ID}`);
		const importId = seedProjectImport({
			projectId,
			status: "completed",
			progress: { issues_total: 3, issues_done: 3 },
		});

		await page.route("**/api/v1/imports/jira/preview", (route) =>
			route.fulfill({
				json: {
					success: true,
					data: {
						site: "acme.atlassian.net",
						key: "OPS",
						name: "Operations",
						description: "",
						issue_types: ["Task", "Incident"],
						statuses: ["To Do", "Shipped"],
						suggested_prefix: "OPS",
						people: [
							{
								account_id: "acc-1",
								name: "Ana Pop",
								email: "ana@example.com",
								user_id: "11111111-1111-4111-8111-111111111111",
								user_name: "Ana in Paca",
							},
							{ account_id: "acc-2", name: "Dan Ionescu" },
						],
						people_unavailable: false,
						people_truncated: false,
					},
				},
			}),
		);
		const started: Array<Record<string, unknown>> = [];
		await page.route("**/api/v1/imports/jira", async (route) => {
			const body = route.request().postDataJSON();
			started.push(body);
			if (body.task_id_prefix === "OPS") {
				await route.fulfill({
					status: 409,
					json: {
						success: false,
						error_code: "PROJECT_PREFIX_TAKEN",
						error: "prefix taken",
					},
				});
				return;
			}
			const imp = await page.request.get(
				`${API_URL}/projects/${projectId}/imports/${importId}`,
			);
			await route.fulfill({ status: 202, json: await imp.json() });
		});

		await signIn(page);
		await page.goto(`${BASE_URL}/import/jira`);
		await connect(page, "acme");

		// Step 2: what Jira says about the project.
		for (const name of ["Task", "Incident", "To Do", "Shipped"]) {
			await expect(page.getByText(name, { exact: true })).toBeVisible();
		}
		await expect(page.getByLabel("Project name")).toHaveValue("Operations");
		await expect(page.getByLabel("Task prefix")).toHaveValue("OPS");
		await page.getByRole("button", { name: "Continue" }).click();

		// Step 3: one person is matched by email, the other is chosen here.
		await expect(page.getByText("1 of 2 matched")).toBeVisible();
		await expect(page.getByLabel("Paca user for Ana Pop")).toHaveText(
			"Ana in Paca",
		);
		await page.getByLabel("Paca user for Dan Ionescu").click();
		await page.getByLabel("Search users").fill(COLLEAGUE);
		await page.getByRole("button", { name: COLLEAGUE }).click();
		await expect(page.getByText("2 of 2 matched")).toBeVisible();
		await page.getByRole("button", { name: "Start import" }).click();

		// The prefix is taken: back to step 2, on that field.
		await expect(page.getByRole("alert")).toHaveText(
			"Another project already uses this prefix.",
		);
		await page.getByLabel("Task prefix").fill("ops2");
		await expect(page.getByRole("alert")).toHaveCount(0);
		await page.getByRole("button", { name: "Continue" }).click();
		await expect(page.getByText("2 of 2 matched")).toBeVisible();
		await page.getByRole("button", { name: "Start import" }).click();

		await expect(page.getByText("Jira project OPS")).toBeVisible();
		expect(started).toHaveLength(2);
		expect(started[1]).toMatchObject({
			project_key: "OPS",
			name: "Operations",
			task_id_prefix: "OPS2",
			people: { "acc-2": colleagueId },
		});
		expect(Object.keys(started[1].people as object)).toEqual(["acc-2"]);

		// The ids are in the address, and the credentials are not.
		await expect(page).toHaveURL(importUrl(projectId, importId));
		await page.reload();
		await expect(page.getByText("Jira project OPS")).toBeVisible();
		await expect(count(page, "Issues")).toHaveText("3");
	});
});

// ===========================================================================
// Rule: The import's page
// ===========================================================================

test.describe("The import's page", () => {
	test.beforeEach(() => {
		test.skip(!stackReachable(), "needs `docker` access to the e2e Postgres");
	});

	test("A finished import shows its counts and what was left out", async ({
		page,
		request,
	}) => {
		await authRequest(request);
		const projectId = await createProject(
			request,
			`${PREFIX}FINISHED_${RUN_ID}`,
		);
		const importId = seedProjectImport({
			projectId,
			status: "completed",
			progress: {
				issues_total: 120,
				issues_done: 120,
				comments: 340,
				attachments: 58,
				fields: 7,
			},
			report: {
				notes: [
					{ code: "attachment_too_large", count: 1 },
					{ code: "attachment_unavailable", count: 2 },
					{ code: "field_skipped", detail: "SLA", count: 14 },
					{ code: "security_dropped", detail: "Staff only", count: 3 },
				],
				unmatched_people: [{ account_id: "acc-9", name: "Eva Marin" }],
			},
		});

		await signIn(page);
		await page.goto(importUrl(projectId, importId));
		await expect(page.getByText("Done", { exact: true })).toBeVisible();
		await expect(count(page, "Issues")).toHaveText("120");
		await expect(count(page, "Comments")).toHaveText("340");
		await expect(count(page, "Attachments")).toHaveText("58");
		await expect(count(page, "Custom fields")).toHaveText("7");
		// Issues that more people can see now come first.
		const report = page.getByRole("main").getByRole("listitem");
		await expect(report.first()).toContainText(
			"Issues restricted in Jira, now visible to the whole project",
		);
		await expect(report.first()).toContainText("Staff only");
		await expect(
			report.filter({ hasText: "Custom field values left out" }),
		).toContainText("SLA");
		await expect(page.getByText("Never imported: change history")).toBeVisible();
		await expect(
			page
				.getByRole("listitem")
				.filter({ hasText: "Attachments over 5 GB left out" }),
		).toContainText("1");
		await expect(
			page
				.getByRole("listitem")
				.filter({ hasText: "Attachments Jira would not provide" }),
		).toContainText("2");
		await expect(page.getByText("Eva Marin")).toBeVisible();
		await expect(page.getByRole("button", { name: "Retry" })).toHaveCount(0);

		await page.getByRole("button", { name: "Open project" }).click();
		await expect(page).toHaveURL(new RegExp(`/projects/${projectId}`));
	});

	test("Retrying a failed import", async ({ page, request }) => {
		await authRequest(request);
		const projectId = await createProject(request, `${PREFIX}FAILED_${RUN_ID}`);
		const importId = seedProjectImport({
			projectId,
			status: "failed",
			errorMessage: "Jira could not be reached.",
			credentials: "unreadable",
		});

		await signIn(page);
		await page.goto(importUrl(projectId, importId));
		await expect(page.getByRole("alert")).toHaveText(
			"Jira could not be reached.",
		);
		await page.getByRole("button", { name: "Retry" }).click();
		// The worker picks it up, can't read the credentials and says so.
		await expect(page.getByRole("alert")).toContainText(
			"The saved Jira credentials can no longer be read",
			{ timeout: 30_000 },
		);
		await expect(page.getByText("Stopped", { exact: true })).toBeVisible();
	});

	test("An import is only visible to people who can read its project", async ({
		playwright,
		request,
	}) => {
		await authRequest(request);
		const projectId = await createProject(
			request,
			`${PREFIX}PRIVATE_${RUN_ID}`,
		);
		const importId = seedProjectImport({ projectId, status: "completed" });
		const url = `${API_URL}/projects/${projectId}/imports/${importId}`;
		expect((await request.get(url)).status()).toBe(200);

		const outsider = await playwright.request.newContext();
		try {
			const login = await outsider.post(`${API_URL}/auth/login`, {
				data: {
					username: CREATOR,
					password: RESTRICTED_PASSWORD,
					rememberMe: false,
				},
			});
			expect(login.ok()).toBeTruthy();
			expect((await outsider.get(url)).status()).toBe(403);
			expect((await outsider.post(`${url}/retry`)).status()).toBe(403);
		} finally {
			await outsider.dispose();
		}
	});
});
