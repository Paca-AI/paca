// spec: features/projects/agents.feature
// seed: tests/seed.spec.ts

import {
	type APIRequestContext,
	expect,
	type Locator,
	type Page,
	test,
} from "@playwright/test";
import {
	API_URL,
	BASE_URL,
	cleanupGlobalAgentsByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createGlobalAgent,
	createProject,
	createProjectAgent,
	createUserWithProjectPermissions,
	handleFor,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import {
	closeRoleSelect,
	openRoleSelect,
	setRole,
} from "../helpers/role-select";

const PROJECT_PREFIX = "E2E_AGENTS_";
const RUN_ID = newRunId();

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PROJECT_PREFIX);
	await cleanupUsersByPrefix(request, PROJECT_PREFIX);
}

const agentsUrl = (projectId: string) =>
	`${BASE_URL}/projects/${projectId}/agents`;

// The agent card is a plain <div class="group ..."> with no role or test id;
// anchoring on its (unique) name text and taking the innermost `group`
// ancestor is the least brittle handle available.
const agentCard = (page: Page, name: string): Locator =>
	page
		.locator("div.group")
		.filter({ has: page.getByText(name, { exact: true }) })
		.last();

const openCardMenu = async (page: Page, name: string) => {
	// The trigger is `opacity-0 group-hover:opacity-100`, and hover never
	// fires on touch projects, so force the click.
	await agentCard(page, name).getByRole("button").click({ force: true });
};

const openCreateDialog = async (page: Page) => {
	await page.getByRole("button", { name: "New Agent" }).click();
	const dialog = page.getByRole("dialog", { name: "Create AI Agent" });
	await expect(dialog).toBeVisible();
	return dialog;
};

const fillAgentName = async (dialog: Locator, name: string) => {
	await dialog.getByRole("textbox", { name: /^Name/ }).fill(name);
};

// The wizard has three steps: identity, AI configuration, and the project role.
const continueToStep2 = async (dialog: Locator) => {
	await dialog.getByRole("button", { name: "Continue" }).click();
	await expect(dialog.getByText("2 / 3")).toBeVisible();
};

const continueToRoleStep = async (dialog: Locator) => {
	await dialog.getByRole("button", { name: "Continue" }).click();
	await expect(dialog.getByText("3 / 3")).toBeVisible();
};

// The roles are a searchable multi-select: an agent can hold several in a
// project. Its options open in a popover outside the dialog.
const selectProjectRole = async (dialog: Locator, name = "Editor") => {
	await setRole(dialog.page(), dialog, "Project Role", name, true);
};

// The roles a project agent joined the project with: its membership, by the
// agent's own member id.
const agentProjectRole = async (
	request: APIRequestContext,
	projectId: string,
	agentName: string,
): Promise<string[] | undefined> => {
	const agentsResponse = await request.get(
		`${API_URL}/projects/${projectId}/agents`,
	);
	expect(agentsResponse.ok()).toBeTruthy();
	const agents: Array<{ handle: string; member_id: string }> = (
		await agentsResponse.json()
	).data.items;
	const agent = agents.find((a) => a.handle === handleFor(agentName));
	const membersResponse = await request.get(
		`${API_URL}/projects/${projectId}/members`,
	);
	expect(membersResponse.ok()).toBeTruthy();
	const body = (await membersResponse.json()).data;
	const members: Array<{ id: string; roles: Array<{ name: string }> }> =
		body.items ?? body;
	return members
		.find((m) => m.id === agent?.member_id)
		?.roles.map((r) => r.name);
};

const fillLlmApiKey = async (dialog: Locator) => {
	await dialog.getByLabel(/^API Key/).fill("sk-ant-e2e-placeholder-key");
	const baseUrl = dialog.getByRole("textbox", { name: /^Base URL/ });
	if ((await baseUrl.inputValue()) === "") {
		await baseUrl.fill("https://api.anthropic.com");
	}
};

// ===========================================================================
// Rule: Project Agents page — loading, empty state, and permission-gated actions
// ===========================================================================

