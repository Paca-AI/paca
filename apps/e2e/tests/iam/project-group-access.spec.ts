// spec: features/iam/project-group-access.feature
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
	cleanupGlobalAgentsByPrefix,
	cleanupGlobalRolesByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createGlobalAgent,
	createGlobalRole,
	createUserWithPassword,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	replaceMemberRoles,
	signIn,
} from "../helpers/e2e-api";
import {
	allow,
	asUser,
	createPerson,
	errorCode,
	type Person,
	policyOf,
	postTask,
	putUserRoles,
} from "../helpers/iam";
import {
	addGroupMember,
	cleanupProjectGroupsByPrefix,
	createProjectGroup,
	createProjectInGroup,
	groupOfProject,
	listGroupMembers,
	listProjectGroups,
	putGroupMember,
} from "../helpers/project-groups";
import { setRole } from "../helpers/role-select";
import { openSidebarOnPhone } from "../helpers/sidebar";

const PREFIX = "E2E_PGACCESS_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

const GROUP = name("GROUP");
const ONE = name("ONE");
const TWO = name("TWO");
const WORK = name("WORK");

let group: string;
let one: string;
let two: string;
/** Workspace role: see a project, its tasks and its members. */
let work: string;

type Playwright = Parameters<typeof createPerson>[1];

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupProjectGroupsByPrefix(request, PREFIX);
	await cleanupGlobalAgentsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalRolesByPrefix(request, PREFIX);
}

/** A workspace role that lets its holder see projects and do `actions` in them. */
async function roleInProjects(
	request: APIRequestContext,
	roleName: string,
	...actions: string[]
): Promise<string> {
	const role = await createGlobalRole(
		request,
		roleName,
		policyOf(
			allow(["projects:read"], ["project/*"]),
			allow(["tasks:read", "views:read", ...actions], ["project/*/*"]),
		),
	);
	return role.id;
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	await context.clearCookies();
	group = await createProjectGroup(request, GROUP);
	one = await createProjectInGroup(request, ONE, group);
	two = await createProjectInGroup(request, TWO, group);
	work = await roleInProjects(request, WORK);
});

test.afterEach(async ({ request }) => {
	await cleanup(request);
});

/** Creates a user who is a member of the group. */
async function createGroupMember(
	request: APIRequestContext,
	playwright: Playwright,
	label: string,
	roleIds = [work],
): Promise<Person> {
	const person = await createPerson(request, playwright, name(label));
	await addGroupMember(request, group, person.userId, roleIds);
	return person;
}

/** The names of the projects `username` sees, sorted. */
function projectsOf(
	playwright: Playwright,
	username: string,
): Promise<string[]> {
	return asUser(playwright, username, async (api) => {
		const response = await api.get(`${API_URL}/projects?page_size=100`);
		expect(response.ok()).toBeTruthy();
		const items: Array<{ name: string }> = (await response.json()).data.items;
		return items.map((p) => p.name).sort();
	});
}

async function openProjectsPage(page: Page) {
	await page.goto(`${BASE_URL}/projects`);
	await expect(
		page.getByRole("heading", { level: 1, name: "Projects" }),
	).toBeVisible();
}

/** Opens the members of the group from its menu on the Projects page. */
async function openGroupPage(page: Page) {
	await openProjectsPage(page);
	await page
		.getByRole("button", { name: `Actions for group ${GROUP}` })
		.click();
	await page.getByRole("menuitem", { name: "Members" }).click();
	await expect(
		page.getByRole("heading", { level: 1, name: GROUP }),
	).toBeVisible();
}

/** The row of a member on the group's page or on a Team page. */
function memberRow(page: Page, username: string) {
	return page
		.locator("li, div.rounded-xl")
		.filter({ hasText: `@${username}` })
		.first();
}

/** Opens the "Add member" dialog and chooses a person and a role in it. */
async function chooseNewMember(page: Page, username: string, role: string) {
	// While the group is empty, its page offers a second button.
	await page.getByRole("button", { name: "Add member" }).first().click();
	const dialog = page.getByRole("dialog", { name: "Add member" });
	await dialog.getByRole("textbox").fill(username);
	await dialog.getByRole("button", { name: `@${username}` }).click();
	await setRole(page, dialog, "Role", role, true);
	return dialog;
}

