// spec: features/projects/project-groups.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	assignGlobalRoles,
	authRequest,
	BASE_URL,
	cleanupGlobalRolesByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createGlobalRole,
	createProject,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import {
	allow,
	asUser,
	createMember,
	createPerson,
	openProject,
	policyOf,
	projectRoleFrom,
} from "../helpers/iam";
import {
	cleanupProjectGroupsByPrefix,
	createProjectGroup,
	createProjectInGroup,
	groupOfProject,
	listProjectGroups,
} from "../helpers/project-groups";

const PREFIX = "E2E_PGROUP_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupProjectGroupsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalRolesByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	await context.clearCookies();
});

test.afterEach(async ({ request }) => {
	await cleanup(request);
});

async function openProjectsPage(page: Page) {
	await page.goto(`${BASE_URL}/projects`);
	await expect(
		page.getByRole("heading", { level: 1, name: "Projects" }),
	).toBeVisible();
}

/** The section of the Projects page called `label`: a group, or "Starred". */
function section(page: Page, label: string) {
	return page.getByRole("region", { name: label, exact: true });
}

/** Opens the project switcher behind the logo. */
async function openSwitcher(page: Page) {
	const viewport = page.viewportSize();
	if (viewport && viewport.width <= 768) {
		await page.getByRole("button", { name: "Toggle Sidebar" }).click();
	}
	await page
		.locator('[data-sidebar="header"]')
		.getByRole("button", { name: "Paca Logo" })
		.click();
	const menu = page.getByRole("menu");
	await expect(menu).toBeVisible();
	return menu;
}

async function createGroupInDialog(page: Page, groupName: string) {
	await page.getByRole("button", { name: "New group" }).click();
	const dialog = page.getByRole("dialog", { name: "New project group" });
	await dialog.getByRole("textbox", { name: "Group name" }).fill(groupName);
	await dialog.getByRole("button", { name: "Create group" }).click();
	await expect(dialog).toBeHidden();
}

async function openMoveMenu(page: Page, projectName: string) {
	await page
		.getByRole("button", { name: `More actions for ${projectName}` })
		.first()
		.click();
	await page.getByRole("menuitem", { name: "Move to group" }).click();
}

/** Moves a project to a group from its menu, and confirms the question. */
async function moveToGroup(page: Page, projectName: string, groupName: string) {
	await openMoveMenu(page, projectName);
	await page
		.getByRole("menuitemradio", { name: groupName, exact: true })
		.click();
	await page
		.getByRole("alertdialog")
		.getByRole("button", { name: "Move project" })
		.click();
}

test("Create a group, fill it, and find a project through its star", async ({
	page,
	request,
}) => {
	const moved = await createProject(request, name("MOVED"));
	await signIn(page);
	await openProjectsPage(page);

	await createGroupInDialog(page, name("GROUP"));

	await page.getByRole("button", { name: "New project", exact: true }).click();
	const dialog = page.getByRole("dialog", { name: "New project" });
	await dialog
		.getByRole("textbox", { name: "Project name" })
		.fill(name("CREATED"));
	await dialog.getByRole("combobox", { name: "Project group" }).click();
	await page.getByRole("option", { name: name("GROUP"), exact: true }).click();
	await dialog.getByRole("button", { name: "Create project" }).click();
	await expect(dialog).toBeHidden();

	await openProjectsPage(page);
	const group = section(page, name("GROUP"));
	await expect(
		group.getByRole("link", { name: name("CREATED") }),
	).toBeVisible();
	await expect(group.getByRole("link", { name: name("MOVED") })).toHaveCount(0);

	await moveToGroup(page, name("MOVED"), name("GROUP"));
	await expect(group.getByRole("link", { name: name("MOVED") })).toBeVisible();
	const groups = await listProjectGroups(request);
	expect(groups.find((g) => g.name === name("GROUP"))?.project_count).toBe(2);
	await expect(group.getByText("2", { exact: true })).toBeVisible();

	const star = group.getByRole("button", { name: `Star ${name("MOVED")}` });
	await expect(star).toHaveAttribute("aria-pressed", "false");
	await star.click();
	await expect(star).toHaveAttribute("aria-pressed", "true");
	await expect(
		section(page, "Starred").getByRole("link", { name: name("MOVED") }),
	).toBeVisible();

	const menu = await openSwitcher(page);
	const entry = menu
		.getByRole("group", { name: "Starred" })
		.getByRole("menuitem", { name: name("MOVED") });
	await expect(entry).toContainText(name("GROUP"));
	await entry.click();
	await expect(page).toHaveURL(new RegExp(`/projects/${moved}`));
});

