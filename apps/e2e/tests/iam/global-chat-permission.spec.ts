// spec: features/iam/global-chat-permission.feature
// seed: tests/seed.spec.ts
//
// Global chat (the floating chat button and the global Conversations page) is
// gated on conversations:read / conversations:write on the workspace's agents.
// The built-in USER role holds both; the other users here get their USER role
// replaced over the API. Setup goes through the API, and what each user may do
// is checked both in the browser and on the API itself.

import {
	type APIRequestContext,
	expect,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	assignGlobalRole,
	authRequest,
	BASE_URL,
	cleanupGlobalAgentsByPrefix,
	cleanupGlobalRolesByPrefix,
	cleanupUsersByPrefix,
	createGlobalAgent,
	createGlobalRole,
	newRunId,
	RESTRICTED_PASSWORD,
	type SeededConversation,
	signIn,
	startGlobalChat,
	waitForConversationTerminal,
} from "../helpers/e2e-api";
import {
	allow,
	asUser,
	createPerson,
	dataOf,
	deny,
	listGlobalRoles,
	policyOf,
} from "../helpers/iam";

test.skip(
	({ isMobile }) => isMobile,
	"The sidebar and the conversations list are laid out differently on mobile; desktop only",
);

const PREFIX = "E2E_IAMGCHAT_";
const RUN_ID = newRunId();
const FIRST_MESSAGE = "E2E_IAMGCHAT_FIRST_MESSAGE";
const CONVERSATIONS_URL = `${BASE_URL}/conversations`;
const AGENT_RESOURCES = ["agent", "agent/*"];
const CHAT_ACTIONS = ["conversations:read", "conversations:write"];
const MISSING_CONVERSATION_ID = "00000000-0000-4000-8000-000000000000";

let counter = 0;
const unique = (label: string) => `${PREFIX}${label}_${RUN_ID}${++counter}`;

let agent: { id: string; name: string };

async function cleanup(request: APIRequestContext) {
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalRolesByPrefix(request, PREFIX);
	await cleanupGlobalAgentsByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	agent = await createGlobalAgent(request, unique("AGENT"));
	await context.clearCookies();
});

test.afterEach(async ({ request }) => {
	await authRequest(request);
	await cleanup(request);
});

type Playwright = Parameters<typeof createPerson>[1];

/**
 * Replaces the user's USER role by a new one that allows `conversationActions`
 * on every global agent but `deniedAgentId`, which it denies them on.
 */
async function replaceUserRole(
	request: APIRequestContext,
	userId: string,
	conversationActions: string[],
	deniedAgentId?: string,
): Promise<void> {
	// Something unrelated to chat, so the role is not empty.
	const statements = [allow(["plugins:read"], ["plugin", "plugin/*"])];
	if (conversationActions.length > 0) {
		statements.push(allow(conversationActions, AGENT_RESOURCES));
	}
	if (deniedAgentId) {
		statements.push(deny(conversationActions, [`agent/${deniedAgentId}`]));
	}
	const role = await createGlobalRole(
		request,
		unique("ROLE"),
		policyOf(...statements),
	);
	await assignGlobalRole(request, userId, role.name);
}

/** A user who chatted while on the USER role, which was then replaced. */
async function userWithEarlierChat(
	request: APIRequestContext,
	playwright: Playwright,
	conversationActions: string[],
): Promise<{ username: string; chat: SeededConversation }> {
	const { username, userId } = await createPerson(
		request,
		playwright,
		unique("USER"),
	);
	const chat = await asUser(playwright, username, (api) =>
		startGlobalChat(api, agent.id, FIRST_MESSAGE),
	);
	await replaceUserRole(request, userId, conversationActions);
	return { username, chat };
}

// ─── Locators ────────────────────────────────────────────────────────────────

const chatButton = (page: Page) =>
	page.getByRole("button", { name: "Chat with AI Agent" });
const sidebarItem = (page: Page) =>
	page.getByRole("link", { name: "Conversations", exact: true });
const agentsCard = (page: Page) => page.getByText("AI Agents", { exact: true });
const newConversation = (page: Page) =>
	page.getByRole("button", { name: "New conversation" });
const composer = (page: Page) =>
	page.getByRole("textbox", { name: "Message input" });

/** Opens the home page and waits until its cards are there. */
async function openHome(page: Page) {
	await page.goto(`${BASE_URL}/home`);
	await expect(page.getByText("Team Members", { exact: true })).toBeVisible();
}

// ─── API statuses ────────────────────────────────────────────────────────────

const listStatus = async (api: APIRequestContext) =>
	(await api.get(`${API_URL}/agents/conversations`)).status();
const readStatus = async (api: APIRequestContext, id: string) =>
	(await api.get(`${API_URL}/agents/conversations/${id}`)).status();
const startStatus = async (api: APIRequestContext, agentId = agent.id) =>
	(
		await api.post(`${API_URL}/agents/${agentId}/chat-sessions`, {
			data: { message: "Hello" },
		})
	).status();