test("One addition gives access to every project of the group, also to later ones", async ({
	page,
	browser,
	request,
	playwright,
}) => {
	const colleague = await createPerson(request, playwright, name("NEWHIRE"));
	expect(await projectsOf(playwright, colleague.username)).toEqual([]);

	await signIn(page);
	await openGroupPage(page);
	const dialog = await chooseNewMember(page, colleague.username, WORK);
	await expect(
		dialog.getByText("gets access to every project in this group, also to those added later. The group has 2 projects."),
	).toBeVisible();
	await dialog.getByRole("button", { name: "Add member" }).click();
	await expect(dialog).toBeHidden();
	await expect(memberRow(page, colleague.username)).toContainText(WORK);

	const theirs = await browser.newContext();
	try {
		const tab = await theirs.newPage();
		await signIn(tab, colleague.username, RESTRICTED_PASSWORD);
		await openProjectsPage(tab);
		const section = tab.getByRole("region", { name: GROUP, exact: true });
		await expect(section.getByRole("link", { name: TWO })).toBeVisible();
		await section.getByRole("link", { name: ONE }).click();
		await expect(tab).toHaveURL(new RegExp(`/projects/${one}`));
		await openSidebarOnPhone(tab);
		await tab
			.locator('[data-sidebar="header"]')
			.getByRole("button", { name: ONE })
			.click();
		await expect(
			tab.getByRole("menu").getByRole("menuitem", { name: ONE }),
		).toContainText(GROUP);

		await createProjectInGroup(request, name("LATER"), group);
		await openProjectsPage(tab);
		await expect(
			section.getByRole("link", { name: name("LATER") }),
		).toBeVisible();
	} finally {
		await theirs.close();
	}
});

test("Another role in the group applies at once", async ({
	page,
	request,
	playwright,
}) => {
	await roleInProjects(request, name("WRITER"), "tasks:write");
	const member = await createGroupMember(request, playwright, "MEMBER");
	await asUser(playwright, member.username, async (api) => {
		expect((await postTask(api, one, "Too early")).status()).toBe(403);

		await signIn(page);
		await openGroupPage(page);
		await memberRow(page, member.username)
			.getByRole("button", { name: `Change role: ${WORK}` })
			.click();
		const dialog = page.getByRole("dialog", { name: "Change role" });
		await setRole(page, dialog, /role/i, name("WRITER"), true);
		await dialog.getByRole("button", { name: "Assign role" }).click();
		await expect(dialog).toBeHidden();

		expect((await postTask(api, one, "In one")).status()).toBe(201);
		expect((await postTask(api, two, "In two")).status()).toBe(201);
	});
});

test("Leaving the group ends the access in a tab that is already open", async ({
	page,
	browser,
	request,
	playwright,
}) => {
	const member = await createGroupMember(request, playwright, "MEMBER");
	await giveDirectRole(request, one, member.userId);
	const theirs = await browser.newContext();
	try {
		const tab = await theirs.newPage();
		await signIn(tab, member.username, RESTRICTED_PASSWORD);
		await tab.goto(`${BASE_URL}/projects/${two}/interactions/backlog`);
		await expect(
			tab.getByRole("heading", { name: "Product Backlog" }),
		).toBeVisible();

		await signIn(page);
		await openGroupPage(page);
		await page
			.getByRole("button", { name: `Member actions: ${member.username}` })
			.click();
		await page.getByRole("menuitem", { name: "Remove member" }).click();
		const question = page.getByRole("alertdialog");
		await expect(question).toContainText(
			"loses the access they have through this group to all of its projects, and gets none to projects added later. The group has 2 projects.",
		);
		await question.getByRole("button", { name: "Remove member" }).click();
		await expect(question).toBeHidden();

		// No reload: the open tab learns it from the server.
		await expect(
			tab.getByRole("heading", {
				name: "You don't have access to this project",
			}),
		).toBeVisible();
	} finally {
		await theirs.close();
	}
	expect(await projectsOf(playwright, member.username)).toEqual([ONE]);
	expect(await listGroupMembers(request, group)).toEqual([]);
});

/** Gives an account the project's own Viewer role, next to those of the group. */
async function giveDirectRole(
	request: APIRequestContext,
	projectId: string,
	userId: string,
): Promise<string> {
	const viewer = await projectRoleIdByName(request, projectId, "Viewer");
	const response = await request.get(
		`${API_URL}/projects/${projectId}/members`,
	);
	expect(response.ok()).toBeTruthy();
	const data = (await response.json()).data;
	const members: Array<{ id: string; user_id?: string }> = data.items ?? data;
	const memberId = members.find((m) => m.user_id === userId)?.id;
	expect(memberId).toBeTruthy();
	await replaceMemberRoles(request, projectId, memberId as string, [viewer]);
	return memberId as string;
}

