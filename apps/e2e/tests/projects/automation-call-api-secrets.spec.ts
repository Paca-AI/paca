// spec: features/projects/automation.feature
//
// GHSA-q6g7-6rw4-r4ff MED-03: a call_api node's header values and body are
// write-only. The builder shows them as *** and saving the node keeps them.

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

const PROJECT_PREFIX = "E2E_CALLAPI_SECRETS_";
const RUN_ID = newRunId();

test.describe("Automation call_api secrets", () => {
	let automationPath: string;
	let builderURL: string;
	let nodeId: string;

	test.beforeEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}${RUN_ID}`,
		);
		const created = await request.post(
			`${API_URL}/projects/${projectId}/automations`,
			{ data: { name: "Hook" } },
		);
		const automationId = (await created.json()).data.id as string;
		automationPath = `${API_URL}/projects/${projectId}/automations/${automationId}`;
		builderURL = `${BASE_URL}/projects/${projectId}/automation/${automationId}`;
		const node = await request.post(`${automationPath}/nodes`, {
			data: {
				kind: "action",
				type: "call_api",
				config: {
					method: "POST",
					url: "https://example.com/hook",
					headers: { Authorization: "Bearer canary-token" },
					body: "canary-body",
				},
				pos_x: 120,
				pos_y: 120,
			},
		});
		expect(node.status()).toBe(201);
		nodeId = (await node.json()).data.id as string;
	});

	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	});

	async function openNode(page: Page) {
		await signIn(page);
		await page.goto(builderURL);
		await page.locator(".react-flow__node").first().click();
		await expect(
			page.getByText("Saved header values and the body are hidden", {
				exact: false,
			}),
		).toBeVisible();
	}

	test("shows stored values as *** and keeps them on save", async ({
		page,
		request,
	}) => {
		await openNode(page);
		await expect(page.getByPlaceholder("Value")).toHaveValue("***");
		await expect(page.locator("textarea")).toHaveValue("***");
		await expect(page.getByText("canary")).toHaveCount(0);

		const saved = page.waitForResponse(
			(r) =>
				r.url().endsWith(`/nodes/${nodeId}`) && r.request().method() === "PATCH",
		);
		await page.getByRole("button", { name: "Save", exact: true }).click();
		const response = await saved;
		expect(response.status()).toBe(200);
		expect(await response.text()).not.toContain("canary");

		await authRequest(request);
		const graph = await request.get(automationPath);
		expect(await graph.text()).not.toContain("canary");
	});

	test("refuses to move stored values to another URL", async ({ page }) => {
		await openNode(page);
		await page
			.locator('input[value="https://example.com/hook"]')
			.fill("https://elsewhere.example.com/hook");
		await page.getByRole("button", { name: "Save", exact: true }).click();
		await expect(
			page.getByText("requires entering the stored header values", {
				exact: false,
			}),
		).toBeVisible();
	});
});