test("Renaming a group, and deleting it keeps its projects", async ({
	page,
	request,
}) => {
	const groupId = await createProjectGroup(request, name("OLD"));
	const project = await createProjectInGroup(request, name("KEPT"), groupId);
	await signIn(page);
	await openProjectsPage(page);

	await page
		.getByRole("button", { name: `Actions for group ${name("OLD")}` })
		.click();
	await page.getByRole("menuitem", { name: "Rename" }).click();
	const rename = page.getByRole("dialog", { name: "Rename project group" });
	const field = rename.getByRole("textbox", { name: "Group name" });
	await expect(field).toHaveValue(name("OLD"));
	await field.fill(name("NEW"));
	await rename.getByRole("button", { name: "Rename" }).click();
	await expect(
		section(page, name("NEW")).getByRole("link", { name: name("KEPT") }),
	).toBeVisible();
	await expect(section(page, name("OLD"))).toHaveCount(0);

	await page
		.getByRole("button", { name: `Actions for group ${name("NEW")}` })
		.click();
	await page.getByRole("menuitem", { name: "Delete" }).click();
	await page.getByRole("button", { name: "Delete group" }).click();
	await expect(
		section(page, "No group")
			.or(section(page, "All projects"))
			.getByRole("link", { name: name("KEPT") }),
	).toBeVisible();
	await expect(section(page, name("NEW"))).toHaveCount(0);
	expect(await groupOfProject(request, project)).toBeNull();
});

test("The page lists more projects than one page holds", async ({
	page,
	request,
	playwright,
}) => {
	const groupId = await createProjectGroup(request, name("BIG"));
	for (const project of ["P1", "P2", "P3"]) {
		await createProjectInGroup(request, name(project), groupId);
	}
	const last = await createProject(request, name("UNGROUPED"));
	const user = await createMember(request, playwright, last, name("READER"), [
		await projectRoleIdByName(request, last, "Viewer"),
	]);
	await createGlobalRole(
		request,
		name("READ_ALL"),
		policyOf(allow(["projects:read"], ["project"])),
	);
	await assignGlobalRoles(request, user.userId, [name("READ_ALL")]);

	// Small pages instead of many projects: those would push the projects of
	// specs that run at the same time off the first page of the home screen.
	await page.route(/\/api\/v1\/projects\?.*sort=group/, (route) => {
		const url = new URL(route.request().url());
		url.searchParams.set("page_size", "2");
		return route.continue({ url: url.toString() });
	});
	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await openProjectsPage(page);
	const group = section(page, name("BIG"));
	await expect(group.getByText("3", { exact: true })).toBeVisible();

	// Other specs' projects may share the stack, so there can be more pages.
	const ungrouped = page.getByRole("link", { name: name("UNGROUPED") });
	await expect(async () => {
		await page.getByRole("listitem").last().scrollIntoViewIfNeeded();
		await expect(ungrouped).toBeVisible({ timeout: 1_000 });
	}).toPass({ timeout: 30_000 });
	await expect(group.getByRole("link")).toHaveCount(3);
	await expect(
		section(page, "No group").getByRole("link", { name: name("UNGROUPED") }),
	).toBeVisible();
});

test("An external user sees only the group of their own project", async ({
	page,
	request,
	playwright,
}) => {
	const mine = await createProjectGroup(request, name("MINE"));
	const other = await createProjectGroup(request, name("OTHER"));
	const project = await createProjectInGroup(request, name("SEEN"), mine);
	await createProjectInGroup(request, name("UNSEEN"), mine);
	await createProjectInGroup(request, name("FOREIGN"), other);
	const user = await createMember(
		request,
		playwright,
		project,
		name("EXTERNAL"),
		[await projectRoleIdByName(request, project, "Viewer")],
	);

	await asUser(playwright, user.username, async (api) => {
		expect(await listProjectGroups(api)).toEqual([
			{ id: mine, name: name("MINE"), project_count: 1, actions: [] },
		]);
		for (const path of [
			"/project-groups",
			"/projects?sort=group",
			"/users/me/project-shortlist",
		]) {
			const body = await (await api.get(`${API_URL}${path}`)).text();
			expect(body).not.toContain(name("OTHER"));
			expect(body).not.toContain(other);
		}
		const move = await api.put(`${API_URL}/projects/${project}/group`, {
			data: { project_group_id: null },
		});
		expect(move.status()).toBe(403);
	});

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await openProjectsPage(page);
	const group = section(page, name("MINE"));
	await expect(group.getByRole("link")).toHaveCount(1);
	await expect(group.getByText("1", { exact: true })).toBeVisible();
	await expect(page.getByRole("region", { name: PREFIX })).toHaveCount(1);
	for (const control of [
		"New group",
		"New project",
		`Actions for group ${name("MINE")}`,
	]) {
		await expect(page.getByRole("button", { name: control })).toHaveCount(0);
	}
	await page
		.getByRole("button", { name: `More actions for ${name("SEEN")}` })
		.click();
	await expect(
		page.getByRole("menuitem", { name: "You can't move this project" }),
	).toBeVisible();
	await expect(
		page.getByRole("menuitem", { name: "Move to group" }),
	).toHaveCount(0);
});

