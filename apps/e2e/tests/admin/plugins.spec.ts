// spec: features/admin/plugins.feature
// seed: tests/seed.spec.ts
//
// The marketplace catalog (GET /admin/plugins/marketplace) and the installed
// plugin list (GET /plugins) are stubbed with page.route: there is no real
// marketplace fixture to install from, and stubbing keeps the scenarios
// independent of whatever the stack has installed. Install / uninstall /
// upgrade are intentionally not clicked.
//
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
	cleanupGlobalRolesByPrefix,
	cleanupUsersByPrefix,
	createUserWithGlobalPermissions,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_PLUGINS_";
const RUN_ID = newRunId();
const PLUGINS_URL = `${BASE_URL}/admin/plugins`;

const MARKETPLACE_URL = /\/api\/v1\/admin\/plugins\/marketplace(\?.*)?$/;
const INSTALLED_URL = /\/api\/v1\/plugins(\?.*)?$/;

interface StubMarketplacePlugin {
	name: string;
	display_name: string;
	description: string;
	version: string;
	artifacts: Record<string, string>;
	requested_config_keys?: string[];
}

const TIME_LOGGING: StubMarketplacePlugin = {
	name: "e2e-time-logging",
	display_name: "Time Logging",
	description: "Track time spent on tasks across projects.",
	version: "1.2.0",
	artifacts: {
		manifest_tar_gz_url: "https://example.invalid/time-logging/manifest.tar.gz",
		backend_tar_gz_url: "https://example.invalid/time-logging/backend.tar.gz",
		frontend_tar_gz_url: "https://example.invalid/time-logging/frontend.tar.gz",
	},
};

const RELEASE_NOTES: StubMarketplacePlugin = {
	name: "e2e-release-notes",
	display_name: "Release Notes",
	description: "Publish release notes from completed sprints.",
	version: "0.4.1",
	artifacts: {
		manifest_tar_gz_url:
			"https://example.invalid/release-notes/manifest.tar.gz",
	},
};

function installedPlugin(plugin: StubMarketplacePlugin, version: string) {
	return {
		id: `00000000-0000-4000-8000-${RUN_ID.padStart(12, "0")}`,
		name: plugin.name,
		version,
		manifest: {
			id: plugin.name,
			displayName: plugin.display_name,
			version,
		},
		enabled: true,
		installed_at: "2026-01-01T00:00:00Z",
		updated_at: "2026-01-01T00:00:00Z",
	};
}

// Must run before the page loads /admin/plugins (and before signIn, since
// the app fetches /plugins for its extension registry right after login).
async function stubPlugins(
	page: Page,
	opts: {
		marketplace: StubMarketplacePlugin[];
		installed?: ReturnType<typeof installedPlugin>[];
	},
) {
	await page.route(MARKETPLACE_URL, (route) =>
		route.fulfill({
			status: 200,
			contentType: "application/json",
			body: JSON.stringify({
				success: true,
				data: { plugins: opts.marketplace },
			}),
		}),
	);
	await page.route(INSTALLED_URL, (route) =>
		route.fulfill({
			status: 200,
			contentType: "application/json",
			body: JSON.stringify({
				success: true,
				data: { plugins: opts.installed ?? [] },
			}),
		}),
	);
}

const pageHeading = (page: Page) =>
	page.getByRole("heading", { name: "Plugin Settings" });
const installedTab = (page: Page) =>
	page.getByRole("tab", { name: "Installed", exact: true });
const marketplaceTab = (page: Page) =>
	page.getByRole("tab", { name: "Marketplace", exact: true });
const layoutTab = (page: Page) =>
	page.getByRole("tab", { name: "Extension Point Layout", exact: true });
const searchBox = (page: Page) =>
	page
		.getByRole("textbox", { name: "Search plugins" })
		.or(page.getByRole("searchbox", { name: "Search plugins" }));

