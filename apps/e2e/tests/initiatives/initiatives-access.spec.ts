// spec: features/initiatives/initiatives-access.feature
// seed: tests/seed.spec.ts

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	addProjectMember,
	assignGlobalRoles,
	authRequest,
	BASE_URL,
	cleanupGlobalRolesByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createGlobalRole,
	createProject,
	createUserWithPassword,
	newRunId,
	type PolicyStatement,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { allow, asUser, deny, policyOf, projectRoleFrom } from "../helpers/iam";
import {
	cleanupInitiativesByPrefix,
	createInitiative,
	createTaskWith,
	getInitiative,
	linkTask,
	listInitiatives,
} from "../helpers/initiatives";

const PREFIX = "E2E_INITACC_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await cleanupInitiativesByPrefix(request, PREFIX);
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalRolesByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	await context.clearCookies();
});

test.afterEach(async ({ request }) => {
	await authRequest(request);
	await cleanup(request);
});

type Playwright = Parameters<typeof createUserWithPassword>[1];

/** A user whose only workspace role is made of `statements` (none: no role). */
async function userWith(
	request: APIRequestContext,
	playwright: Playwright,
	label: string,
	...statements: PolicyStatement[]
) {
	const username = name(label);
	const userId = await createUserWithPassword(request, playwright, {
		username,
		fullName: username,
	});
	await createGlobalRole(
		request,
		name(`${label}_ROLE`),
		policyOf(...statements),
	);
	await assignGlobalRoles(request, userId, [name(`${label}_ROLE`)]);
	return { userId, username };
}

const readAll = allow(["initiatives:read"], ["initiative/*"]);

test("Without initiatives:read there is no way in", async ({
	page,
	request,
	playwright,
}) => {
	const id = await createInitiative(request, { title: name("SECRET") });
	const user = await userWith(request, playwright, "NONE");

	await asUser(playwright, user.username, async (api) => {
		expect((await api.get(`${API_URL}/initiatives`)).status()).toBe(403);
		expect((await api.get(`${API_URL}/initiatives/${id}`)).status()).toBe(403);
		const created = await api.post(`${API_URL}/initiatives`, {
			data: { title: name("NOPE") },
		});
		expect(created.status()).toBe(403);
	});

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await expect(page.getByRole("link", { name: "Initiatives" })).toHaveCount(0);
	await page.goto(`${BASE_URL}/initiatives`);
	await expect(
		page.getByText("You do not have access to initiatives."),
	).toBeVisible();
});

test("A reader sees but cannot change", async ({
	page,
	request,
	playwright,
}) => {
	const id = await createInitiative(request, {
		title: name("READ"),
		metric: { name: "Signups", baseline: 0, current: 5, target: 10 },
	});
	const project = await createProject(request, name("READ_P"));
	const task = await createTaskWith(request, project, { title: name("T") });
	await linkTask(request, id, project, task.id);
	const user = await userWith(request, playwright, "READER", readAll);

	await asUser(playwright, user.username, async (api) => {
		const url = `${API_URL}/initiatives/${id}`;
		expect((await api.patch(url, { data: { title: "x" } })).status()).toBe(403);
		expect((await api.delete(url)).status()).toBe(403);
		expect((await api.delete(`${url}/tasks/${task.id}`)).status()).toBe(403);
		expect((await api.delete(`${url}/projects/${project}`)).status()).toBe(403);
	});

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await page.goto(`${BASE_URL}/initiatives`);
	await expect(page.getByRole("link", { name: name("READ") })).toBeVisible();
	await expect(
		page.getByRole("button", { name: "New initiative" }),
	).toHaveCount(0);

	await page.goto(`${BASE_URL}/initiatives/${id}`);
	await expect(
		page.getByRole("heading", { level: 1, name: name("READ") }),
	).toBeVisible();
	await expect(page.getByText("50% of the way")).toBeVisible();
	for (const control of [
		name("READ"),
		"More actions",
		"Edit metric",
		"Update value",
		"Add a description",
		"Add work",
		"Status",
		"Owner",
	]) {
		await expect(
			page.getByRole("button", { name: control, exact: true }),
		).toHaveCount(0);
	}
});

