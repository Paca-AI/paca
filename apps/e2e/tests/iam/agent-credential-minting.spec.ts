// spec: features/iam/agent-credential-minting.feature
// seed: tests/seed.spec.ts
//
// Minting a key or bridge token for an agent is bounded by role assignment:
// agents:write alone (which ADMIN holds on every global agent) must not let a
// caller act as a global agent that holds a role the caller cannot assign.
// Regression for GHSA-h3wf-x2v5-x7xf.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	bindGlobalAgentRole,
	cleanupGlobalAgentsByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createGlobalAgent,
	createProjectAgent,
	createUserWithPassword,
	globalRoleIdByName,
	newRunId,
	projectRoleIdByName,
	RESTRICTED_PASSWORD,
} from "../helpers/e2e-api";
import {
	asAgent,
	asUser,
	createAgentKey,
	dataOf,
	errorCode,
} from "../helpers/iam";

const PREFIX = "E2E_AGMINT_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await authRequest(request);
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalAgentsByPrefix(request, PREFIX);
}

/** A global ACP agent holding SUPER_ADMIN, with a working key. */
async function superAdminAgent(request: APIRequestContext, label: string) {
	const agent = await createGlobalAgent(request, name(label), "acp");
	await bindGlobalAgentRole(request, agent.id, "SUPER_ADMIN");
	const key = await createAgentKey(request, agent.id);
	return { ...agent, key };
}

/** A user holding only the built-in ADMIN role. */
async function adminUser(
	request: APIRequestContext,
	playwright: Parameters<typeof asUser>[0],
	label: string,
) {
	const username = name(label);
	const userId = await createUserWithPassword(request, playwright, {
		username,
		fullName: username,
		roles: ["ADMIN"],
	});
	return { username, userId };
}

test.describe("Minting an agent credential", () => {
	test.beforeEach(async ({ request, context }) => {
		await authRequest(request);
		await cleanup(request);
		await context.clearCookies();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	const ROUTES = [
		{ route: "admin mcp-agent-key", path: "mcp-agent-key", project: false },
		{
			route: "admin acp-bridge-token",
			path: "acp-bridge-token",
			project: false,
		},
		{ route: "project mcp-agent-key", path: "mcp-agent-key", project: true },
		{
			route: "project acp-bridge-token",
			path: "acp-bridge-token",
			project: true,
		},
	];

	for (const { route, path, project } of ROUTES) {
		test(`ADMIN cannot mint a credential for a SUPER_ADMIN agent (${route})`, async ({
			request,
			playwright,
		}) => {
			const agent = await superAdminAgent(request, "VICTIM");
			const admin = await adminUser(request, playwright, "ADMIN");

			await asUser(playwright, admin.username, async (api) => {
				let url = `${API_URL}/admin/agents/${agent.id}/${path}`;
				if (project) {
					// ADMIN owns the project it creates and can invite any global agent.
					const created = await api.post(`${API_URL}/projects`, {
						data: { name: name("PROJECT") },
					});
					expect(created.status(), await created.text()).toBe(201);
					const projectId = (await dataOf<{ id: string }>(created)).id;
					const viewer = await projectRoleIdByName(api, projectId, "Viewer");
					const invited = await api.post(
						`${API_URL}/projects/${projectId}/members`,
						{ data: { agent_id: agent.id, role_ids: [viewer] } },
					);
					expect(invited.status(), await invited.text()).toBe(201);
					url = `${API_URL}/projects/${projectId}/agents/${agent.id}/${path}`;
				}
				const minted = await api.post(url);
				expect(minted.status(), await minted.text()).toBe(403);
				expect(await minted.text()).not.toContain('"token"');
			});

			// The refused mint did not rotate the agent's key.
			await asAgent(playwright, agent.key, async (api) => {
				const me = await api.get(`${API_URL}/admin/users?page_size=1`);
				expect(me.status()).toBe(200);
			});
		});
	}

	test("ADMIN cannot reach SUPER_ADMIN through an invited agent", async ({
		request,
		playwright,
	}) => {
		const agent = await superAdminAgent(request, "ESCALATE");
		const admin = await adminUser(request, playwright, "ATTACKER");
		const superAdminId = await globalRoleIdByName(request, "SUPER_ADMIN");
		const adminId = await globalRoleIdByName(request, "ADMIN");

		await asUser(playwright, admin.username, async (api) => {
			const created = await api.post(`${API_URL}/projects`, {
				data: { name: name("ESC_PROJECT") },
			});
			const projectId = (await dataOf<{ id: string }>(created)).id;
			const viewer = await projectRoleIdByName(api, projectId, "Viewer");
			await api.post(`${API_URL}/projects/${projectId}/members`, {
				data: { agent_id: agent.id, role_ids: [viewer] },
			});
			const minted = await api.post(
				`${API_URL}/projects/${projectId}/agents/${agent.id}/mcp-agent-key`,
			);
			expect(minted.status()).toBe(403);
			expect(await errorCode(minted)).toBe("FORBIDDEN");

			// The direct grant stays refused too, and the roles are unchanged.
			const grant = await api.put(
				`${API_URL}/admin/users/${admin.userId}/roles`,
				{ data: { role_ids: [superAdminId, adminId] } },
			);
			expect(grant.status()).toBe(403);
			// Still no users:write: the escalation never happened.
			const create = await api.post(`${API_URL}/admin/users`, {
				data: {
					username: name("NOPE"),
					full_name: "nope",
					password: RESTRICTED_PASSWORD,
				},
			});
			expect(create.status()).toBe(403);
		});
	});

	test("An API key cannot mint agent credentials", async ({
		request,
		playwright,
	}) => {
		const agent = await superAdminAgent(request, "KEYONLY");
		// The agent itself holds SUPER_ADMIN, so only the session requirement stops it.
		await asAgent(playwright, agent.key, async (api) => {
			for (const path of ["mcp-agent-key", "acp-bridge-token"]) {
				const minted = await api.post(
					`${API_URL}/admin/agents/${agent.id}/${path}`,
				);
				expect(minted.ok(), `${path}: ${await minted.text()}`).toBe(false);
			}
		});
	});

	test("SUPER_ADMIN can still mint, and ADMIN can mint for a project agent it created", async ({
		request,
		playwright,
	}) => {
		const agent = await superAdminAgent(request, "OK");
		const minted = await request.post(
			`${API_URL}/admin/agents/${agent.id}/mcp-agent-key`,
		);
		expect(minted.status(), await minted.text()).toBe(200);
		expect((await dataOf<{ token: string }>(minted)).token).toBeTruthy();

		const admin = await adminUser(request, playwright, "PROJADMIN");
		await asUser(playwright, admin.username, async (api) => {
			const created = await api.post(`${API_URL}/projects`, {
				data: { name: name("OWN_PROJECT") },
			});
			const projectId = (await dataOf<{ id: string }>(created)).id;
			const own = await createProjectAgent(
				api,
				projectId,
				name("OWN_AGENT"),
				"acp",
			);
			const key = await api.post(
				`${API_URL}/projects/${projectId}/agents/${own.id}/mcp-agent-key`,
			);
			expect(key.status(), await key.text()).toBe(200);
			expect((await dataOf<{ token: string }>(key)).token).toBeTruthy();
		});
	});
});