test("The Team page tells the roles through the group apart", async ({
	page,
	request,
	playwright,
}) => {
	const member = await createGroupMember(request, playwright, "MEMBER");
	const memberId = await giveDirectRole(request, one, member.userId);
	await signIn(page);
	await page.goto(`${BASE_URL}/projects/${one}/team`);

	const row = memberRow(page, member.username);
	await expect(
		row.getByRole("button", { name: "Change role: Viewer" }),
	).toBeVisible();
	await expect(
		row.getByRole("list", { name: "Through the group:" }),
	).toHaveText(WORK);

	await row.getByRole("button", { name: "Member actions" }).click();
	const menu = page.getByRole("menu");
	await expect(
		menu.getByText(
			`Has access through the project group "${GROUP}" and can only be removed there.`,
		),
	).toBeVisible();
	await expect(menu.getByRole("menuitem", { name: /^Remove/ })).toHaveCount(0);
	await page.keyboard.press("Escape");
	const refused = await request.delete(
		`${API_URL}/projects/${one}/members/${memberId}`,
	);
	expect(refused.status()).toBe(409);
	expect(await errorCode(refused)).toBe("PROJECT_MEMBER_FROM_GROUP");

	await row.getByRole("button", { name: "Change role: Viewer" }).click();
	const dialog = page.getByRole("dialog", { name: "Change role" });
	await setRole(page, dialog, /role/i, "Viewer", false);
	await dialog.getByRole("button", { name: "Assign role" }).click();
	await expect(dialog).toBeHidden();
	await expect(
		row.getByRole("button", { name: "Change role: No direct role" }),
	).toBeVisible();
	expect(await projectsOf(playwright, member.username)).toEqual([ONE, TWO]);
});

test("The description of a member of the group is edited from their menu", async ({
	page,
	request,
	playwright,
}) => {
	const member = await createGroupMember(request, playwright, "MEMBER");
	await signIn(page);
	await page.goto(`${BASE_URL}/projects/${one}/team`);
	const actions = memberRow(page, member.username).getByRole("button", {
		name: "Member actions",
	});
	const dialog = page.getByRole("dialog", { name: "Edit description" });
	const text = dialog.getByRole("textbox", { name: "Description" });
	const openEditor = async () => {
		await actions.click();
		await page.getByRole("menuitem", { name: "Edit description" }).click();
		await expect(dialog).toBeVisible();
	};

	await openEditor();
	await text.fill("Looks after the mobile app");
	await dialog.getByRole("button", { name: "Save" }).click();
	await expect(dialog).toBeHidden();

	await page.reload();
	await openEditor();
	await expect(text).toHaveValue("Looks after the mobile app");
});

test("Moving a project changes who has access, after a question", async ({
	page,
	request,
	playwright,
}) => {
	const target = await createProjectGroup(request, name("TARGET"));
	const before = await createGroupMember(request, playwright, "BEFORE");
	const after = await createPerson(request, playwright, name("AFTER"));
	await addGroupMember(request, target, after.userId, [work]);
	await signIn(page);
	await openProjectsPage(page);

	const move = async (menuitem: string) => {
		await page.getByRole("button", { name: `More actions for ${ONE}` }).click();
		await page.getByRole("menuitem", { name: "Move to group" }).click();
		await page
			.getByRole("menuitemradio", { name: menuitem, exact: true })
			.click();
		return page.getByRole("alertdialog");
	};

	let question = await move(name("TARGET"));
	await expect(question).toContainText(
		"The members of the new group get access to this project",
	);
	await expect(question).toContainText(
		"The members of the current group lose the access they have through that group.",
	);
	await question.getByRole("button", { name: "Cancel" }).click();
	expect(await groupOfProject(request, one)).toBe(group);

	question = await move(name("TARGET"));
	await question.getByRole("button", { name: "Move project" }).click();
	await expect(question).toBeHidden();
	await expect.poll(() => groupOfProject(request, one)).toBe(target);
	expect(await projectsOf(playwright, before.username)).toEqual([TWO]);
	expect(await projectsOf(playwright, after.username)).toEqual([ONE]);

	question = await move("No group");
	await question.getByRole("button", { name: "Take out of group" }).click();
	await expect(question).toBeHidden();
	await expect.poll(() => groupOfProject(request, one)).toBeNull();
	expect(await projectsOf(playwright, before.username)).toEqual([TWO]);
	expect(await projectsOf(playwright, after.username)).toEqual([]);
});