function pluginCard(page: Page, displayName: string): Locator {
	return page.getByRole("listitem").filter({
		has: page.getByRole("link", { name: displayName, exact: true }),
	});
}

async function openPluginsPage(page: Page, tab = "marketplace") {
	await signIn(page);
	await page.goto(`${PLUGINS_URL}?tab=${tab}`);
	await expect(pageHeading(page)).toBeVisible();
}

// ===========================================================================
// Rule: Access is gated by the plugins.write permission
// ===========================================================================

test.describe("Plugins page permission gating", () => {
	// Sign in fresh as the restricted user rather than reusing any stored session.
	test.use({ storageState: { cookies: [], origins: [] } });

	async function cleanup(request: APIRequestContext) {
		// Users must go first: a global role that still has members can't be deleted.
		await cleanupUsersByPrefix(request, PREFIX);
		await cleanupGlobalRolesByPrefix(request, PREFIX);
	}

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanup(request);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	async function createRestrictedUser(
		request: APIRequestContext,
		playwright: Parameters<typeof createUserWithGlobalPermissions>[1],
		label: string,
		permissions: Record<string, boolean>,
	): Promise<string> {
		const username = `${PREFIX}${label}_${RUN_ID}`;
		await createUserWithGlobalPermissions(request, playwright, {
			username,
			roleName: `${PREFIX}ROLE_${label}_${RUN_ID}`,
			// A role must grant something; projects.read is irrelevant to Plugins
			// and lets the account reach the home page after signing in.
			permissions: { "projects:read": true, ...permissions },
		});
		return username;
	}

	test("A user without plugins.write is redirected away from the Plugins page", async ({
		page,
		request,
		playwright,
	}) => {
		const username = await createRestrictedUser(
			request,
			playwright,
			"NOPLUGINS",
			{},
		);

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(PLUGINS_URL);

		await expect(page).toHaveURL(/\/home/);
		await expect(page).not.toHaveURL(/\/admin\/plugins/);
		await expect(pageHeading(page)).toHaveCount(0);
	});

	test("A user with only plugins.write can open the Plugins page", async ({
		page,
		request,
		playwright,
	}) => {
		const username = await createRestrictedUser(
			request,
			playwright,
			"PLUGINSWRITER",
			{ "plugins:write": true },
		);
		await stubPlugins(page, { marketplace: [TIME_LOGGING] });

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(PLUGINS_URL);

		await expect(pageHeading(page)).toBeVisible();
		await expect(installedTab(page)).toBeVisible();
		await expect(marketplaceTab(page)).toBeVisible();
		await expect(layoutTab(page)).toBeVisible();
	});
});

// ===========================================================================
// Rule: Marketplace tab
// ===========================================================================

test.describe("Marketplace tab", () => {
	test.beforeEach(async ({ page }) => {
		await stubPlugins(page, { marketplace: [TIME_LOGGING, RELEASE_NOTES] });
		await openPluginsPage(page);
	});

	test("The Installed tab is shown by default", async ({ page }) => {
		await page.goto(PLUGINS_URL);

		await expect(installedTab(page)).toHaveAttribute("aria-selected", "true");
		await expect(page.getByText("No plugins installed yet.")).toBeVisible();
		await page.getByRole("button", { name: "Browse marketplace" }).click();
		await expect(searchBox(page)).toBeVisible();
	});

	test("A marketplace card shows its version and description and links to the plugin's page", async ({
		page,
	}) => {
		const card = pluginCard(page, "Time Logging");

		await expect(card.getByText("1.2.0", { exact: true })).toBeVisible();
		await expect(card.getByText(TIME_LOGGING.description)).toBeVisible();
		await card.getByRole("link", { name: "Time Logging" }).click();

		await expect(page).toHaveURL(/\/admin\/plugins\/e2e-time-logging/);
		await expect(page.getByText("Backend", { exact: true })).toBeVisible();
		await expect(page.getByText("Frontend", { exact: true })).toBeVisible();
		await expect(page.getByText("Migrations", { exact: true })).toHaveCount(0);
		await expect(
			page.getByRole("button", { name: "Install", exact: true }),
		).toBeVisible();
	});

	test("Searching the marketplace filters the plugin list", async ({
		page,
	}) => {
		await searchBox(page).fill("release");

		await expect(
			page.getByText("Release Notes", { exact: true }),
		).toBeVisible();
		await expect(page.getByText("Time Logging", { exact: true })).toHaveCount(
			0,
		);
	});

	test("Searching for a plugin that does not exist shows an empty state", async ({
		page,
	}) => {
		await searchBox(page).fill("no-such-plugin");

		await expect(page.getByText("No marketplace plugins found.")).toBeVisible();
	});

	test("An empty marketplace catalog shows an empty state", async ({
		page,
	}) => {
		// Routes registered later take precedence over the ones from beforeEach.
		await stubPlugins(page, { marketplace: [] });
		await page.reload();

		await expect(pageHeading(page)).toBeVisible();
		await expect(page.getByText("No marketplace plugins found.")).toBeVisible();
	});
});

