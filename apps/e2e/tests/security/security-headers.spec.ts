// The gateway's security headers (GHSA-q6g7 MED-08): the web app runs under a
// Content-Security-Policy that refuses inline script, and the API grants no
// other origin a CORS read. HSTS over https is covered by
// scripts/tests/test_caddy_security_headers.py; this stack is plain http.

import { expect, type Page, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const TEST_PREFIX = "E2E_HEADERS_";
const RUN_ID = newRunId();

type Violations = string[];

/** Every CSP violation of the page, as "directive blocked-uri". */
async function recordViolations(page: Page): Promise<Violations> {
	const violations: Violations = [];
	await page.exposeFunction("__cspViolation", (v: string) =>
		violations.push(v),
	);
	await page.addInitScript(() => {
		document.addEventListener("securitypolicyviolation", (e) => {
			(
				window as Window & { __cspViolation?: (v: string) => void }
			).__cspViolation?.(`${e.effectiveDirective} ${e.blockedURI}`);
		});
	});
	// Workers report to the console only.
	page.on("console", (m) => {
		if (m.text().includes("Content Security Policy")) {
			violations.push(m.text());
		}
	});
	return violations;
}

test.describe("Security headers", () => {
	test.use({ storageState: { cookies: [], origins: [] } });
	test.afterAll(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, `${TEST_PREFIX}${RUN_ID}`);
	});

	test("the web app has a policy and no HSTS over plain http", async ({
		request,
	}) => {
		const headers = (await request.get(`${BASE_URL}/`)).headers();
		const policy = headers["content-security-policy"];
		expect(policy).toContain("default-src 'self'");
		expect(policy).toContain("frame-ancestors 'none'");
		expect(policy.match(/script-src [^;]*/)?.[0]).not.toContain(
			"'unsafe-inline'",
		);
		expect(headers["strict-transport-security"]).toBeUndefined();
	});

	test("the API grants another origin no CORS read", async ({ request }) => {
		const response = await request.get(`${API_URL}/auth/sso/providers`, {
			headers: { Origin: "https://evil.example.com" },
		});
		expect(response.headers()["access-control-allow-origin"]).toBeUndefined();

		const discovery = await request.get(
			`${BASE_URL}/.well-known/oauth-authorization-server`,
			{ headers: { Origin: "https://client.example.com" } },
		);
		expect(discovery.headers()["access-control-allow-origin"]).toBe("*");
	});

	test("the app's pages raise no violation", async ({ page, request }) => {
		// Twelve page loads, each waiting for the network to go quiet.
		test.slow();
		await authRequest(request);
		const projectId = await createProject(
			request,
			`${TEST_PREFIX}${RUN_ID}_pages`,
		);
		const violations = await recordViolations(page);
		await page.emulateMedia({ colorScheme: "dark" });
		await signIn(page);
		// boot.js ran before paint.
		await expect(page.locator("html")).toHaveClass(/\bdark\b/);

		const project = `/projects/${projectId}`;
		for (const path of [
			"/home",
			"/account/preferences",
			"/admin/settings",
			"/admin/plugins",
			"/conversations",
			"/files",
			project,
			`${project}/docs`,
			`${project}/files`,
			`${project}/agents`,
			`${project}/environments`,
			`${project}/settings`,
		]) {
			await page.goto(`${BASE_URL}${path}`);
			await page.waitForLoadState("networkidle");
			await expect(page.getByText("Not Found", { exact: true })).toHaveCount(0);
		}
		expect(violations).toEqual([]);
	});

	test("injected script does not run", async ({ page }) => {
		const violations = await recordViolations(page);
		await signIn(page);
		await page.evaluate(() => {
			const holder = document.createElement("div");
			holder.innerHTML =
				'<img src="/nope.png" onerror="window.__pacaPwned=1">' +
				'<a id="pwn-link" href="javascript:window.__pacaPwned=2">x</a>' +
				'<iframe srcdoc="<script>parent.__pacaPwned=3</script>"></iframe>';
			document.body.append(holder);
			const script = document.createElement("script");
			script.textContent = "window.__pacaPwned=4";
			document.body.append(script);
			document.getElementById("pwn-link")?.click();
		});
		await expect
			.poll(() => violations.filter((v) => v.startsWith("script-src")).length)
			.toBeGreaterThanOrEqual(3);
		expect(await page.evaluate(() => "__pacaPwned" in window)).toBe(false);
	});

	// Storage (S3), avatars and images in Markdown can live on any host.
	test("images and requests to other hosts are allowed", async ({ page }) => {
		const png = Buffer.from(
			"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAAC0lEQVR4nGNgAAIAAAUAAXpeqz8AAAAASUVORK5CYII=",
			"base64",
		);
		const hosts = [
			"https://assets.example.test",
			"http://storage.example.test:9000",
		];
		for (const host of hosts) {
			await page.route(`${host}/**`, (route) =>
				route.fulfill({
					contentType: "image/png",
					headers: { "Access-Control-Allow-Origin": "*" },
					body: png,
				}),
			);
		}
		const violations = await recordViolations(page);
		await signIn(page);
		const loaded = await page.evaluate(async (hosts) => {
			for (const host of hosts) {
				const img = new Image();
				img.src = `${host}/a.png`;
				await img.decode();
				await fetch(`${host}/b.png`);
				await fetch(`${host}/c.png`, { method: "PUT", body: "x" });
			}
			return true;
		}, hosts);
		expect(loaded).toBe(true);
		expect(violations).toEqual([]);
	});

	test("a plugin served from another https host still loads", async ({
		page,
	}) => {
		const remoteEntryUrl = "https://cdn.example.test/remoteEntry.js";
		await page.route(remoteEntryUrl, (route) =>
			route.fulfill({
				contentType: "text/javascript",
				headers: { "Access-Control-Allow-Origin": "*" },
				body: "window.__pacaRemoteRan=true;export function init(){}export async function get(){return ()=>({default:()=>null})}",
			}),
		);
		const id = "00000000-0000-4000-8000-0000000e2e18";
		await page.route(/\/api\/v1\/plugins(\?.*)?$/, (route) =>
			route.fulfill({
				json: {
					success: true,
					data: {
						plugins: [
							{
								id,
								name: "e2e-csp",
								version: "1.0.0",
								enabled: true,
								installed_at: "2026-01-01T00:00:00Z",
								updated_at: "2026-01-01T00:00:00Z",
								manifest: {
									id: "com.example.e2e-csp",
									displayName: "E2E CSP",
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
		const violations = await recordViolations(page);
		await signIn(page);
		await page.goto(`${BASE_URL}/account/preferences`);
		await page.waitForFunction(() => "__pacaRemoteRan" in window);
		expect(violations).toEqual([]);
	});
});
