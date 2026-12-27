// spec: features/projects/plugin-translations.feature
// seed: tests/seed.spec.ts
//
// The installed plugins (GET /plugins) and their automation nodes are stubbed
// with page.route. That the API keeps the translations of an installed manifest
// is covered by services/api/test/e2e/plugin_test.go.

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";
import { closeSidebarOnPhone, openSidebarOnPhone } from "../helpers/sidebar";

const PREFIX = "E2E_PLUGINI18N_";
const RUN_ID = newRunId();
const TRIGGER_TYPE = "e2e_translations.hours_logged";

const PLUGIN = {
	id: "00000000-0000-4000-8000-00000000e218",
	name: "com.example.e2e-translations",
	version: "1.0.0",
	enabled: true,
	installed_at: "2026-01-01T00:00:00Z",
	updated_at: "2026-01-01T00:00:00Z",
	extension_settings: [],
	manifest: {
		id: "com.example.e2e-translations",
		displayName: "E2E Translations",
		version: "1.0.0",
		frontend: {
			remoteEntryUrl: "/plugins/e2e-translations/assets/remoteEntry.js",
			extensionPoints: [
				{ point: "project.page", component: "TimePage" },
				{
					point: "task.detail.tab",
					component: "TimeTab",
					label: "Hours",
					labels: { hu: "Órák" },
				},
			],
			navItems: [
				{
					scope: "project",
					slug: "time",
					component: "TimePage",
					label: "Project time",
					labels: { hu: "Projekt ideje", pt: "Tempo do projeto" },
				},
			],
		},
		customPermissions: [
			{
				key: "e2e_translations:read",
				label: "View hours",
				labels: { hu: "Órák megtekintése" },
				description: "See everyone's hours",
				descriptions: { hu: "Mindenki óráinak megtekintése" },
			},
		],
	},
};

async function stubPlugin(page: Page) {
	await page.route(/\/api\/v1\/plugins(\?.*)?$/, (route) =>
		route.fulfill({ json: { success: true, data: { plugins: [PLUGIN] } } }),
	);
	await page.route("**/automation-plugin-node-types", (route) =>
		route.fulfill({
			json: {
				success: true,
				data: {
					triggers: [
						{
							type: TRIGGER_TYPE,
							label: "Hours logged",
							labels: { hu: "Óra rögzítve" },
							eventTopic: "e2e.hours",
						},
					],
					conditions: [],
					actions: [],
				},
			},
		}),
	);
}

async function create(
	request: APIRequestContext,
	path: string,
	data: object,
): Promise<string> {
	const response = await request.post(`${API_URL}${path}`, { data });
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data.id as string;
}

/** Signs in in English, then opens the path with the app in `locale`. */
async function openIn(page: Page, locale: string, path: string) {
	await signIn(page);
	await page.evaluate((l) => localStorage.setItem("locale", l), locale);
	await page.goto(`${BASE_URL}${path}`);
	await expect(page.locator("html")).toHaveAttribute("lang", locale);
}

const pageLink = (page: Page, name: string) =>
	page.getByRole("link", { name, exact: true });

test.describe("Plugin texts in the user's language", () => {
	test.use({ storageState: { cookies: [], origins: [] } });

	let projectId: string;
	let taskId: string;

	test.beforeAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
		projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
		taskId = await create(request, `/projects/${projectId}/tasks`, {
			title: `${PREFIX}TASK_${RUN_ID}`,
		});
	});

	test.afterAll(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	test.beforeEach(async ({ page }) => {
		await stubPlugin(page);
	});

	test("The sidebar and the task tabs follow the language without a reload", async ({
		page,
	}) => {
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/tasks/${taskId}`);
		await expect(page.getByRole("tab")).toHaveText(["Activity", "Hours"]);
		await openSidebarOnPhone(page);
		await expect(pageLink(page, "Project time")).toBeVisible();
		await page.evaluate(() => {
			(window as { notReloaded?: boolean }).notReloaded = true;
		});

		await page
			.locator('[data-slot="sidebar-footer"] [data-slot="sidebar-menu"] button')
			.last()
			.click();
		await page.getByRole("menuitem", { name: "Language" }).click();
		await page.getByRole("menuitemradio", { name: "Magyar" }).click();

		await expect(pageLink(page, "Projekt ideje")).toBeVisible();
		await expect(pageLink(page, "Project time")).toHaveCount(0);
		await closeSidebarOnPhone(page);
		await expect(page.getByRole("tab")).toHaveText(["Tevékenység", "Órák"]);
		expect(
			await page.evaluate(
				() => (window as { notReloaded?: boolean }).notReloaded,
			),
		).toBe(true);
	});

	test("The role editor shows a permission's translated label and description", async ({
		page,
	}) => {
		await openIn(page, "hu", `/projects/${projectId}/settings#roles`);
		await page.getByRole("button", { name: "Új szerepkör" }).click();
		const dialog = page.getByRole("dialog");
		await expect(
			dialog.getByRole("switch", { name: "Órák megtekintése" }),
		).toBeAttached();
		await expect(
			dialog.getByText("Mindenki óráinak megtekintése (E2E Translations)"),
		).toBeAttached();
	});

	test("The automation editor shows a node's translated label", async ({
		page,
	}) => {
		// The API only accepts node types of loaded plugins, so the stored node is
		// a built-in one, given the plugin's type on its way to the browser.
		const { request } = page.context();
		await signIn(page);
		const automations = `/projects/${projectId}/automations`;
		const automationId = await create(request, automations, {
			name: `${PREFIX}AUTOMATION_${RUN_ID}`,
		});
		await create(request, `${automations}/${automationId}/nodes`, {
			kind: "trigger",
			type: "task_created",
			config: {},
			pos_x: 0,
			pos_y: 0,
		});
		await page.route(
			`**/api/v1${automations}/${automationId}`,
			async (route) => {
				const response = await route.fetch();
				const body = await response.text();
				await route.fulfill({
					response,
					body: body.replaceAll('"task_created"', `"${TRIGGER_TYPE}"`),
				});
			},
		);
		await page.evaluate(() => localStorage.setItem("locale", "hu"));
		await page.goto(
			`${BASE_URL}/projects/${projectId}/automation/${automationId}`,
		);

		// Text, not visibility: the canvas occasionally leaves a node hidden until
		// its next render, whatever its label is.
		await expect(page.locator(".react-flow__node")).toContainText(
			"Óra rögzítve",
		);
		await page.getByRole("button", { name: "Trigger hozzáadása" }).click();
		await expect(
			page.getByRole("menuitem", { name: "Óra rögzítve" }),
		).toBeVisible();
	});

	for (const { locale, label, title } of [
		{
			locale: "pt-BR",
			label: "Tempo do projeto",
			title: "The base language is used before the untranslated label",
		},
		{
			locale: "fr",
			label: "Project time",
			title: "A language without a translation shows the untranslated label",
		},
	]) {
		test(title, async ({ page }) => {
			await openIn(page, locale, `/projects/${projectId}`);
			await openSidebarOnPhone(page);
			await expect(pageLink(page, label)).toBeVisible();
		});
	}
});