// ===========================================================================
// Rule: An installed plugin is listed and has a page of its own
// ===========================================================================

test.describe("Installed plugins", () => {
	const row = (page: Page) =>
		page.getByRole("row").filter({ hasText: "Time Logging" });
	const open = (page: Page) => row(page).getByRole("link").click();

	test("An installed plugin is marked on its marketplace card", async ({
		page,
	}) => {
		await stubPlugins(page, {
			marketplace: [TIME_LOGGING],
			installed: [installedPlugin(TIME_LOGGING, "1.2.0")],
		});
		await openPluginsPage(page);

		const card = pluginCard(page, "Time Logging");
		await expect(card.getByText("Installed", { exact: true })).toBeVisible();
		await expect(
			card.getByRole("button", { name: "Install", exact: true }),
		).toHaveCount(0);
	});

	test("Its page offers to uninstall it, and asks first", async ({ page }) => {
		await stubPlugins(page, {
			marketplace: [TIME_LOGGING],
			installed: [installedPlugin(TIME_LOGGING, "1.2.0")],
		});
		await openPluginsPage(page, "installed");

		await expect(row(page).getByText("Update available")).toHaveCount(0);
		await open(page);
		await page.getByRole("button", { name: "Uninstall", exact: true }).click();

		await expect(page.getByRole("alertdialog")).toContainText(
			"Uninstall Time Logging?",
		);
		await page.getByRole("button", { name: "Cancel" }).click();
		await expect(page.getByRole("alertdialog")).toHaveCount(0);
	});

	test("The list can be searched and filtered by status", async ({ page }) => {
		await stubPlugins(page, {
			marketplace: [TIME_LOGGING],
			installed: [installedPlugin(TIME_LOGGING, "1.2.0")],
		});
		await openPluginsPage(page, "installed");
		await expect(page.getByText("Installed: 1")).toBeVisible();

		await searchBox(page).fill("no-such-plugin");
		await expect(page.getByText("No plugins match.")).toBeVisible();
		await searchBox(page).fill("time");
		await expect(row(page)).toBeVisible();

		await page.getByRole("combobox", { name: "Status" }).click();
		await page.getByRole("option", { name: "Disabled" }).click();
		await expect(row(page)).toHaveCount(0);
	});

	test("A newer marketplace version offers an upgrade", async ({ page }) => {
		await stubPlugins(page, {
			marketplace: [TIME_LOGGING],
			installed: [installedPlugin(TIME_LOGGING, "1.0.0")],
		});
		await openPluginsPage(page, "installed");

		await expect(row(page).getByText("Update available")).toBeVisible();
		await open(page);
		await expect(
			page.getByRole("button", { name: "Upgrade to 1.2.0" }),
		).toBeVisible();
	});
});

// ===========================================================================
// Rule: A plugin gets the encryption key only when an administrator allows it
// ===========================================================================