test("A workspace without groups looks as before", async ({
	page,
	request,
	playwright,
}) => {
	// A group elsewhere on the shared stack is not visible to this user.
	const project = await createProject(request, name("ALONE"));
	const user = await createMember(
		request,
		playwright,
		project,
		name("NOGROUPS"),
		[await projectRoleIdByName(request, project, "Viewer")],
	);

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	const menu = await openSwitcher(page);
	const list = menu.getByRole("group", { name: "Your Projects" });
	await expect(
		list.getByRole("menuitem", { name: name("ALONE") }),
	).toBeVisible();
	await expect(menu.getByRole("group", { name: "Starred" })).toHaveCount(0);
	await expect(menu.getByRole("group", { name: "Recent" })).toHaveCount(0);

	await openProjectsPage(page);
	await expect(
		section(page, "All projects").getByRole("link", { name: name("ALONE") }),
	).toBeVisible();
	await expect(section(page, "No group")).toHaveCount(0);
});

test("A group lead creates projects in groups only", async ({
	page,
	request,
	playwright,
	context,
}) => {
	await signIn(page);
	await page.goto(`${BASE_URL}/admin/global-roles`);
	await page.getByRole("button", { name: "New Role" }).click();
	const roleDialog = page.getByRole("dialog", { name: "Create Role" });
	await roleDialog
		.getByRole("textbox", { name: "Role Name" })
		.fill(name("LEAD"));
	for (const label of [
		"View project groups",
		"Manage project groups",
		"Create projects in groups",
	]) {
		await roleDialog.getByRole("switch", { name: label, exact: true }).click();
	}
	await roleDialog.getByRole("button", { name: "Create role" }).click();
	await expect(roleDialog).toBeHidden();

	const lead = await createPerson(request, playwright, name("LEADER"));
	await assignGlobalRoles(request, lead.userId, [name("LEAD")]);

	await context.clearCookies();
	await signIn(page, lead.username, RESTRICTED_PASSWORD);
	await openProjectsPage(page);
	await createGroupInDialog(page, name("LED"));
	await page.getByRole("button", { name: "New project", exact: true }).click();
	const dialog = page.getByRole("dialog", { name: "New project" });
	await dialog
		.getByRole("textbox", { name: "Project name" })
		.fill(name("LED_PROJECT"));
	const create = dialog.getByRole("button", { name: "Create project" });
	await expect(
		dialog.getByText("You can only create projects in a group."),
	).toBeVisible();
	await expect(create).toBeDisabled();
	await dialog.getByRole("combobox", { name: "Project group" }).click();
	const option = page.getByRole("option", { name: name("LED"), exact: true });
	await expect(option).toBeVisible();
	await expect(page.getByRole("option", { name: "No group" })).toHaveCount(0);
	await option.click();
	await create.click();
	await expect(dialog).toBeHidden();
	await openProjectsPage(page);
	await expect(
		section(page, name("LED")).getByRole("link", { name: name("LED_PROJECT") }),
	).toBeVisible();

	await asUser(playwright, lead.username, async (api) => {
		const outside = await api.post(`${API_URL}/projects`, {
			data: { name: name("OUTSIDE") },
		});
		expect(outside.status()).toBe(403);
	});
});

test("Moving a project needs the right to assign every role in it", async ({
	page,
	request,
	playwright,
}) => {
	const groupId = await createProjectGroup(request, name("TARGET"));
	const project = await createProject(request, name("GUARDED"));
	const viewer = await projectRoleIdByName(request, project, "Viewer");
	const coordinator = await projectRoleFrom(
		request,
		project,
		"Coordinator",
		openProject(project, ["projects:write", "project.members:read"]),
		allow(["roles:read"], [`project/${project}/role/*`]),
		allow(["roles:assign"], [`project/${project}/role/${viewer}`]),
	);
	const user = await createMember(
		request,
		playwright,
		project,
		name("COORDINATOR"),
		[coordinator],
	);
	await createGlobalRole(
		request,
		name("TARGET_LEAD"),
		policyOf(
			allow(
				["project_groups:read", "project_groups:write", "projects:create"],
				[`project_group/${groupId}`],
			),
		),
	);
	await assignGlobalRoles(request, user.userId, [name("TARGET_LEAD")]);

	await signIn(page, user.username, RESTRICTED_PASSWORD);
	await openProjectsPage(page);
	await moveToGroup(page, name("GUARDED"), name("TARGET"));
	await expect(page.getByText("Could not move the project")).toBeVisible();
	await expect(
		page.getByText("You need the right to assign every role in this project"),
	).toBeVisible();
	await page
		.getByRole("alertdialog")
		.getByRole("button", { name: "Cancel" })
		.click();
	await expect(
		section(page, "No group").getByRole("link", { name: name("GUARDED") }),
	).toBeVisible();
	expect(await groupOfProject(request, project)).toBeNull();
});