const continueStatus = async (api: APIRequestContext, sessionId: string) =>
	(
		await api.post(`${API_URL}/agents/chat-sessions/${sessionId}/messages`, {
			data: { message: "Hello again" },
		})
	).status();

// ─── The default role ────────────────────────────────────────────────────────

test.describe("The default role", () => {
	test("A user with the default role can use global chat", async ({
		page,
		request,
		playwright,
	}) => {
		const { username } = await createPerson(
			request,
			playwright,
			unique("USER"),
		);
		await signIn(page, username, RESTRICTED_PASSWORD);

		await openHome(page);
		await expect(chatButton(page)).toBeVisible();
		await expect(agentsCard(page)).toBeVisible();

		await sidebarItem(page).click();
		await expect(page).toHaveURL(/\/conversations(\?.*)?$/);
		await expect(newConversation(page)).toBeVisible();
		await expect(composer(page)).toBeVisible();
	});

	test("The API lets a user with the default role start and read a chat", async ({
		request,
		playwright,
	}) => {
		const { username } = await createPerson(
			request,
			playwright,
			unique("USER"),
		);
		await asUser(playwright, username, async (api) => {
			const { id } = await startGlobalChat(api, agent.id, FIRST_MESSAGE);
			expect(await listStatus(api)).toBe(200);
			expect(await readStatus(api, id)).toBe(200);
			expect(await readStatus(api, MISSING_CONVERSATION_ID)).toBe(404);
		});
	});
});

// ─── A role without the conversations permissions ────────────────────────────

test.describe("A role without the conversations permissions", () => {
	test("Global chat is hidden from the workspace pages", async ({
		page,
		request,
		playwright,
	}) => {
		const { username, userId } = await createPerson(
			request,
			playwright,
			unique("USER"),
		);
		await replaceUserRole(request, userId, []);
		await signIn(page, username, RESTRICTED_PASSWORD);

		// The button and the item only appear once the permissions are known, so
		// wait for them before concluding that something is hidden.
		const permissions = page.waitForResponse((r) =>
			r.url().endsWith("/users/me/global-permissions"),
		);
		await openHome(page);
		await permissions;
		await expect(page.getByRole("link", { name: "My work" })).toBeVisible();
		await expect(chatButton(page)).toHaveCount(0);
		await expect(sidebarItem(page)).toHaveCount(0);
		await expect(agentsCard(page)).toHaveCount(0);
	});

	for (const target of ["the global Conversations page", "a conversation"]) {
		test(`Opening ${target} directly shows the no-permission page`, async ({
			page,
			request,
			playwright,
		}) => {
			const { username, chat } = await userWithEarlierChat(
				request,
				playwright,
				[],
			);
			await signIn(page, username, RESTRICTED_PASSWORD);

			await page.goto(
				target === "a conversation"
					? `${CONVERSATIONS_URL}/${chat.id}`
					: CONVERSATIONS_URL,
			);

			await expect(
				page.getByText("You don't have permission to view conversations"),
			).toBeVisible();
			await expect(
				page.getByText("Ask a workspace administrator", { exact: false }),
			).toBeVisible();
			await expect(newConversation(page)).toHaveCount(0);
			await expect(composer(page)).toHaveCount(0);
			await expect(page.getByText(FIRST_MESSAGE)).toHaveCount(0);
		});
	}

	test("The API refuses global chat, also for the user's earlier conversation", async ({
		request,
		playwright,
	}) => {
		const { username, chat } = await userWithEarlierChat(
			request,
			playwright,
			[],
		);
		await asUser(playwright, username, async (api) => {
			expect(await listStatus(api)).toBe(403);
			expect(await readStatus(api, chat.id)).toBe(403);
			expect(await readStatus(api, MISSING_CONVERSATION_ID)).toBe(403);
			expect(await startStatus(api)).toBe(403);
			expect(await continueStatus(api, chat.chatSessionId)).toBe(403);

			expect((await api.get(`${API_URL}/agents`)).status()).toBe(200);
		});
	});
});

// ─── Read-only access ────────────────────────────────────────────────────────

test.describe("Read-only access", () => {
	test("A user with only conversations:read reads conversations but cannot change them", async ({
		page,
		request,
		playwright,
	}) => {
		const { username, chat } = await userWithEarlierChat(request, playwright, [
			"conversations:read",
		]);
		// The message is only shown once the runner has recorded it.
		await asUser(playwright, username, (api) =>
			waitForConversationTerminal(api, `/agents/conversations/${chat.id}`),
		);
		await signIn(page, username, RESTRICTED_PASSWORD);

		await page.goto(CONVERSATIONS_URL);
		const item = page.locator(`a[href="/conversations/${chat.id}"]`).first();
		await expect(item).toBeVisible();
		await expect(newConversation(page)).toHaveCount(0);
		await expect(
			page.getByRole("button", { name: "More actions" }),
		).toHaveCount(0);
		await expect(composer(page)).toHaveCount(0);

		await item.click();
		await expect(page).toHaveURL(new RegExp(`/conversations/${chat.id}$`));
		await expect(page.getByText(FIRST_MESSAGE).first()).toBeVisible();
		await expect(composer(page)).toHaveCount(0);

		await openHome(page);
		await expect(sidebarItem(page)).toBeVisible();
		await expect(chatButton(page)).toHaveCount(0);
	});

	test("The API refuses changes from a user with only conversations:read", async ({
		request,
		playwright,
	}) => {
		const { username, chat } = await userWithEarlierChat(request, playwright, [
			"conversations:read",
		]);
		await asUser(playwright, username, async (api) => {
			expect(await listStatus(api)).toBe(200);
			expect(await readStatus(api, chat.id)).toBe(200);

			const url = `${API_URL}/agents/conversations/${chat.id}`;
			expect(await startStatus(api)).toBe(403);
			expect(await continueStatus(api, chat.chatSessionId)).toBe(403);
			expect((await api.patch(url, { data: { title: "x" } })).status()).toBe(
				403,
			);
			expect((await api.delete(url)).status()).toBe(403);
		});
	});
});