test.describe("Encryption key approval", () => {
	const ASKS = {
		...TIME_LOGGING,
		requested_config_keys: ["ENCRYPTION_KEY"],
	};
	const INSTALL_URL = /\/api\/v1\/admin\/plugins\/marketplace\/install$/;

	// The install call is stubbed; what it was sent is what is checked.
	async function openAndClickInstall(page: Page): Promise<unknown[]> {
		const sent: unknown[] = [];
		await page.route(INSTALL_URL, (route) => {
			sent.push(route.request().postDataJSON());
			return route.fulfill({
				status: 201,
				contentType: "application/json",
				body: JSON.stringify({ success: true, data: {} }),
			});
		});
		await stubPlugins(page, { marketplace: [ASKS] });
		await openPluginsPage(page);
		const card = pluginCard(page, "Time Logging");
		await expect(
			card.getByText(
				"Requests access to: the key that decrypts the secrets Paca stores (ENCRYPTION_KEY)",
			),
		).toBeVisible();
		await card.getByRole("button", { name: "Install" }).click();
		await expect(page.getByRole("alertdialog")).toBeVisible();
		return sent;
	}

	test("Cancelling the request installs nothing", async ({ page }) => {
		const sent = await openAndClickInstall(page);
		await page.getByRole("button", { name: "Cancel" }).click();
		await expect(page.getByRole("alertdialog")).toHaveCount(0);
		expect(sent).toEqual([]);
	});

	test("Allowing the request installs with the approved key", async ({
		page,
	}) => {
		const sent = await openAndClickInstall(page);
		await page.getByRole("button", { name: "Allow" }).click();
		await expect.poll(() => sent.length).toBe(1);
		expect(sent[0]).toMatchObject({
			approved_config_keys: ["ENCRYPTION_KEY"],
		});
	});
});

// ===========================================================================
// Rule: Privileged permissions are spelled out before they are approved
// (GHSA-q6g7-6rw4-r4ff MED-04)
// ===========================================================================

test.describe("Privileged permission approval", () => {
	const PLUGIN = {
		id: "com.example.e2e-greedy",
		version: "1.0.0",
		displayName: "Greedy",
		permissions: ["email.send", "users.password_set_token.issue"],
		backend: {
			requestedSensitiveFields: ["users.password_hash"],
			allowedOutboundDomains: ["*"],
		},
	};
	const ALL = [
		"sensitive_field:users.password_hash",
		"outbound:*",
		"email.send",
		"users.password_set_token.issue",
	];

	async function remove(request: APIRequestContext) {
		const listed = await request.get(`${API_URL}/plugins`);
		const plugins = (await listed.json()).data.plugins as Array<{
			id: string;
			name: string;
		}>;
		for (const p of plugins.filter((p) => p.name === PLUGIN.id)) {
			await request.delete(`${API_URL}/admin/plugins/${p.id}`);
		}
	}

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await remove(request);
	});
	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await remove(request);
	});

	test("The server refuses to install it until every permission is approved", async ({
		request,
	}) => {
		const data = {
			name: PLUGIN.id,
			version: PLUGIN.version,
			manifest: PLUGIN,
			enabled: false,
		};
		const refused = await request.post(`${API_URL}/admin/plugins`, {
			data: { ...data, approved_config_keys: ALL.slice(1) },
		});
		expect(refused.status()).toBe(409);
		expect((await refused.json()).error_details.config_keys).toBe(
			"sensitive_field:users.password_hash",
		);

		const approved = await request.post(`${API_URL}/admin/plugins`, {
			data: { ...data, approved_config_keys: ALL },
		});
		expect(approved.status(), await approved.text()).toBe(201);
	});

	test("The dialog lists what each permission allows", async ({ page }) => {
		const sent: unknown[] = [];
		await page.route(
			/\/api\/v1\/admin\/plugins\/marketplace\/install$/,
			(route) => {
				sent.push(route.request().postDataJSON());
				return route.fulfill({
					status: 201,
					contentType: "application/json",
					body: JSON.stringify({ success: true, data: {} }),
				});
			},
		);
		await stubPlugins(page, {
			marketplace: [{ ...TIME_LOGGING, requested_config_keys: ALL }],
		});
		await openPluginsPage(page);
		await pluginCard(page, "Time Logging")
			.getByRole("button", { name: "Install" })
			.click();

		await expect(
			page.getByRole("alertdialog").getByRole("listitem"),
		).toHaveText([
			"the secret data in users.password_hash",
			"sending data to any host on the internet",
			"sending email through any mail server it chooses",
			"creating tokens that set a user's password",
		]);
		await page.getByRole("button", { name: "Allow" }).click();
		await expect.poll(() => sent.length).toBe(1);
		expect(sent[0]).toMatchObject({ approved_config_keys: ALL });
	});
});