test("A group with members, and a role a group uses, cannot be deleted", async ({
	page,
	request,
	playwright,
}) => {
	const member = await createGroupMember(request, playwright, "MEMBER");
	await signIn(page);
	await openProjectsPage(page);
	await page
		.getByRole("button", { name: `Actions for group ${GROUP}` })
		.click();
	await page.getByRole("menuitem", { name: "Delete" }).click();
	await page
		.getByRole("alertdialog")
		.getByRole("button", { name: "Delete group" })
		.click();
	await expect(
		page.getByText(
			"This group still has members. Remove them first, then delete the group.",
		),
	).toBeVisible();

	await page.goto(`${BASE_URL}/admin/global-roles`);
	await page
		.getByRole("row", { name: new RegExp(WORK) })
		.getByRole("button", { name: "Delete role" })
		.click();
	const dialog = page.getByRole("dialog", { name: "Delete role" });
	await dialog.getByRole("button", { name: "Delete role" }).click();
	await expect(
		dialog.getByText(
			"This role is used in a project group. Take it away from the group's members first.",
		),
	).toBeVisible();
	expect(await projectsOf(playwright, member.username)).toEqual([ONE, TWO]);
});

test("A group lead hands out the roles they may assign, in their group only", async ({
	page,
	request,
	playwright,
}) => {
	const other = await createProjectGroup(request, name("OTHER"));
	const colleague = await createPerson(request, playwright, name("NEWHIRE"));
	const lead = await createPerson(request, playwright, name("LEAD"));
	await roleInProjects(request, name("WRITER"), "tasks:write");
	await createGlobalRole(
		request,
		name("LEADS"),
		policyOf(
			allow(
				["project_groups:read", "project_groups:write"],
				[`project_group/${group}`],
			),
			allow(["roles:assign"], [`project_group/${group}/role/${work}`]),
			allow(["roles:read", "users:read"], ["role/*", "user/*"]),
		),
	);
	await assignGlobalRoles(request, lead.userId, [name("LEADS")]);

	await signIn(page, lead.username, RESTRICTED_PASSWORD);
	await openGroupPage(page);
	const dialog = await chooseNewMember(
		page,
		colleague.username,
		name("WRITER"),
	);
	await dialog.getByRole("button", { name: "Add member" }).click();
	await expect(
		dialog.getByText("You don't have permission to assign one of these roles."),
	).toBeVisible();
	expect(await listGroupMembers(request, group)).toEqual([]);

	await setRole(page, dialog, "Role", name("WRITER"), false);
	await setRole(page, dialog, "Role", WORK, true);
	await dialog.getByRole("button", { name: "Add member" }).click();
	await expect(dialog).toBeHidden();
	expect(await projectsOf(playwright, colleague.username)).toEqual([ONE, TWO]);

	await asUser(playwright, lead.username, async (api) => {
		const refused = await putGroupMember(api, other, colleague.userId, [work]);
		expect(refused.status()).toBe(403);
		expect(await errorCode(refused)).toBe("FORBIDDEN");
	});
});

test("A lead who may not see the users is told so", async ({
	page,
	request,
	playwright,
}) => {
	const lead = await createPerson(request, playwright, name("LEAD"));
	const role = await createGlobalRole(
		request,
		name("LEADS"),
		policyOf(
			allow(
				["project_groups:read", "project_groups:write"],
				[`project_group/${group}`],
			),
			allow(["roles:assign"], [`project_group/${group}/role/*`]),
			allow(["roles:read"], ["role/*"]),
		),
	);
	// Without the default role, which lets its holders see the users.
	expect((await putUserRoles(request, lead.userId, [role.id])).ok()).toBe(true);

	await signIn(page, lead.username, RESTRICTED_PASSWORD);
	await openGroupPage(page);
	await page.getByRole("button", { name: "Add member" }).first().click();
	await expect(
		page
			.getByRole("dialog", { name: "Add member" })
			.getByText(
				"You don't have permission to see the users of this workspace",
			),
	).toBeVisible();
});