test("Linked work is filtered by each project", async ({
	page,
	request,
	playwright,
}) => {
	const seen = await createProject(request, name("SEEN"));
	const hidden = await createProject(request, name("HIDDEN"));
	const mine = await createTaskWith(request, seen, { title: name("MINE") });
	const theirs = await createTaskWith(request, hidden, {
		title: name("THEIRS"),
	});
	const id = await createInitiative(request, { title: name("MIXED") });
	await linkTask(request, id, seen, mine.id);
	await linkTask(request, id, hidden, theirs.id);

	const user = await userWith(request, playwright, "MEMBER", readAll);
	await addProjectMember(request, seen, user.userId, [
		await projectRoleIdByName(request, seen, "Viewer"),
	]);

	expect((await getInitiative(request, id)).work.total).toBe(2);
	await asUser(playwright, user.username, async (api) => {
		const { work } = await getInitiative(api, id);
		expect(work.total).toBe(1);
		expect(work.partial).toBe(true);
		expect(work.projects.map((p) => p.project_id)).toEqual([seen]);

		const tasks = await api.get(`${API_URL}/initiatives/${id}/tasks`);
		const raw = await tasks.text();
		expect(raw).toContain(mine.title);
		expect(raw).not.toContain(theirs.title);
		expect(raw).not.toContain(hidden);
	});

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await page.goto(`${BASE_URL}/initiatives/${id}`);
	await expect(page.getByRole("link", { name: mine.title })).toBeVisible();
	await expect(
		page.getByText("Some linked work is hidden from you").first(),
	).toBeVisible();
	await expect(page.getByText(name("HIDDEN"))).toHaveCount(0);
	await expect(page.getByText(theirs.title)).toHaveCount(0);
});

test("A Deny on one initiative hides it from the list too", async ({
	request,
	playwright,
}) => {
	const open = await createInitiative(request, { title: name("OPEN") });
	const closed = await createInitiative(request, { title: name("CLOSED") });
	const user = await userWith(
		request,
		playwright,
		"DENIED",
		readAll,
		deny(["initiatives:read"], [`initiative/${closed}`]),
	);

	await asUser(playwright, user.username, async (api) => {
		const ids = (await listInitiatives(api)).map((i) => i.id);
		expect(ids).toContain(open);
		expect(ids).not.toContain(closed);
		expect((await api.get(`${API_URL}/initiatives/${closed}`)).status()).toBe(
			403,
		);
	});
});

test("Task details omit denied initiatives and links through unreadable parents", async ({
	page,
	request,
	playwright,
}) => {
	const project = await createProject(request, name("PROJECT"));
	const parent = await createTaskWith(request, project, {
		title: name("EPIC"),
	});
	const task = await createTaskWith(request, project, {
		title: name("STORY"),
		parent_task_id: parent.id,
	});
	const visible = await createInitiative(request, { title: name("VISIBLE") });
	const denied = await createInitiative(request, { title: name("DENIED") });
	const inherited = await createInitiative(request, {
		title: name("INHERITED"),
	});
	await linkTask(request, visible, project, task.id);
	await linkTask(request, denied, project, task.id);
	await linkTask(request, inherited, project, parent.id);

	const user = await userWith(
		request,
		playwright,
		"LIMITED",
		readAll,
		deny(["initiatives:read"], [`initiative/${denied}`]),
	);
	const role = await projectRoleFrom(
		request,
		project,
		name("TASK_READER"),
		allow(["projects:read", "tasks:read"], [`project/${project}/*`]),
		deny(["tasks:read"], [`project/${project}/task/${parent.id}`]),
	);
	await addProjectMember(request, project, user.userId, [role]);

	const path = `/projects/${project}/tasks/${task.id}`;
	await asUser(playwright, user.username, async (api) => {
		expect(
			(
				await api.get(`${API_URL}/projects/${project}/tasks/${parent.id}`)
			).status(),
		).toBe(403);
		expect((await api.get(`${API_URL}/initiatives/${denied}`)).status()).toBe(
			403,
		);
		const response = await api.get(`${API_URL}${path}/initiatives`);
		expect(response.status()).toBe(200);
		expect((await response.json()).data.items).toEqual([
			{ id: visible, title: name("VISIBLE"), inherited: false },
		]);
	});
	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await page.goto(`${BASE_URL}${path}`);
	const chips = page.getByRole("list", { name: "Initiatives" });
	await expect(chips.getByRole("link")).toHaveCount(1);
	await expect(chips.getByRole("link")).toHaveText(name("VISIBLE"));
});