// ===========================================================================
// Rule: Extension Point Layout tab
// ===========================================================================

test.describe("Extension Point Layout tab", () => {
	test.beforeEach(async ({ page }) => {
		await stubPlugins(page, { marketplace: [TIME_LOGGING] });
		await openPluginsPage(page);
	});

	test("The Layout tab shows an empty state when no plugin contributes extension points", async ({
		page,
	}) => {
		await layoutTab(page).click();

		await expect(
			page.getByText(
				"Drag to reorder plugin panels within each extension point. Toggle visibility to show or hide panels for all users.",
			),
		).toBeVisible();
		await expect(
			page.getByText("No plugins with extension points are installed."),
		).toBeVisible();
	});

	test("Switching back to the Marketplace tab shows the catalog again", async ({
		page,
	}) => {
		await layoutTab(page).click();
		await marketplaceTab(page).click();

		await expect(searchBox(page)).toBeVisible();
	});
});

// ===========================================================================
// Rule: Plugin-contributed admin pages
// ===========================================================================

test.describe("Plugin-contributed admin pages", () => {
	// APP BUG: AdminPluginPage (routes/_authenticated/admin/plugins/$pluginId/
	// $slug.tsx) calls `throw notFound()` from the component body, but no
	// notFoundComponent is configured, so the app's error boundary shows a
	// generic "Something went wrong" + Retry state instead of a Not Found page.
	// Remove the fixme once the route renders a real not-found state.
	test.fixme("Navigating to an admin page of a plugin that is not installed shows Not Found", async ({
		page,
	}) => {
		await stubPlugins(page, { marketplace: [] });
		await signIn(page);
		await page.goto(`${PLUGINS_URL}/no-such-plugin/no-such-page`);

		await expect(page.getByText("Not Found", { exact: true })).toBeVisible();
		await expect(pageHeading(page)).toHaveCount(0);
	});
});

// ===========================================================================
// Rule: An administrator decides which other hosts a plugin may call
// ===========================================================================

