// spec: GHSA-q6g7-6rw4-r4ff MED-09 (open redirect in portForwardUrl)
// seed: tests/seed.spec.ts
//
// A page comment's "Open" button goes to the port forward's preview at the
// comment's page_path, which is stored as whoever made the comment sent it.
// It must never lead to another host.
//
// The e2e stack has no PORT_FORWARD_HOST and no sandbox to forward from, so
// the deployment config, the port forward and the comment are stubbed.

import { expect, test } from "@playwright/test";
import {
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_PVRD_";
const HOST = "preview.example.test";

const PAGES = [
	{
		pagePath: "@evil.example.test/phish",
		opens: `http://${HOST}:4100/@evil.example.test/phish`,
	},
	{ pagePath: "/cart?step=2", opens: `http://${HOST}:4100/cart?step=2` },
];

test.describe("Opening a comment's preview page", () => {
	test.beforeEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
	});

	for (const { pagePath, opens } of PAGES) {
		test(`stays on the preview host for ${pagePath}`, async ({
			page,
			request,
		}) => {
			await authRequest(request);
			const projectId = await createProject(request, `${PREFIX}${newRunId()}`);

			await page.addInitScript(() => {
				const opened: string[] = [];
				Object.assign(window, { __opened: opened });
				window.open = (url) => {
					opened.push(String(url));
					return null;
				};
			});
			await page.route("**/api/v1/environments/config", (route) =>
				route.fulfill({
					json: {
						data: {
							ssh_bastion_host: "",
							port_forward_host: HOST,
							docker_in_sandbox: false,
						},
					},
				}),
			);
			await page.route("**/port-forwards/pf1", (route) =>
				route.fulfill({
					json: { data: { id: "pf1", label: "web", host_port: 4100 } },
				}),
			);
			await page.route("**/port-forwards/pf1/annotations/a1", (route) =>
				route.fulfill({
					json: {
						data: {
							id: "a1",
							project_id: projectId,
							environment_id: "e1",
							port_forward_id: "pf1",
							page_path: pagePath,
							element_selector: "#buy",
							element_selector_fallbacks: [],
							bounding_box: { x: 0, y: 0, width: 1, height: 1 },
							element_snapshot: { tag: "button" },
							console_errors: [],
							failed_requests: [],
							screenshot_file_id: null,
							body: "This button does nothing",
							status: "open",
							task_id: null,
							created_by: "u1",
							created_by_name: "Someone",
							created_by_username: "someone",
							resolved_by: null,
							resolved_at: null,
							created_at: "2026-01-01T00:00:00Z",
							updated_at: "2026-01-01T00:00:00Z",
							comments: [],
						},
					},
				}),
			);

			await signIn(page);
			await page.goto(
				`${BASE_URL}/projects/${projectId}/environments/e1/port-forwards/pf1/comments/a1`,
			);
			await page.getByRole("button", { name: "Open", exact: true }).click();

			const opened = await page.evaluate(
				() => (window as unknown as { __opened: string[] }).__opened,
			);
			// The app's own protocol is used; the e2e stack is plain http.
			expect(opened).toEqual([opens]);
			expect(new URL(opened[0]).host).toBe(`${HOST}:4100`);
		});
	}
});