test("Invalid values are refused and extreme ones do not break the list", async ({
	request,
}) => {
	const reversed = await request.post(`${API_URL}/initiatives`, {
		data: {
			title: name("DATES"),
			start_date: "2027-03-01",
			target_date: "2027-02-01",
		},
	});
	expect(reversed.status()).toBe(400);
	expect((await reversed.json()).error_code).toBe("INITIATIVE_DATES_INVALID");

	const id = await createInitiative(request, {
		title: name("EXTREME"),
		metric: { baseline: -1e308, current: 1e308, target: 1e308 },
	});
	expect((await getInitiative(request, id)).metric.progress).toBeNull();
	expect((await listInitiatives(request)).map((i) => i.id)).toContain(id);
});

test("A writer can only link what they can read, but can always unlink", async ({
	request,
	playwright,
}) => {
	const seen = await createProject(request, name("W_SEEN"));
	const hidden = await createProject(request, name("W_HIDDEN"));
	const mine = await createTaskWith(request, seen, { title: name("MINE") });
	const theirs = await createTaskWith(request, hidden, {
		title: name("THEIRS"),
	});
	const id = await createInitiative(request, { title: name("WRITE") });
	const user = await userWith(
		request,
		playwright,
		"WRITER",
		allow(["initiatives:read", "initiatives:write"], ["initiative/*"]),
	);
	await addProjectMember(request, seen, user.userId, [
		await projectRoleIdByName(request, seen, "Viewer"),
	]);
	const url = `${API_URL}/initiatives/${id}`;

	await asUser(playwright, user.username, async (api) => {
		const own = await api.put(`${url}/projects/${seen}/tasks/${mine.id}`);
		expect(own.status()).toBe(204);
		const other = await api.put(`${url}/projects/${hidden}/tasks/${theirs.id}`);
		expect(other.status()).toBe(403);
		expect((await api.put(`${url}/projects/${hidden}`)).status()).toBe(403);
	});
	expect((await getInitiative(request, id)).work.total).toBe(1);

	// Someone who lost access to a project can still clean it up.
	await linkTask(request, id, hidden, theirs.id);
	await asUser(playwright, user.username, async (api) => {
		expect((await api.delete(`${url}/tasks/${theirs.id}`)).status()).toBe(204);
		expect((await api.delete(`${url}/projects/${hidden}`)).status()).toBe(204);
	});
	const { work } = await getInitiative(request, id);
	expect(work.projects.map((p) => p.project_id)).toEqual([seen]);
});

test("With every linked project hidden, nothing about the work is shown", async ({
	page,
	request,
	playwright,
}) => {
	const project = await createProject(request, name("ALL_HIDDEN"));
	const task = await createTaskWith(request, project, { title: name("T") });
	const id = await createInitiative(request, { title: name("DARK") });
	await linkTask(request, id, project, task.id);
	const user = await userWith(request, playwright, "OUTSIDER", readAll);

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await page.goto(`${BASE_URL}/initiatives/${id}`);
	await expect(
		page.getByText("The linked work is in places you cannot see.").first(),
	).toBeVisible();
	await expect(page.getByText(name("ALL_HIDDEN"))).toHaveCount(0);
	await expect(page.getByText(task.title)).toHaveCount(0);
});

test("A project role cannot grant initiatives", async ({
	request,
	playwright,
}) => {
	const project = await createProject(request, name("ROLE_P"));
	const username = name("PADMIN");
	const userId = await createUserWithPassword(request, playwright, {
		username,
		fullName: username,
	});
	await addProjectMember(request, project, userId, [
		await projectRoleIdByName(request, project, "Admin"),
	]);

	await asUser(playwright, username, async (api) => {
		expect((await api.get(`${API_URL}/initiatives`)).status()).toBe(403);
	});
});
