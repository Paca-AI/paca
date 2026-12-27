// A plugin's remoteEntryUrl is import()ed into the signed-in app, and its
// routes answer from the app's own origin (GHSA-q6g7 HIGH-08).
//
// The install check runs against the real API. The host's own check is for
// manifests stored before the API had one, so those are stubbed in the plugin
// list with page.route. Proxy responses need a real WASM plugin and are covered
// by services/api/test/e2e/plugin_active_content_test.go.

import { expect, type Page, test } from "@playwright/test";
import { API_URL, BASE_URL, signIn } from "../helpers/e2e-api";

const UNSAFE = [
	["proxy", "/api/v1/plugins/com.example.x/entry.js"],
	["data", "data:text/javascript,window.__pacaPwned=true"],
	["http", "http://evil.example.test/remoteEntry.js"],
	["traversal", "/plugins/%2e%2e/api/v1/plugins/x/entry.js"],
] as const;

async function stubPluginList(page: Page, remoteEntryUrl: string) {
	const id = "00000000-0000-4000-8000-0000000e2e08";
	await page.route(/\/api\/v1\/plugins(\?.*)?$/, (route) =>
		route.fulfill({
			json: {
				success: true,
				data: {
					plugins: [
						{
							id,
							name: "e2e-remote-entry",
							version: "1.0.0",
							enabled: true,
							installed_at: "2026-01-01T00:00:00Z",
							updated_at: "2026-01-01T00:00:00Z",
							manifest: {
								id: "com.example.e2e-remote-entry",
								displayName: "E2E remote entry",
								version: "1.0.0",
								frontend: {
									remoteEntryUrl,
									extensionPoints: [
										{ point: "user.settings.tab", component: "Tab" },
									],
									navItems: [],
								},
							},
							extension_settings: [],
						},
					],
				},
			},
		}),
	);
}

test.describe("Plugin remote entry URLs", () => {
	test.use({ storageState: { cookies: [], origins: [] } });

	test("the API refuses to install a plugin with an unsafe URL", async ({
		request,
	}) => {
		const login = await request.post(`${API_URL}/auth/login`, {
			data: {
				username: process.env.E2E_USERNAME ?? "admin",
				password: process.env.E2E_PASSWORD ?? "e2e-admin-password",
			},
		});
		expect(login.ok()).toBeTruthy();

		for (const [label, remoteEntryUrl] of UNSAFE) {
			const name = `com.example.e2e-unsafe-${label}`;
			const response = await request.post(`${API_URL}/admin/plugins`, {
				data: {
					name,
					version: "1.0.0",
					enabled: false,
					manifest: {
						id: name,
						displayName: name,
						version: "1.0.0",
						frontend: { remoteEntryUrl },
					},
				},
			});
			expect(response.status(), label).toBe(400);
			expect(await response.text()).toContain("remoteEntryUrl");
		}
	});

	for (const [label, remoteEntryUrl] of UNSAFE) {
		test(`the app never loads a stored ${label} URL`, async ({ page }) => {
			await stubPluginList(page, remoteEntryUrl);
			const requested: string[] = [];
			page.on("request", (r) => requested.push(r.url()));
			const refused = page.waitForEvent("console", (m) =>
				m.text().includes("remoteEntryUrl is not allowed"),
			);

			await signIn(page);
			await page.goto(`${BASE_URL}/settings`);
			await refused;

			expect(requested.filter((u) => u.includes("entry.js"))).toEqual([]);
			expect(await page.evaluate(() => "__pacaPwned" in window)).toBe(false);
		});
	}
});