test.describe("Project Agents page", () => {
	let projectId: string;

	test.beforeEach(async ({ request, context }) => {
		await cleanup(request);
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}PROJECT_${RUN_ID}`,
		);
		await context.clearCookies();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The Agents page shows a loading skeleton while agents are being fetched", async ({
		page,
	}) => {
		await signIn(page);

		// Hold the agent list response so the skeleton stays on screen.
		const listUrl = new RegExp(`/api/v1/projects/${projectId}/agents(\\?.*)?$`);
		await page.route(listUrl, async (route) => {
			if (route.request().method() !== "GET") {
				await route.continue();
				return;
			}
			await new Promise((resolve) => setTimeout(resolve, 2_000));
			await route.continue();
		});

		await page.goto(agentsUrl(projectId));

		// Skeleton cards expose no role or text — data-slot is the only handle.
		await expect(page.locator('[data-slot="skeleton"]').first()).toBeVisible();
		await expect(page.getByText("No agents yet")).not.toBeVisible();

		await expect(page.getByText("No agents yet")).toBeVisible({
			timeout: 10_000,
		});
	});

	test("A project with no agents shows an empty state", async ({ page }) => {
		await signIn(page);
		await page.goto(agentsUrl(projectId));

		await expect(page.getByText("No agents yet")).toBeVisible();
		await expect(
			page.getByRole("button", { name: "Create your first agent" }),
		).toBeVisible();
	});

	test('The "New Agent" button is visible with agents.write and project.members.write permissions', async ({
		page,
	}) => {
		// The admin account holds every permission.
		await signIn(page);
		await page.goto(agentsUrl(projectId));

		await expect(
			page.getByRole("heading", { name: "AI Agents" }),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "New Agent" })).toBeVisible();
	});

	test('The "New Agent" button is hidden without agents.write permission', async ({
		page,
		request,
		playwright,
	}) => {
		const username = `${PROJECT_PREFIX}READER_${RUN_ID}`;
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username,
			roleName: `${PROJECT_PREFIX}READ_ONLY_${RUN_ID}`,
			permissions: { "agents:read": true },
		});

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(agentsUrl(projectId));

		await expect(
			page.getByRole("heading", { name: "AI Agents" }),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "New Agent" })).toHaveCount(
			0,
		);
	});

	test('The "New Agent" button stays hidden with agents.write but no project.members.write', async ({
		page,
		request,
		playwright,
	}) => {
		const username = `${PROJECT_PREFIX}WRITER_${RUN_ID}`;
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username,
			roleName: `${PROJECT_PREFIX}WRITE_ONLY_${RUN_ID}`,
			permissions: { "agents:read": true, "agents:write": true },
		});

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(agentsUrl(projectId));

		await expect(
			page.getByRole("heading", { name: "AI Agents" }),
		).toBeVisible();
		await expect(page.getByRole("button", { name: "New Agent" })).toHaveCount(
			0,
		);
	});

	test("The per-card configure/delete menu is hidden without agents.write permission", async ({
		page,
		request,
		playwright,
	}) => {
		const agentName = `${PROJECT_PREFIX}READONLY_BOT_${RUN_ID}`;
		await createProjectAgent(request, projectId, agentName);
		const username = `${PROJECT_PREFIX}READER_${RUN_ID}`;
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username,
			roleName: `${PROJECT_PREFIX}READ_ONLY_${RUN_ID}`,
			permissions: { "agents:read": true },
		});

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(agentsUrl(projectId));

		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
		await expect(agentCard(page, agentName).getByRole("button")).toHaveCount(0);
	});

	test("An agent card shows its name, handle, and provider badge", async ({
		page,
		request,
	}) => {
		const agentName = `${PROJECT_PREFIX}CARD_BOT_${RUN_ID}`;
		const agent = await createProjectAgent(
			request,
			projectId,
			agentName,
			"llm",
			{
				llmProvider: "anthropic",
				llmModel: "claude-sonnet-4-6",
			},
		);

		await signIn(page);
		await page.goto(agentsUrl(projectId));

		const card = agentCard(page, agentName);
		await expect(card.getByText(`@${agent.handle}`)).toBeVisible();
		await expect(card.getByText("anthropic", { exact: true })).toBeVisible();
		await expect(card.getByText("anthropic/claude-sonnet-4-6")).toBeVisible();
	});

	test("An ACP agent card shows a connection status dot instead of a model", async ({
		page,
		request,
	}) => {
		const agentName = `${PROJECT_PREFIX}ACP_BOT_${RUN_ID}`;
		await createProjectAgent(request, projectId, agentName, "acp", {
			acpProvider: "claude-code",
		});

		await signIn(page);
		await page.goto(agentsUrl(projectId));

		const card = agentCard(page, agentName);
		await expect(card.getByText("claude-code", { exact: true })).toBeVisible();
		await expect(card.getByText("Offline")).toBeVisible();
	});
});

// ===========================================================================
// Rule: Creating an LLM-type agent
// ===========================================================================

test.describe("Creating an LLM-type agent", () => {
	let projectId: string;

	test.beforeEach(async ({ request, context, page }) => {
		await cleanup(request);
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}CREATE_PROJECT_${RUN_ID}`,
		);
		await context.clearCookies();
		await signIn(page);
		await page.goto(agentsUrl(projectId));
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("The create dialog opens on step 1 with the LLM type selected by default", async ({
		page,
	}) => {
		const dialog = await openCreateDialog(page);

		await expect(dialog.getByText("1 / 3")).toBeVisible();
		await expect(
			dialog.getByRole("button", { name: /LLM \(API key\)/ }),
		).toHaveClass(/border-primary/);
		await expect(dialog.getByText("Start from a preset")).toBeVisible();
		await expect(
			dialog.getByRole("button", { name: /Software Engineer/ }),
		).toBeVisible();
	});

	test("Step 1 requires a name and a handle before continuing, and does not ask for a role", async ({
		page,
	}) => {
		const dialog = await openCreateDialog(page);
		const continueButton = dialog.getByRole("button", { name: "Continue" });

		await expect(continueButton).toBeDisabled();

		await fillAgentName(dialog, `${PROJECT_PREFIX}NEW_BOT_${RUN_ID}`);
		await expect(dialog.getByRole("textbox", { name: /^Handle/ })).toHaveValue(
			`e2e-agents-new-bot-${RUN_ID.toLowerCase()}`,
		);
		await expect(continueButton).toBeEnabled();

		// The project role is the third step, not a field of the identity step.
		await expect(dialog.getByRole("combobox")).toHaveCount(0);
		await expect(dialog.getByText("Project Role")).toHaveCount(0);
	});

	test("Selecting a preset pre-fills the provider, model, and system prompt", async ({
		page,
	}) => {
		const dialog = await openCreateDialog(page);

		await dialog.getByRole("button", { name: /Code Reviewer/ }).click();
		await fillAgentName(dialog, `${PROJECT_PREFIX}PRESET_BOT_${RUN_ID}`);
		await continueToStep2(dialog);

		await expect(dialog.getByRole("combobox").first()).toContainText(
			"anthropic",
		);
		await expect(
			dialog.getByRole("textbox", { name: /System Prompt/ }),
		).toHaveValue(/meticulous code reviewer/);
	});

	test("Step 2 requires a provider, model, base URL, and API key before continuing to the role", async ({
		page,
	}) => {
		const dialog = await openCreateDialog(page);
		await fillAgentName(dialog, `${PROJECT_PREFIX}LLM_BOT_${RUN_ID}`);
		await continueToStep2(dialog);

		// Nothing is created here: the last step's button does that.
		const continueButton = dialog.getByRole("button", { name: "Continue" });
		await expect(continueButton).toBeDisabled();
		await expect(
			dialog.getByRole("button", { name: "Create Agent" }),
		).toHaveCount(0);

		await fillLlmApiKey(dialog);
		await expect(continueButton).toBeEnabled();
	});

	test("Step 3 asks for the project role, and the agent cannot be created without one", async ({
		page,
	}) => {
		const dialog = await openCreateDialog(page);
		await fillAgentName(dialog, `${PROJECT_PREFIX}ROLE_STEP_${RUN_ID}`);
		await continueToStep2(dialog);
		await fillLlmApiKey(dialog);
		await continueToRoleStep(dialog);

		await expect(
			dialog.getByText("Choose the agent's role in this project"),
		).toBeVisible();
		await expect(
			dialog.getByText(
				"Controls what the agent can read and modify in this project.",
			),
		).toBeVisible();
		// Every project role is offered with what it grants; nothing is preselected.
		const list = await openRoleSelect(dialog.page(), dialog, "Project Role");
		const roles = list.getByRole("option");
		await expect(roles.first()).toBeVisible();
		await expect(roles.first()).toHaveAttribute("aria-selected", "false");
		await closeRoleSelect(dialog.page(), "Project Role");
		// A project agent always has a role: there is no "no role" choice.
		await expect(dialog.getByText("No global role")).toHaveCount(0);

		const createButton = dialog.getByRole("button", { name: "Create Agent" });
		await expect(createButton).toBeDisabled();

		await selectProjectRole(dialog);
		await expect(createButton).toBeEnabled();

		// Backing out is free: nothing has been created.
		await dialog.getByRole("button", { name: "Back" }).click();
		await expect(dialog.getByText("2 / 3")).toBeVisible();
	});

	test("Creating a valid LLM agent adds it to the list and closes the dialog", async ({
		page,
	}) => {
		const agentName = `${PROJECT_PREFIX}LLM_CREATED_${RUN_ID}`;
		const dialog = await openCreateDialog(page);
		await fillAgentName(dialog, agentName);
		await continueToStep2(dialog);
		await fillLlmApiKey(dialog);
		await continueToRoleStep(dialog);
		await selectProjectRole(dialog);
		await dialog.getByRole("button", { name: "Create Agent" }).click();

		await expect(dialog).not.toBeVisible();
		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
	});

	test("The project agent joins the project with the role chosen in step 3", async ({
		page,
		request,
	}) => {
		const agentName = `${PROJECT_PREFIX}ROLE_CHOSEN_${RUN_ID}`;
		const dialog = await openCreateDialog(page);
		await fillAgentName(dialog, agentName);
		await continueToStep2(dialog);
		await fillLlmApiKey(dialog);
		await continueToRoleStep(dialog);
		await selectProjectRole(dialog, "Viewer");
		await dialog.getByRole("button", { name: "Create Agent" }).click();

		await expect(dialog).not.toBeVisible();
		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
		expect(await agentProjectRole(request, projectId, agentName)).toEqual([
			"Viewer",
		]);
	});

	test("A project agent can be given several roles in step 3", async ({
		page,
		request,
	}) => {
		const agentName = `${PROJECT_PREFIX}ROLES_CHOSEN_${RUN_ID}`;
		const dialog = await openCreateDialog(page);
		await fillAgentName(dialog, agentName);
		await continueToStep2(dialog);
		await fillLlmApiKey(dialog);
		await continueToRoleStep(dialog);
		await selectProjectRole(dialog, "Viewer");
		await selectProjectRole(dialog, "Editor");
		await dialog.getByRole("button", { name: "Create Agent" }).click();

		await expect(dialog).not.toBeVisible();
		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
		// A membership lists its roles by name.
		expect(await agentProjectRole(request, projectId, agentName)).toEqual([
			"Editor",
			"Viewer",
		]);
	});

	test("Cancelling step 1 discards the in-progress agent", async ({ page }) => {
		const agentName = `${PROJECT_PREFIX}CANCELLED_${RUN_ID}`;
		const dialog = await openCreateDialog(page);
		await fillAgentName(dialog, agentName);
		await dialog.getByRole("button", { name: "Cancel" }).click();

		await expect(dialog).not.toBeVisible();
		await expect(page.getByText(agentName, { exact: true })).toHaveCount(0);
	});
});

