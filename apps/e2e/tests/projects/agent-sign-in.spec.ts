// spec: features/projects/agent-sign-in.feature
// seed: tests/seed.spec.ts
//
// What `paca agent login` and `paca agent bridge` do, through the gateway: a
// client registers, asks for the `agent` scope, the user approves on the web
// consent page, and the agent's token buys a ticket that opens the bridge
// WebSocket. The redirect is a loopback address nothing listens on, so the spec
// intercepts that navigation to read the code. OAuth is on in the e2e stack.

import { createHash, randomBytes } from "node:crypto";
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
	createProjectAgent,
	createUserWithProjectPermissions,
	newRunId,
	RESTRICTED_PASSWORD,
	signIn,
} from "../helpers/e2e-api";
import { FakeBridge } from "../helpers/fake-bridge";

const PREFIX = "E2E_AGENTSIGNIN_";
const REDIRECT_ORIGIN = "http://127.0.0.1:53683";
const REDIRECT_URI = `${REDIRECT_ORIGIN}/callback`;
const SCOPE = "agent offline_access";

interface Agent {
	projectId: string;
	id: string;
	name: string;
}

interface SignInRequest {
	clientId: string;
	clientName: string;
	verifier: string;
	query: URLSearchParams;
}

const b64url = (b: Buffer) => b.toString("base64url");

async function newAgent(
	request: APIRequestContext,
	what: string,
): Promise<Agent> {
	await authRequest(request);
	const run = newRunId();
	const projectId = await createProject(request, `${PREFIX}${what}_${run}`);
	const name = `${PREFIX}${what}_BOT_${run}`;
	const agent = await createProjectAgent(request, projectId, name, "acp");
	return { projectId, id: agent.id, name };
}

/** Registers a client as the CLI does and builds its authorization request. */
async function signInRequest(
	request: APIRequestContext,
	agent: Agent,
): Promise<SignInRequest> {
	const clientName = `${PREFIX}CLI_${newRunId()}`;
	const res = await request.post(`${BASE_URL}/oauth/register`, {
		data: {
			client_name: clientName,
			redirect_uris: [REDIRECT_URI],
			grant_types: ["authorization_code", "refresh_token"],
			token_endpoint_auth_method: "none",
			scope: SCOPE,
		},
	});
	expect(res.status(), await res.text()).toBe(201);
	const clientId = (await res.json()).client_id as string;
	const verifier = b64url(randomBytes(32));
	const query = new URLSearchParams({
		response_type: "code",
		client_id: clientId,
		redirect_uri: REDIRECT_URI,
		scope: SCOPE,
		state: "e2e-agent-state",
		code_challenge: b64url(createHash("sha256").update(verifier).digest()),
		code_challenge_method: "S256",
		resource: `${BASE_URL}/mcp`,
		agent_id: agent.id,
		project_id: agent.projectId,
	});
	return { clientId, clientName, verifier, query };
}

async function openConsent(page: Page, signInReq: SignInRequest) {
	await page.route(`${REDIRECT_ORIGIN}/**`, (route) =>
		route.fulfill({ status: 200, body: "callback" }),
	);
	await page.goto(`${BASE_URL}/oauth/authorize?${signInReq.query}`);
}

/** Approves in the signed-in browser and returns the agent's access token. */
async function approve(
	page: Page,
	request: APIRequestContext,
	agent: Agent,
): Promise<{ accessToken: string; clientName: string }> {
	const signInReq = await signInRequest(request, agent);
	await openConsent(page, signInReq);
	await expect(
		page.getByRole("heading", {
			name: `Let ${signInReq.clientName} run ${agent.name}?`,
		}),
	).toBeVisible();
	await page.getByRole("button", { name: "Approve", exact: true }).click();
	await page.waitForURL(`${REDIRECT_ORIGIN}/**`);
	const code = new URL(page.url()).searchParams.get("code");
	expect(code, page.url()).toBeTruthy();

	const res = await request.post(`${BASE_URL}/oauth/token`, {
		form: {
			grant_type: "authorization_code",
			code: code ?? "",
			redirect_uri: REDIRECT_URI,
			client_id: signInReq.clientId,
			code_verifier: signInReq.verifier,
			resource: `${BASE_URL}/mcp`,
		},
	});
	expect(res.status(), await res.text()).toBe(200);
	const tokens = await res.json();
	expect(tokens.scope).toBe(SCOPE);
	return {
		accessToken: tokens.access_token as string,
		clientName: signInReq.clientName,
	};
}

const bearer = (token: string) => ({
	headers: { Authorization: `Bearer ${token}` },
});

async function bridgeConnected(
	request: APIRequestContext,
	agent: Agent,
): Promise<boolean> {
	const res = await request.get(
		`${API_URL}/projects/${agent.projectId}/agents/${agent.id}/acp-bridge-status`,
	);
	expect(res.ok(), await res.text()).toBeTruthy();
	return (await res.json()).connected as boolean;
}

