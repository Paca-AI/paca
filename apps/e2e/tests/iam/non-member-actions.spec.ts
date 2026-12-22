// spec: features/iam/non-member-actions.feature
// seed: tests/seed.spec.ts

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupGlobalRolesByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createProjectAgent,
	createUserWithGlobalPermissions,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
	startProjectChat,
} from "../helpers/e2e-api";
import { createTask } from "../helpers/iam";

const PREFIX = "E2E_NONMEMBER_";
const RUN_ID = newRunId();
const USERNAME = `${PREFIX}USER_${RUN_ID}`;
const NOTICE_TITLE = "You're not a member of this project";

let projectId: string;
let taskId: string;
let conversationId: string;

async function cleanup(request: APIRequestContext) {
	await authRequest(request);
	// Users must go first: a global role that still has members can't be deleted.
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalRolesByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
}

async function myMembership(
	request: APIRequestContext,
): Promise<boolean | undefined> {
	const response = await request.get(
		`${API_URL}/projects/${projectId}/members/me/permissions`,
	);
	expect(response.ok(), await response.text()).toBeTruthy();
	return (await response.json()).data.member;
}

test.beforeAll(async ({ request, playwright }) => {
	await cleanup(request);
	projectId = await createProject(request, `${PREFIX}PROJECT_${RUN_ID}`);
	taskId = await createTask(request, projectId, `${PREFIX}TASK_${RUN_ID}`);
	const agent = await createProjectAgent(
		request,
		projectId,
		`${PREFIX}AGENT_${RUN_ID}`,
		"llm",
	);
	conversationId = (
		await startProjectChat(request, projectId, agent.id, "hello")
	).id;
	await createUserWithGlobalPermissions(request, playwright, {
		username: USERNAME,
		roleName: `${PREFIX}ROLE_${RUN_ID}`,
		permissions: { "*": true },
	});
});

test.afterAll(async ({ request }) => {
	await cleanup(request);
});

// ===========================================================================
// Rule: A user with full workspace access who is not a member
// ===========================================================================

test.describe("A user with full workspace access who is not a member", () => {
	test.use({ storageState: { cookies: [], origins: [] } });

	test("The permissions endpoint reports the membership", async ({
		request,
		playwright,
	}) => {
		const user = await playwright.request.newContext();
		try {
			const login = await user.post(`${API_URL}/auth/login`, {
				data: {
					username: USERNAME,
					password: RESTRICTED_PASSWORD,
					rememberMe: false,
				},
			});
			expect(login.ok()).toBeTruthy();
			expect(await myMembership(user)).toBe(false);
		} finally {
			await user.dispose();
		}
		await authRequest(request);
		expect(await myMembership(request)).toBe(true);
	});

	test("The task's comment box is replaced by an explanation", async ({
		page,
	}) => {
		await signIn(page, USERNAME, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/projects/${projectId}/tasks/${taskId}`);

		// By role: on a phone the first match for the title is the hidden
		// breadcrumb.
		await expect(
			page.getByRole("heading", { name: `${PREFIX}TASK_${RUN_ID}` }),
		).toBeVisible();
		const notice = page.getByRole("note").filter({ hasText: NOTICE_TITLE });
		await expect(notice).toBeVisible();
		await expect(notice).toContainText("Commenting needs a project membership");
		await expect(
			notice.getByRole("link", { name: "Add yourself on the Team page" }),
		).toHaveAttribute("href", `/projects/${projectId}/team`);

		// The server stays the authority.
		const response = await page.request.post(
			`${API_URL}/projects/${projectId}/tasks/${taskId}/activities/comments`,
			{ data: { content: [{ type: "paragraph", content: "hi" }] } },
		);
		expect(response.status()).toBe(403);
		expect((await response.json()).error_code).toBe(
			"PROJECT_MEMBERSHIP_REQUIRED",
		);
	});

	test("Starting a conversation is disabled with an explanation", async ({
		page,
	}) => {
		await signIn(page, USERNAME, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/projects/${projectId}/conversations`);

		const notice = page.getByRole("note").filter({ hasText: NOTICE_TITLE });
		await expect(notice).toBeVisible();
		await expect(notice).toContainText(
			"Chatting with this project's agents needs a project membership",
		);
	});

	test("Opening a conversation shows the same explanation", async ({ page }) => {
		await signIn(page, USERNAME, RESTRICTED_PASSWORD);
		await page.goto(
			`${BASE_URL}/projects/${projectId}/conversations/${conversationId}`,
		);

		// On desktop the list beside it has its own, without the link.
		const notice = page
			.getByRole("note")
			.filter({ hasText: NOTICE_TITLE })
			.filter({ has: page.getByRole("link") });
		await expect(notice).toContainText(
			"Chatting with this project's agents needs a project membership",
		);
		await expect(
			page.getByText("You don't have permission to view this conversation"),
		).toHaveCount(0);
	});
});

// ===========================================================================
// Rule: A project member
// ===========================================================================

test.describe("A project member", () => {
	test.use({ storageState: { cookies: [], origins: [] } });

	test("The admin who created the project sees the comment box", async ({
		page,
	}) => {
		// Not AUTH_FILE: that session has gone stale by the time this file runs.
		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/tasks/${taskId}`);

		// By role: on a phone the first match for the title is the hidden
		// breadcrumb.
		await expect(
			page.getByRole("heading", { name: `${PREFIX}TASK_${RUN_ID}` }),
		).toBeVisible();
		await expect(page.getByText("Comments").first()).toBeVisible();
		await expect(page.getByText(NOTICE_TITLE)).toHaveCount(0);
	});
});