test("A member learns nothing about other groups", async ({
	page,
	request,
	playwright,
}) => {
	const other = await createProjectGroup(request, name("OTHER"));
	await createProjectInGroup(request, name("HIDDEN"), other);
	const member = await createGroupMember(request, playwright, "MEMBER");

	const answers: Array<Promise<string>> = [];
	page.on("response", (response) => {
		if (response.url().includes("/api/v1/")) {
			answers.push(response.text().catch(() => ""));
		}
	});
	await signIn(page, member.username, RESTRICTED_PASSWORD);
	await openProjectsPage(page);
	await expect(
		page.getByRole("region", { name: GROUP, exact: true }),
	).toBeVisible();
	await page.goto(`${BASE_URL}/project-groups/${group}`);
	await expect(
		page.getByText(
			"You don't have permission to see the members of this group",
		),
	).toBeVisible();
	await page.goto(`${BASE_URL}/project-groups/${other}`);
	await expect(
		page.getByText("This project group does not exist, or you cannot see it."),
	).toBeVisible();

	const all = (await Promise.all(answers)).join("\n");
	expect(all).toContain(GROUP);
	expect(all).not.toContain(name("OTHER"));
	expect(all).not.toContain(name("HIDDEN"));
	await asUser(playwright, member.username, async (api) => {
		expect((await listProjectGroups(api)).map((g) => g.name)).toEqual([GROUP]);
		for (const id of [group, other]) {
			const members = await api.get(`${API_URL}/project-groups/${id}/members`);
			expect(members.status()).toBe(403);
		}
	});
});

test("An agent joins only the projects it is allowed in", async ({
	page,
	request,
}) => {
	const agent = await createGlobalAgent(request, name("AGENT"), "acp");
	const allowIn = async (projects: string[]) => {
		const response = await request.patch(
			`${API_URL}/admin/agents/${agent.id}`,
			{ data: { allowed_project_ids: projects } },
		);
		expect(response.ok(), await response.text()).toBeTruthy();
	};
	const isIn = async (projectId: string) => {
		const response = await request.get(
			`${API_URL}/projects/${projectId}/members`,
		);
		expect(response.ok()).toBeTruthy();
		return (await response.text()).includes(agent.name);
	};
	await allowIn([one]);
	await addGroupMember(request, group, agent.id, [work]);
	expect([await isIn(one), await isIn(two)]).toEqual([true, false]);

	await signIn(page);
	await openGroupPage(page);
	await expect(memberRow(page, agent.handle)).toContainText("Limited");

	await allowIn([one, two]);
	expect([await isIn(one), await isIn(two)]).toEqual([true, true]);
	await page.reload();
	await expect(memberRow(page, agent.handle)).toBeVisible();
	await expect(memberRow(page, agent.handle)).not.toContainText("Limited");

	const deleted = await request.delete(
		`${API_URL}/projects/${one}/agents/${agent.id}`,
	);
	expect(deleted.ok()).toBeTruthy();
	expect([await isIn(one), await isIn(two)]).toEqual([false, false]);
	expect(await listGroupMembers(request, group)).toEqual([]);
});

test("Members with the same name, and long role names, can be told apart on a phone", async ({
	page,
	request,
	playwright,
}) => {
	const long = [
		name("READS_INVOICES_AND_THE_YEARLY_ACCOUNTS"),
		name("PLANS_THE_WAREHOUSE_AND_THE_SHIPPING"),
	];
	const roles = await Promise.all(long.map((r) => roleInProjects(request, r)));
	for (const [label, roleIds] of [
		["FIRST", roles],
		["SECOND", [work]],
	] as const) {
		const userId = await createUserWithPassword(request, playwright, {
			username: name(label),
			fullName: "Alex Kim",
		});
		await addGroupMember(request, group, userId, [...roleIds]);
	}

	await page.setViewportSize({ width: 390, height: 844 });
	await signIn(page);
	await page.goto(`${BASE_URL}/project-groups/${group}`);
	await expect(page.getByText("Alex Kim", { exact: true })).toHaveCount(2);
	for (const label of ["FIRST", "SECOND"]) {
		await expect(page.getByText(`@${name(label)}`)).toBeVisible();
	}
	const trigger = memberRow(page, name("FIRST")).getByRole("button", {
		name: /^Change role/,
	});
	for (const role of long) {
		const label = trigger.getByText(role, { exact: true });
		await expect(label).toBeInViewport({ ratio: 1 });
		expect(await label.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
			true,
		);
	}
});