test.describe("Signing a computer in as an agent", () => {
	test.afterAll(async ({ request }) => {
		await authRequest(request);
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
	});

	test("the sign-in acts as the agent, connects its bridge, and can be disconnected", async ({
		page,
		request,
		playwright,
	}) => {
		const agent = await newAgent(request, "CONNECT");
		await signIn(page);
		const { accessToken, clientName } = await approve(page, request, agent);

		// A context without the admin's cookies: only the token speaks.
		const bot = await playwright.request.newContext();
		let bridge: FakeBridge | undefined;
		try {
			const me = await bot.get(`${API_URL}/agents/me`, bearer(accessToken));
			expect(me.status(), await me.text()).toBe(200);
			expect((await me.json()).data).toMatchObject({
				id: agent.id,
				name: agent.name,
				project_id: agent.projectId,
			});
			const account = await bot.get(
				`${API_URL}/users/me/oauth-connectors`,
				bearer(accessToken),
			);
			expect(account.status(), "an agent is not a person").toBe(403);

			const res = await bot.post(
				`${API_URL}/agents/me/bridge-ticket`,
				bearer(accessToken),
			);
			expect(res.status(), await res.text()).toBe(200);
			const { ticket } = (await res.json()).data;
			bridge = await FakeBridge.connect(agent.id, { ticket });
			await expect.poll(() => bridgeConnected(request, agent)).toBe(true);
			// The ticket is spent: it opens no second connection.
			await expect(FakeBridge.connect(agent.id, { ticket })).rejects.toThrow(
				/closed.*4401/,
			);

			// The admin has one session per sign-in of the whole run: thousands
			// of rows that stall the page. This test is not about them.
			await page.route("**/api/v1/users/me/sessions", (route) =>
				route.fulfill({ json: { success: true, data: [] } }),
			);
			await page.goto(`${BASE_URL}/account/security`);
			await expect(page.getByText(`as agent ${agent.name}`)).toBeVisible();
			await page
				.getByRole("button", { name: `Disconnect ${clientName}` })
				.click();
			await page
				.getByRole("dialog")
				.getByRole("button", { name: "Disconnect", exact: true })
				.click();
			await expect(page.getByText(`as agent ${agent.name}`)).not.toBeVisible();

			const after = await bot.get(`${API_URL}/agents/me`, bearer(accessToken));
			expect(after.status()).toBe(401);
			await expect.poll(() => bridgeConnected(request, agent)).toBe(false);
		} finally {
			bridge?.close();
			await bot.dispose();
		}
	});

	test("generating a bridge token ends the agent's sign-ins", async ({
		page,
		request,
		playwright,
	}) => {
		const agent = await newAgent(request, "ROTATE");
		await signIn(page);
		const { accessToken } = await approve(page, request, agent);
		const bot = await playwright.request.newContext();
		try {
			const before = await bot.get(`${API_URL}/agents/me`, bearer(accessToken));
			expect(before.status()).toBe(200);

			const token = await request.post(
				`${API_URL}/projects/${agent.projectId}/agents/${agent.id}/acp-bridge-token`,
			);
			expect(token.ok(), await token.text()).toBeTruthy();

			const after = await bot.get(`${API_URL}/agents/me`, bearer(accessToken));
			expect(after.status()).toBe(401);
		} finally {
			await bot.dispose();
		}
	});

	test("someone who cannot manage the agent can only turn the sign-in down", async ({
		page,
		request,
		playwright,
	}) => {
		const agent = await newAgent(request, "DENIED");
		const username = `${PREFIX}READER_${newRunId()}`;
		await createUserWithProjectPermissions(request, playwright, {
			projectId: agent.projectId,
			username,
			roleName: `${PREFIX}READ_ONLY_${newRunId()}`,
			permissions: { "agents:read": true },
		});
		const signInReq = await signInRequest(request, agent);
		await signIn(page, username, RESTRICTED_PASSWORD);

		// Neither consent route approves it for them.
		const query = `?${signInReq.query}`;
		for (const path of [
			`/projects/${agent.projectId}/agents/${agent.id}/oauth-consent`,
			"/oauth/consent",
		]) {
			const res = await page.request.post(`${API_URL}${path}`, {
				data: { query, approve: true },
			});
			expect(res.ok(), path).toBeFalsy();
		}

		await openConsent(page, signInReq);
		await expect(page.getByRole("alert")).toContainText(
			"You don't have permission to sign in as this agent",
		);
		await expect(
			page.getByRole("button", { name: "Approve", exact: true }),
		).not.toBeVisible();
		await page.getByRole("button", { name: "Deny", exact: true }).click();
		await page.waitForURL(`${REDIRECT_ORIGIN}/**`);
		expect(new URL(page.url()).searchParams.get("error")).toBe("access_denied");
	});
});
