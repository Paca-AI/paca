// spec: features/projects/import-n8n.feature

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

const PROJECT_PREFIX = "E2E_IMPORT_N8N_";
const RUN_ID = newRunId();
const SECRET = "canary-token";

const schedule = {
	name: "Every morning",
	type: "n8n-nodes-base.scheduleTrigger",
	typeVersion: 1.2,
	position: [0, 0],
	parameters: {
		rule: { interval: [{ triggerAtHour: 9, triggerAtMinute: 30 }] },
	},
};
const isBug = {
	name: "Is it a bug?",
	type: "n8n-nodes-base.if",
	typeVersion: 2.2,
	position: [240, 0],
	parameters: {
		conditions: {
			combinator: "and",
			options: { caseSensitive: true, typeValidation: "strict", version: 2 },
			conditions: [
				{
					leftValue: "={{ $json.title }}",
					rightValue: "bug",
					operator: { type: "string", operation: "contains" },
				},
			],
		},
	},
};
const notify = {
	name: "Notify",
	type: "n8n-nodes-base.httpRequest",
	typeVersion: 4.2,
	position: [480, -100],
	parameters: {
		method: "POST",
		url: "https://example.com/hook",
		sendHeaders: true,
		headerParameters: {
			parameters: [{ name: "Authorization", value: `Bearer ${SECRET}` }],
		},
	},
};
const hold = {
	name: "Hold",
	type: "n8n-nodes-base.wait",
	typeVersion: 1.1,
	position: [480, 100],
	parameters: { amount: 2, unit: "hours" },
};
const to = (node: string) => [{ node, type: "main", index: 0 }];

const WORKFLOW = {
	name: "Morning triage",
	nodes: [schedule, isBug, notify, hold],
	connections: {
		"Every morning": { main: [to("Is it a bug?")] },
		"Is it a bug?": { main: [to("Notify"), to("Hold")] },
	},
	settings: { timezone: "Europe/Berlin" },
};

test.describe("Import an n8n workflow", () => {
	let projectId: string;

	test.beforeEach(async ({ page, request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
		projectId = await createProject(request, `${PROJECT_PREFIX}${RUN_ID}`);
		await signIn(page);
	});

	test.afterEach(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	});

	async function chooseWorkflow(page: Page, workflow: unknown) {
		await page.goto(`${BASE_URL}/projects/${projectId}/automation`);
		await page.getByRole("button", { name: "Import from n8n" }).click();
		const dialog = page.getByRole("dialog");
		await dialog.getByLabel("n8n workflow file").setInputFiles({
			name: "workflow.json",
			mimeType: "application/json",
			buffer: Buffer.from(JSON.stringify(workflow)),
		});
		return dialog;
	}

	test("previews a workflow and creates an inactive automation", async ({
		page,
		request,
	}) => {
		const dialog = await chooseWorkflow(page, WORKFLOW);
		await expect(dialog.getByText("Cron schedule")).toBeVisible();
		await expect(dialog.getByText("true → Notify")).toBeVisible();
		await expect(dialog.getByText("else → Hold")).toBeVisible();
		await expect(
			dialog.getByText("Notify: header Authorization"),
		).toBeVisible();
		await expect(dialog).not.toContainText(SECRET);

		await dialog.getByRole("button", { name: "Import", exact: true }).click();
		await dialog.getByText("Open automation").click();
		await expect(page.locator(".react-flow__node")).toHaveCount(4);
		await expect(page.locator(".react-flow__edge")).toHaveCount(3);

		const id = page.url().split("/").pop();
		const response = await request.get(
			`${API_URL}/projects/${projectId}/automations/${id}`,
		);
		const { data } = await response.json();
		expect(JSON.stringify(data)).not.toContain(SECRET);
		expect(JSON.stringify(data)).toContain('"cron_expression":"30 9 * * *"');
		expect(JSON.stringify(data)).toContain('"status":"inactive"');
	});

	test("names the steps that are not supported and imports nothing", async ({
		page,
		request,
	}) => {
		const dialog = await chooseWorkflow(page, {
			...WORKFLOW,
			nodes: [
				schedule,
				isBug,
				{ ...notify, type: "n8n-nodes-base.slack" },
				{ ...hold, disabled: true },
			],
		});
		await expect(
			dialog.getByText("Notify: this node type has no equivalent in Paca"),
		).toBeVisible();
		await expect(dialog.getByText(/^Hold: the node is disabled/)).toBeVisible();
		await expect(
			dialog.getByRole("button", { name: "Import", exact: true }),
		).toBeDisabled();

		const response = await request.get(
			`${API_URL}/projects/${projectId}/automations`,
		);
		expect((await response.json()).data.items).toHaveLength(0);
	});

	test("asks for another name instead of replacing an automation", async ({
		page,
		request,
	}) => {
		await request.post(`${API_URL}/projects/${projectId}/automations`, {
			data: { name: "Morning triage" },
		});
		const dialog = await chooseWorkflow(page, WORKFLOW);
		const importButton = dialog.getByRole("button", {
			name: "Import",
			exact: true,
		});
		await expect(
			dialog.getByText("An automation named “Morning triage” already exists"),
		).toBeVisible();
		await expect(importButton).toBeDisabled();

		await dialog.getByLabel("Automation name").fill("Morning triage 2");
		await importButton.click();
		await expect(dialog.getByText("Workflow imported")).toBeVisible();
		await dialog.getByRole("button", { name: "Done" }).click();
		await expect(
			page.getByText("Morning triage", { exact: true }),
		).toBeVisible();
		await expect(
			page.getByText("Morning triage 2", { exact: true }),
		).toBeVisible();
	});
});