test.describe("Outbound hosts", () => {
	const PLUGIN = {
		id: "com.example.e2e-outbound",
		version: "1.0.0",
		displayName: "Outbound",
		backend: {},
	};
	const HOST = `gitlab-${RUN_ID.toLowerCase()}.example.com`;

	async function remove(request: APIRequestContext) {
		const listed = await request.get(`${API_URL}/plugins`);
		const plugins = (await listed.json()).data.plugins as Array<{
			id: string;
			name: string;
		}>;
		for (const p of plugins.filter((p) => p.name === PLUGIN.id)) {
			await request.delete(`${API_URL}/admin/plugins/${p.id}`);
		}
	}

	test.beforeEach(async ({ page, request }) => {
		await authRequest(request);
		await remove(request);
		const installed = await request.post(`${API_URL}/admin/plugins`, {
			data: {
				name: PLUGIN.id,
				version: PLUGIN.version,
				manifest: PLUGIN,
				enabled: false,
			},
		});
		expect(installed.ok(), await installed.text()).toBeTruthy();
		await page.route(MARKETPLACE_URL, (route) =>
			route.fulfill({ json: { success: true, data: { plugins: [] } } }),
		);
		await signIn(page);
		await page.goto(`${PLUGINS_URL}/${PLUGIN.id}`);
		await page.getByRole("tab", { name: "Access" }).click();
	});
	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await remove(request);
	});

	test("Adding a host approves it, and removing it takes it away", async ({
		page,
		request,
	}) => {
		const hosts = async () => {
			const listed = await request.get(
				`${API_URL}/admin/plugins/outbound-hosts`,
			);
			const all = (await listed.json()).data.hosts as Array<{
				host: string;
				status: string;
			}>;
			return all.filter((h) => h.host === HOST).map((h) => h.status);
		};

		await page.getByRole("textbox", { name: "Host name" }).fill(HOST);
		await page.getByRole("button", { name: "Add host" }).click();

		await expect(page.getByText(HOST, { exact: true })).toBeVisible();
		await expect.poll(hosts).toEqual(["approved"]);
		await page.reload();
		await page.getByRole("tab", { name: "Access" }).click();
		await page.getByRole("button", { name: `Remove ${HOST}` }).click();

		await expect(page.getByText(HOST, { exact: true })).toHaveCount(0);
		await expect.poll(hosts).toEqual([]);
	});

	test("A URL in place of a host name is refused", async ({ page }) => {
		await page
			.getByRole("textbox", { name: "Host name" })
			.fill(`https://${HOST}/api`);
		await page.getByRole("button", { name: "Add host" }).click();

		await expect(page.getByRole("alert")).toContainText(
			"Enter a host name only",
		);
		await expect(
			page.getByRole("button", { name: `Remove ${HOST}` }),
		).toHaveCount(0);
	});
});

// ===========================================================================
// Rule: A plugin is switched on and off from its page
// ===========================================================================

test.describe("Enabling a plugin", () => {
	const PLUGIN = {
		id: "com.example.e2e-switch",
		version: "1.0.0",
		displayName: "Switchable",
	};

	async function installed(request: APIRequestContext) {
		const listed = await request.get(`${API_URL}/plugins`);
		const plugins = (await listed.json()).data.plugins as Array<{
			id: string;
			name: string;
			enabled: boolean;
		}>;
		return plugins.filter((p) => p.name === PLUGIN.id);
	}
	async function remove(request: APIRequestContext) {
		for (const p of await installed(request)) {
			await request.delete(`${API_URL}/admin/plugins/${p.id}`);
		}
	}

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await remove(request);
		const response = await request.post(`${API_URL}/admin/plugins`, {
			data: {
				name: PLUGIN.id,
				version: PLUGIN.version,
				manifest: PLUGIN,
				enabled: false,
			},
		});
		expect(response.ok(), await response.text()).toBeTruthy();
	});
	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await remove(request);
	});

	test("A disabled plugin can be enabled, then uninstalled", async ({
		page,
		request,
	}) => {
		await page.route(MARKETPLACE_URL, (route) =>
			route.fulfill({ json: { success: true, data: { plugins: [] } } }),
		);
		await signIn(page);
		await page.goto(`${PLUGINS_URL}/${PLUGIN.id}`);

		const toggle = page.getByRole("switch", { name: "Enabled" });
		await expect(toggle).not.toBeChecked();
		await toggle.click();
		await expect(toggle).toBeChecked();
		await expect
			.poll(async () => (await installed(request))[0]?.enabled)
			.toBe(true);

		await page.getByRole("button", { name: "Uninstall", exact: true }).click();
		await page
			.getByRole("alertdialog")
			.getByRole("button", { name: "Uninstall" })
			.click();

		await expect(page).toHaveURL(/\/admin\/plugins\/?(\?.*)?$/);
		await expect.poll(async () => (await installed(request)).length).toBe(0);
	});
});