// ===========================================================================
// Rule: Creating an ACP-type agent and setting up its local bridge
// ===========================================================================

test.describe("Creating an ACP-type agent and setting up its local bridge", () => {
	let projectId: string;

	test.beforeEach(async ({ request, context }) => {
		await cleanup(request);
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}ACP_PROJECT_${RUN_ID}`,
		);
		await context.clearCookies();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	const selectAcpType = async (dialog: Locator) => {
		await dialog.getByRole("button", { name: /ACP \(local CLI\)/ }).click();
	};

	test("Switching to the ACP agent type hides the LLM-only fields", async ({
		page,
	}) => {
		await signIn(page);
		await page.goto(agentsUrl(projectId));

		const dialog = await openCreateDialog(page);
		await selectAcpType(dialog);
		await expect(dialog.getByText("Start from a preset")).toHaveCount(0);

		await fillAgentName(dialog, `${PROJECT_PREFIX}ACP_FIELDS_${RUN_ID}`);
		await continueToStep2(dialog);

		await expect(dialog.getByText("ACP Server")).toBeVisible();
		await expect(
			dialog.getByRole("textbox", { name: /System Prompt/ }),
		).toHaveCount(0);
	});

	test("The custom ACP provider requires a shell command before continuing", async ({
		page,
	}) => {
		await signIn(page);
		await page.goto(agentsUrl(projectId));

		const dialog = await openCreateDialog(page);
		await selectAcpType(dialog);
		await fillAgentName(dialog, `${PROJECT_PREFIX}CUSTOM_ACP_${RUN_ID}`);
		await continueToStep2(dialog);

		await dialog.getByRole("combobox").first().click();
		await page.getByRole("option", { name: "Custom…" }).click();

		const continueButton = dialog.getByRole("button", { name: "Continue" });
		await expect(continueButton).toBeDisabled();

		await dialog
			.getByRole("textbox", { name: "Command" })
			.fill("npx -y my-acp-server");
		await expect(continueButton).toBeEnabled();
	});

	test("Creating an ACP agent opens the setup dialog with the sign-in commands and no secret", async ({
		page,
	}) => {
		const agentName = `${PROJECT_PREFIX}ACP_CREATED_${RUN_ID}`;
		await signIn(page);
		await page.goto(agentsUrl(projectId));

		const dialog = await openCreateDialog(page);
		await selectAcpType(dialog);
		await fillAgentName(dialog, agentName);
		await continueToStep2(dialog);
		await continueToRoleStep(dialog);
		await selectProjectRole(dialog);
		await dialog.getByRole("button", { name: "Create Agent" }).click();

		await expect(dialog).not.toBeVisible();
		const setup = page.getByRole("dialog", {
			name: "Connect your local ACP bridge",
		});
		await expect(setup).toBeVisible();
		await expect(setup.getByText(new RegExp(agentName))).toBeVisible();

		await expect(setup.getByText("Install the Paca CLI")).toBeVisible();
		await expect(setup.getByText("Sign your coding CLI in")).toBeVisible();
		await expect(setup.getByText("paca agent auth claude-code")).toBeVisible();
		await expect(setup.getByText("Connect this computer")).toBeVisible();
		await expect(
			setup.getByText(/paca agent login \S+ --project \S+ --server /),
		).toBeVisible();
		await expect(
			setup.getByText(/paca agent bridge \S+ --server /),
		).toBeVisible();

		// The server has OAuth on, so no token or key was made for the agent.
		await expect(
			setup.getByText("Copy this now — it won't be shown again.", {
				exact: true,
			}),
		).not.toBeVisible();
		await expect(setup.getByText("Not connected")).toBeVisible();

		await setup.getByRole("button", { name: "Done" }).click();
		await expect(setup).not.toBeVisible();
		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
	});

	test("The Local Bridge panel on an ACP agent's detail page offers sign-in, and a token instead", async ({
		page,
		request,
	}) => {
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}BRIDGE_BOT_${RUN_ID}`,
			"acp",
		);

		await signIn(page);
		await page.goto(`${agentsUrl(projectId)}/${agent.id}`);

		await expect(page.getByText("Local Bridge", { exact: true })).toBeVisible();
		await expect(page.getByText("Install the Paca CLI")).toBeVisible();
		await expect(page.getByText(/curl -fsSL .*install-cli\.sh/)).toBeVisible();
		await expect(page.getByText("Connect this computer")).toBeVisible();

		await page
			.getByRole("button", { name: "Use a token and API key instead" })
			.click();
		await expect(
			page.getByText("Install the skill & connect the MCP server"),
		).toBeVisible();
		await expect(page.getByText("Run the local bridge")).toBeVisible();

		await page
			.getByRole("button", { name: "Sign in with OAuth instead" })
			.click();
		await expect(page.getByText("Connect this computer")).toBeVisible();
	});

	test("Generating a bridge token reveals a one-time run command", async ({
		page,
		request,
	}) => {
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}TOKEN_BOT_${RUN_ID}`,
			"acp",
		);

		await signIn(page);
		await page.goto(`${agentsUrl(projectId)}/${agent.id}`);
		await page
			.getByRole("button", { name: "Use a token and API key instead" })
			.click();

		await expect(
			page.getByText("Generate a token to reveal the run command."),
		).toBeVisible();
		await page.getByRole("button", { name: "Generate token" }).click();

		await expect(
			page.getByText("Copy this now — it won't be shown again.", {
				exact: true,
			}),
		).toBeVisible();
		// The token travels in the environment, never as a --token flag.
		await expect(
			page.getByText(/^PACA_ACP_TOKEN=\S+ paca agent bridge --agent-id/),
		).toBeVisible();
		await expect(
			page.getByText(/^\$env:PACA_ACP_TOKEN='[^']+'; paca agent bridge/),
		).toBeVisible();
		await expect(page.getByText(/--token/)).toHaveCount(0);
		await expect(page.getByText("Not connected")).toBeVisible();
	});

	test("Generate token is disabled without agents.write permission", async ({
		page,
		request,
		playwright,
	}) => {
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}LOCKED_BOT_${RUN_ID}`,
			"acp",
		);
		const username = `${PROJECT_PREFIX}READER_${RUN_ID}`;
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username,
			roleName: `${PROJECT_PREFIX}READ_ONLY_${RUN_ID}`,
			permissions: { "agents:read": true },
		});

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(`${agentsUrl(projectId)}/${agent.id}`);
		await page
			.getByRole("button", { name: "Use a token and API key instead" })
			.click();

		await expect(
			page.getByRole("button", { name: "Generate token" }),
		).toBeDisabled();
	});
});

