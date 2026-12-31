// spec: features/docs/ask-to-complete.feature
// seed: tests/seed.spec.ts
//
// Asking a teammate to complete a document assigns them a task that links to
// it, and notifies them like any other assignment.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	addProjectMember,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithPassword,
	editDocument,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";

const PREFIX = "E2E_DOCASK_";
const RUN_ID = newRunId();
const ASK = "Ask a teammate to complete";
const TEAMMATE = "Ann Lee";

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
}

test.beforeEach(({ request }) => cleanup(request));
test.afterEach(({ request }) => cleanup(request));

async function setUp(
	request: APIRequestContext,
	playwright: Parameters<typeof createUserWithPassword>[1],
	role: "Editor" | "Viewer",
) {
	await authRequest(request);
	const projectId = await createProject(request, `${PREFIX}${role}_${RUN_ID}`);
	const res = await request.post(`${API_URL}/projects/${projectId}/docs`, {
		data: {
			title: "Release plan",
			content: [
				{
					type: "paragraph",
					content: [{ type: "text", text: "To be written", styles: {} }],
				},
			],
		},
	});
	expect(res.ok()).toBeTruthy();
	const docId = (await res.json()).data.id as string;
	const username = `${PREFIX}${role}_${RUN_ID}`;
	const userId = await createUserWithPassword(request, playwright, {
		username,
		fullName: TEAMMATE,
	});
	await addProjectMember(request, projectId, userId, [
		await projectRoleIdByName(request, projectId, role),
	]);
	return {
		username,
		docUrl: `${BASE_URL}/projects/${projectId}/docs/${docId}`,
	};
}

test("the teammate is assigned a task that leads to the document", async ({
	page,
	browser,
	request,
	playwright,
}) => {
	test.slow(); // two sign-ins
	const { username, docUrl } = await setUp(request, playwright, "Editor");

	await signIn(page);
	await page.goto(docUrl);
	await page.getByRole("button", { name: ASK }).click();
	const dialog = page.getByRole("dialog", { name: ASK });
	await expect(
		dialog.getByRole("button", { name: "Create task" }),
	).toBeDisabled();
	await dialog.getByRole("button", { name: "Choose a team member" }).click();
	await page.getByText(TEAMMATE, { exact: true }).click();
	await dialog.getByLabel("Message (optional)").fill("Add the rollback steps");
	await dialog.getByLabel("Due date (optional)").fill("2030-01-15");
	await dialog.getByRole("button", { name: "Create task" }).click();
	await expect(page.getByText(`Task created for ${TEAMMATE}`)).toBeVisible();
	await expect(dialog).toHaveCount(0);

	const context = await browser.newContext();
	try {
		const mate = await context.newPage();
		await signIn(mate, username, RESTRICTED_PASSWORD);
		await mate.getByRole("button", { name: /notifications/i }).click();
		await mate.getByText("Complete “Release plan”").first().click();
		await expect(mate).toHaveURL(/\/tasks\//);
		await expect(mate.getByText("Add the rollback steps")).toBeVisible();
		await expect(mate.getByText(/Jan 15/).first()).toBeVisible();

		const link = mate.getByRole("link", {
			name: "Release plan",
			exact: true,
		});
		await expect(link).toHaveAttribute("href", docUrl);
		await mate.goto(docUrl);
		await editDocument(mate);
	} finally {
		await context.close();
	}
});

test("someone who may not create tasks is not offered it", async ({
	page,
	request,
	playwright,
}) => {
	const { username, docUrl } = await setUp(request, playwright, "Viewer");
	await signIn(page, username, RESTRICTED_PASSWORD);
	await page.goto(docUrl);
	await expect(page.locator(".bn-editor").first()).toContainText(
		"To be written",
	);
	await expect(page.getByRole("button", { name: "Copy link" })).toBeVisible();
	await expect(page.getByRole("button", { name: ASK })).toHaveCount(0);
});
