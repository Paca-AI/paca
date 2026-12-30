// spec: features/projects/access-requests.feature
// seed: tests/seed.spec.ts

import { randomUUID } from "node:crypto";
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
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { asUser, createMember, createPerson } from "../helpers/iam";
import { setRole } from "../helpers/role-select";

const PREFIX = "E2E_ACCESS_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	await context.clearCookies();
});

test.afterEach(async ({ request }) => {
	await cleanup(request);
});

const noAccess = (page: Page) =>
	page.getByRole("heading", { name: "You don't have access to this project" });

const requests = (page: Page) =>
	page.getByRole("region", { name: "Access requests" });

/** Opens the bell, waiting for `text` to arrive in it. */
async function notification(page: Page, text: string) {
	const item = page.getByRole("button", { name: text });
	await expect(async () => {
		if (!(await item.isVisible())) {
			await page.getByRole("button", { name: "Notifications" }).click();
		}
		await expect(item).toBeVisible({ timeout: 2_000 });
	}).toPass({ timeout: 30_000 });
	return item;
}

/** Asks for access over the API, as `username`. */
async function ask(
	playwright: Parameters<typeof asUser>[0],
	username: string,
	projectId: string,
	message = "",
) {
	await asUser(playwright, username, async (api) => {
		const response = await api.post(
			`${API_URL}/projects/${projectId}/access-requests`,
			{ data: { message } },
		);
		expect(response.status()).toBe(204);
	});
}

test.describe("Requests for access to a project", () => {
	test("someone asks, and is let in with a role", async ({
		page,
		browser,
		request,
		playwright,
	}) => {
		test.setTimeout(120_000);
		const project = name("Secret");
		const projectId = await createProject(request, project);
		const { username } = await createPerson(request, playwright, name("ann"));

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/projects/${projectId}`);
		await expect(noAccess(page)).toBeVisible();
		await expect(page.getByText(project)).toHaveCount(0);
		await page.getByLabel("Message (optional)").fill("I review the designs");
		await page.getByRole("button", { name: "Request access" }).click();
		await expect(
			page.getByRole("heading", { name: "Request sent" }),
		).toBeVisible();

		const adminContext = await browser.newContext();
		try {
			const admin = await adminContext.newPage();
			await signIn(admin);
			await (
				await notification(admin, `${username} asks for access to ${project}`)
			).click();
			await expect(admin).toHaveURL(new RegExp(`/projects/${projectId}/team`));
			await expect(requests(admin)).toContainText("I review the designs");

			await admin.getByRole("button", { name: `Approve ${username}` }).click();
			const dialog = admin.getByRole("dialog", {
				name: `Give ${username} access`,
			});
			await expect(
				dialog.getByRole("button", { name: "Approve" }),
			).toBeDisabled();
			await setRole(admin, dialog, "Role", "Viewer", true);
			await dialog.getByRole("button", { name: "Approve" }).click();
			await expect(dialog).toHaveCount(0);
			await expect(requests(admin)).toHaveCount(0);
			await expect(
				admin.getByText(`@${username}`, { exact: true }),
			).toBeVisible();
		} finally {
			await adminContext.close();
		}

		await (await notification(page, `gave you access to ${project}`)).click();
		await expect(page).toHaveURL(new RegExp(`/projects/${projectId}/`));
		await expect(noAccess(page)).toHaveCount(0);
		await expect(
			page.getByRole("heading", { name: "Request sent" }),
		).toHaveCount(0);
	});

	test("a declined request names neither the project nor who declined, and can be repeated", async ({
		page,
		browser,
		request,
		playwright,
	}) => {
		test.setTimeout(120_000);
		const project = name("Secret");
		const projectId = await createProject(request, project);
		const { username } = await createPerson(request, playwright, name("bob"));
		await ask(playwright, username, projectId);

		await signIn(page);
		await page.goto(`${BASE_URL}/projects/${projectId}/team`);
		await page.getByRole("button", { name: `Decline ${username}` }).click();
		await expect(requests(page)).toHaveCount(0);

		const theirContext = await browser.newContext();
		try {
			const theirs = await theirContext.newPage();
			await signIn(theirs, username, RESTRICTED_PASSWORD);
			const item = await notification(
				theirs,
				"Your request for access to a project was declined",
			);
			await expect(theirs.getByText(project)).toHaveCount(0);
			await asUser(playwright, username, async (api) => {
				const inbox = await api.get(`${API_URL}/users/me/notifications`);
				const [declined] = (await inbox.json()).data.items;
				expect(declined).toMatchObject({
					type: "access_declined",
					actor_full_name: "",
					actor_username: "",
					project_name: "",
				});
			});
			await item.click();
			await expect(noAccess(theirs)).toBeVisible();
			await theirs.getByRole("button", { name: "Request access" }).click();
			await expect(
				theirs.getByRole("heading", { name: "Request sent" }),
			).toBeVisible();
		} finally {
			await theirContext.close();
		}

		await page.reload();
		await expect(requests(page)).toContainText(`@${username}`);
	});

	test("a link to any page of the project offers to ask", async ({
		page,
		request,
		playwright,
	}) => {
		const projectId = await createProject(request, name("Secret"));
		const { username } = await createPerson(request, playwright, name("eve"));
		await signIn(page, username, RESTRICTED_PASSWORD);
		for (const path of [
			"settings",
			`agents/${randomUUID()}`,
			`automation/${randomUUID()}`,
			`environments/${randomUUID()}`,
			`interactions/sprints/${randomUUID()}`,
			`tasks/${randomUUID()}`,
		]) {
			await page.goto(`${BASE_URL}/projects/${projectId}/${path}`);
			await expect(noAccess(page), path).toBeVisible();
		}
	});

	test("a project that does not exist looks the same", async ({
		page,
		request,
		playwright,
	}) => {
		const { username } = await createPerson(request, playwright, name("cleo"));
		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/projects/${randomUUID()}`);
		await expect(noAccess(page)).toBeVisible();
		await page.getByRole("button", { name: "Request access" }).click();
		await expect(
			page.getByRole("heading", { name: "Request sent" }),
		).toBeVisible();
		await page.getByRole("link", { name: "Back to home" }).click();
		await expect(page).toHaveURL(/\/home/);
	});

	test("a member who cannot manage members sees no requests", async ({
		page,
		request,
		playwright,
	}) => {
		const projectId = await createProject(request, name("Secret"));
		const viewer = await createMember(
			request,
			playwright,
			projectId,
			name("vic"),
			[await projectRoleIdByName(request, projectId, "Viewer")],
		);
		const { username } = await createPerson(request, playwright, name("dan"));
		await ask(playwright, username, projectId, "let me in");

		await asUser(playwright, viewer.username, async (api) => {
			const url = `${API_URL}/projects/${projectId}/access-requests`;
			expect((await api.get(url)).status()).toBe(403);
			expect((await api.delete(`${url}/${viewer.userId}`)).status()).toBe(403);
		});
		await signIn(page, viewer.username, RESTRICTED_PASSWORD);
		await page.goto(`${BASE_URL}/projects/${projectId}/team`);
		await expect(
			page.getByText(`@${viewer.username}`, { exact: true }),
		).toBeVisible();
		await expect(requests(page)).toHaveCount(0);
	});
});