// ===========================================================================
// Rule: A global agent invited into the project
// ===========================================================================

test.describe("A global agent's page inside a project", () => {
	const cleanupAll = async (request: APIRequestContext) => {
		await cleanup(request);
		await cleanupGlobalAgentsByPrefix(request, PROJECT_PREFIX);
	};

	test.beforeEach(async ({ request, context }) => {
		await cleanupAll(request);
		await context.clearCookies();
	});

	test.afterEach(async ({ request }) => {
		await cleanupAll(request);
	});

	test("A project role edits the project's own agent but not a global one", async ({
		page,
		request,
		playwright,
	}) => {
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}GLOBAL_PROJECT_${RUN_ID}`,
		);
		const own = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}OWN_BOT_${RUN_ID}`,
		);
		const global = await createGlobalAgent(
			request,
			`${PROJECT_PREFIX}GLOBAL_BOT_${RUN_ID}`,
		);
		const invited = await request.post(
			`${API_URL}/projects/${projectId}/members`,
			{
				data: {
					agent_id: global.id,
					role_ids: [await projectRoleIdByName(request, projectId, "Viewer")],
				},
			},
		);
		expect(invited.status(), await invited.text()).toBe(201);
		const username = `${PROJECT_PREFIX}WRITER_${RUN_ID}`;
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username,
			roleName: `${PROJECT_PREFIX}WRITE_${RUN_ID}`,
			permissions: { "agents:read": true, "agents:write": true },
		});
		const description = page.getByPlaceholder("What is this agent for?");
		const openServers = () =>
			page.getByRole("tab", { name: "MCP Servers" }).click();
		const addServer = page.getByRole("button", { name: "Add server" });
		const noServers = page.getByText("No MCP servers");

		await signIn(page, username, RESTRICTED_PASSWORD);
		await page.goto(`${agentsUrl(projectId)}/${own.id}`);
		await expect(description).toBeEnabled();
		await openServers();
		await expect(addServer).toBeVisible();

		await page.goto(`${agentsUrl(projectId)}/${global.id}`);
		// Everything is read-only until the permissions load. Export needs the
		// project's agents:read, so it shows that the project's have loaded.
		await expect(page.getByRole("button", { name: "Export" })).toBeVisible();
		await expect(description).toBeDisabled();
		await openServers();
		await expect(noServers).toBeVisible();
		await expect(addServer).toBeHidden();
	});
});