// ─── A role that denies one agent ────────────────────────────────────────────

test.describe("A role that denies one agent", () => {
	/** A user who may chat with every global agent but `denied`. */
	async function userWithDeniedAgent(
		request: APIRequestContext,
		playwright: Playwright,
	) {
		const denied = await createGlobalAgent(request, unique("DENIED"));
		const { username, userId } = await createPerson(
			request,
			playwright,
			unique("USER"),
		);
		await replaceUserRole(request, userId, CHAT_ACTIONS, denied.id);
		return { username, denied };
	}

	test("The chat picker offers the other agent but not the denied one", async ({
		page,
		request,
		playwright,
	}) => {
		const { username, denied } = await userWithDeniedAgent(request, playwright);
		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(CONVERSATIONS_URL);

		// The picker is labelled with the agent when that is the only choice.
		await page
			.getByRole("button", { name: "Select an agent…" })
			.or(page.getByRole("button", { name: agent.name, exact: true }))
			.click();
		const search = page.getByRole("combobox", { name: "Search…" });
		const option = (name: string) =>
			page.getByRole("option", { name, exact: true });

		await search.fill(agent.name);
		await expect(option(agent.name)).toBeVisible();
		// The previous results stay until the new ones arrive, so wait for the
		// empty result before concluding that the denied agent is missing.
		await search.fill(denied.name);
		await expect(page.getByText("No matches", { exact: true })).toBeVisible();
		await expect(option(denied.name)).toHaveCount(0);
	});

	test("The API refuses a chat with the denied agent only", async ({
		request,
		playwright,
	}) => {
		const { username, denied } = await userWithDeniedAgent(request, playwright);
		await asUser(playwright, username, async (api) => {
			const listed = async (chattable: boolean) => {
				const response = await api.get(`${API_URL}/agents`, {
					params: {
						ids: `${agent.id},${denied.id}`,
						...(chattable ? { chattable: "true" } : {}),
					},
				});
				expect(response.status()).toBe(200);
				const { items } = await dataOf<{ items: { id: string }[] }>(response);
				return items.map((a) => a.id).sort();
			};
			expect(await listed(true)).toEqual([agent.id]);
			expect(await listed(false)).toEqual([agent.id, denied.id].sort());

			expect(await startStatus(api, denied.id)).toBe(403);
			await startGlobalChat(api, agent.id, FIRST_MESSAGE);
		});
	});
});

// ─── The role editor ─────────────────────────────────────────────────────────

test("The permissions are switches of a workspace role", async ({
	page,
	request,
	playwright,
}) => {
	await signIn(page);
	await page.goto(`${BASE_URL}/admin/global-roles`);
	await page.getByRole("button", { name: "New Role" }).click();
	const dialog = page.getByRole("dialog", { name: "Create Role" });
	const roleName = unique("EDITOR");
	await dialog.getByRole("textbox", { name: "Role Name" }).fill(roleName);
	for (const label of ["View Global Chat", "Use Global Chat"]) {
		await dialog.getByRole("switch", { name: label, exact: true }).click();
	}
	await dialog.getByRole("button", { name: "Create Role" }).click();
	await expect(dialog).toBeHidden();

	const stored = (await listGlobalRoles(request)).find(
		(role) => role.name === roleName,
	);
	expect(stored?.policy.statements).toHaveLength(1);
	const [statement] = stored?.policy.statements ?? [];
	expect(statement.effect).toBe("Allow");
	// The editor writes every action of a domain as "<domain>:*".
	expect(statement.actions).toEqual(["conversations:*"]);
	expect([...statement.resources].sort()).toEqual(AGENT_RESOURCES);

	const { username, userId } = await createPerson(
		request,
		playwright,
		unique("USER"),
	);
	await assignGlobalRole(request, userId, roleName);
	await asUser(playwright, username, async (api) => {
		const { id } = await startGlobalChat(api, agent.id, FIRST_MESSAGE);
		expect(await listStatus(api)).toBe(200);
		expect(await readStatus(api, id)).toBe(200);
	});
});