// ===========================================================================
// Rule: The secret values of an agent's MCP servers
// ===========================================================================

test.describe("The secret values of an agent's MCP servers", () => {
	test.beforeEach(async ({ request, context }) => {
		await cleanup(request);
		await context.clearCookies();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("A stdio server gets its environment values in the web and keeps them when it is edited", async ({
		page,
		request,
	}) => {
		const secret = `e2e-secret-${RUN_ID}`;
		const projectId = await createProject(
			request,
			`${PROJECT_PREFIX}MCP_PROJECT_${RUN_ID}`,
		);
		const agent = await createProjectAgent(
			request,
			projectId,
			`${PROJECT_PREFIX}MCP_BOT_${RUN_ID}`,
		);
		const storedServer = async () => {
			const response = await request.get(
				`${API_URL}/projects/${projectId}/agents/${agent.id}/mcp-servers`,
			);
			expect(response.ok()).toBeTruthy();
			const body = await response.text();
			expect(body).not.toContain(secret);
			return JSON.parse(body).data.items[0];
		};

		await signIn(page);
		await page.goto(`${agentsUrl(projectId)}/${agent.id}`);
		await page.getByRole("tab", { name: "MCP Servers" }).click();
		await page.getByRole("button", { name: "Add server" }).click();

		const addDialog = page.getByRole("dialog", { name: "Add MCP Server" });
		await addDialog
			.getByPlaceholder("filesystem", { exact: true })
			.fill("tracker");
		await addDialog.getByPlaceholder("npx").fill("npx");
		await addDialog.getByRole("button", { name: "Add variable" }).click();
		await addDialog.getByLabel("Name", { exact: true }).fill("E2E_TOKEN");
		await addDialog.getByLabel("Value of E2E_TOKEN").fill(secret);
		await addDialog.getByRole("button", { name: "Add server" }).click();
		await expect(addDialog).toBeHidden();
		expect((await storedServer()).env).toEqual({ E2E_TOKEN: "***" });

		const editDialog = page.getByRole("dialog", { name: "Edit MCP Server" });
		const save = editDialog.getByRole("button", { name: "Save changes" });
		await page.getByRole("button", { name: "Edit tracker" }).click();
		await expect(editDialog.getByLabel("Value of E2E_TOKEN")).toHaveValue("");
		await editDialog.getByRole("button", { name: "Add variable" }).click();
		await editDialog.getByLabel("Name", { exact: true }).fill("E2E_REGION");
		await editDialog.getByLabel("Value of E2E_REGION").fill("eu-west");
		await save.click();
		await expect(editDialog).toBeHidden();
		expect((await storedServer()).env).toEqual({
			E2E_TOKEN: "***",
			E2E_REGION: "***",
		});

		// The API refuses a new command only while a value is really stored, so
		// the refusal shows that the edit above kept the token.
		await page.getByRole("button", { name: "Edit tracker" }).click();
		await editDialog.getByLabel("Command").fill("uvx");
		await editDialog.getByLabel("Value of E2E_REGION").fill("eu-west");
		await expect(
			editDialog.getByText("Each one must be entered again or removed."),
		).toBeVisible();
		await save.click();
		await expect(editDialog.getByRole("alert")).toContainText(
			"The server was not saved.",
		);
		expect((await storedServer()).command).toBe("npx");

		await editDialog.getByLabel("Value of E2E_TOKEN").fill(secret);
		await save.click();
		await expect(editDialog).toBeHidden();
		const saved = await storedServer();
		expect(saved.command).toBe("uvx");
		expect(saved.env).toEqual({ E2E_TOKEN: "***", E2E_REGION: "***" });
	});
});

// ===========================================================================
// Rule: Deleting a project agent
// ===========================================================================

test.describe("Deleting a project agent", () => {
	const agentName = `${PROJECT_PREFIX}TO_DELETE_${RUN_ID}`;
	let projectId: string;

	test.beforeEach(async ({ request, context, page }) => {
		await cleanup(request);
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}DELETE_PROJECT_${RUN_ID}`,
		);
		await createProjectAgent(request, projectId, agentName);
		await context.clearCookies();
		await signIn(page);
		await page.goto(agentsUrl(projectId));
		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	test("Deleting an agent asks for confirmation before removing it", async ({
		page,
	}) => {
		await openCardMenu(page, agentName);
		await page.getByRole("menuitem", { name: "Delete" }).click();

		const dialog = page.getByRole("dialog", { name: `Delete ${agentName}?` });
		await expect(dialog).toBeVisible();
		await dialog.getByRole("button", { name: "Delete", exact: true }).click();

		await expect(page.getByText(agentName, { exact: true })).toHaveCount(0);
	});

	test("Cancelling the delete confirmation keeps the agent", async ({
		page,
	}) => {
		await openCardMenu(page, agentName);
		await page.getByRole("menuitem", { name: "Delete" }).click();

		const dialog = page.getByRole("dialog", { name: `Delete ${agentName}?` });
		await expect(dialog).toBeVisible();
		await dialog.getByRole("button", { name: "Cancel" }).click();

		await expect(dialog).not.toBeVisible();
		await expect(page.getByText(agentName, { exact: true })).toBeVisible();
	});
});

// ===========================================================================
// Rule: Per-agent trigger switches
// ===========================================================================

const TRIGGER_LABELS = [
	"Task assignment",
	"Comment mention",
	"Write with AI",
	"Automation message",
	"Chat message",
];

test.describe("Per-agent trigger switches", () => {
	const agentName = `${PROJECT_PREFIX}TRIGGER_BOT_${RUN_ID}`;
	let projectId: string;
	let agentId: string;

	test.beforeEach(async ({ request, context, page }) => {
		await cleanup(request);
		projectId = await createProject(
			request,
			`${PROJECT_PREFIX}TRIGGERS_PROJECT_${RUN_ID}`,
		);
		agentId = (await createProjectAgent(request, projectId, agentName)).id;
		await context.clearCookies();
		await signIn(page);
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	const agentSettings = async (request: APIRequestContext) => {
		const response = await request.get(
			`${API_URL}/projects/${projectId}/agents/${agentId}`,
		);
		expect(response.ok()).toBeTruthy();
		return (await response.json()).data as Record<string, boolean>;
	};

	test("A new agent starts with every trigger type enabled", async ({
		page,
		request,
	}) => {
		await page.goto(`${agentsUrl(projectId)}/${agentId}`);

		for (const label of TRIGGER_LABELS) {
			await expect(page.getByRole("switch", { name: label })).toBeChecked();
		}
		const settings = await agentSettings(request);
		for (const field of [
			"trigger_task_assigned",
			"trigger_comment_mention",
			"trigger_description_write",
			"trigger_automation_message",
			"trigger_chat_message",
		]) {
			expect(settings[field]).toBe(true);
		}
	});

	test("Switching a trigger off is saved", async ({ page, request }) => {
		await page.goto(`${agentsUrl(projectId)}/${agentId}`);

		await page.getByRole("switch", { name: "Chat message" }).click();
		await page.getByRole("button", { name: "Save changes" }).click();

		await expect(
			page.getByRole("switch", { name: "Chat message" }),
		).not.toBeChecked();
		await expect
			.poll(async () => (await agentSettings(request)).trigger_chat_message)
			.toBe(false);
	});

	test("A switched-off chat trigger starts no conversation", async ({
		request,
	}) => {
		const patch = await request.patch(
			`${API_URL}/projects/${projectId}/agents/${agentId}`,
			{ data: { trigger_chat_message: false } },
		);
		expect(patch.ok()).toBeTruthy();

		const start = await request.post(
			`${API_URL}/projects/${projectId}/agents/${agentId}/chat-sessions`,
			{ data: { message: "hello" } },
		);
		expect(start.ok()).toBeTruthy();
		// The trigger no-ops: no session, no conversation, and no error.
		expect((await start.json()).data.conversation).toBeNull();

		const sessions = await request.get(
			`${API_URL}/projects/${projectId}/agents/${agentId}/chat-sessions`,
		);
		expect(sessions.ok()).toBeTruthy();
		const body = (await sessions.json()).data;
		expect(body.items ?? body).toHaveLength(0);
	});
});
