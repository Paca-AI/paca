// spec: features/iam/project-agent-credential-minting.feature
// seed: tests/seed.spec.ts
//
// Minting a key or bridge token for a project agent is bounded by project role
// assignment: agents:write alone (which the built-in Editor role holds) must not
// let a member act as an agent holding a role they cannot assign.
// Regression for GHSA-ff88-f94w-7fqc.

import { type APIRequestContext, expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	cleanupGlobalAgentsByPrefix,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	handleFor,
	newRunId,
	projectRoleIdByName,
} from "../helpers/e2e-api";
import { asAgent, asUser, createMember, dataOf } from "../helpers/iam";

const PREFIX = "E2E_PAGMINT_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

async function cleanup(request: APIRequestContext) {
	await authRequest(request);
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
	await cleanupGlobalAgentsByPrefix(request, PREFIX);
}

/** A project ACP agent holding `roleId`, with a working key. */
async function projectAgent(
	request: APIRequestContext,
	projectId: string,
	label: string,
	roleId: string,
) {
	// Handles are unique across the instance and outlive the project, so each
	// agent gets its own.
	const agentName = name(`${label}_${Math.random().toString(36).slice(2, 8)}`);
	const created = await request.post(
		`${API_URL}/projects/${projectId}/agents`,
		{
			data: {
				name: agentName,
				handle: handleFor(agentName),
				agent_type: "acp",
				acp_provider: "claude-code",
				role_ids: [roleId],
			},
		},
	);
	expect(created.status(), await created.text()).toBe(201);
	const id = (await dataOf<{ id: string }>(created)).id;
	const minted = await request.post(
		`${API_URL}/projects/${projectId}/agents/${id}/mcp-agent-key`,
	);
	expect(minted.status(), await minted.text()).toBe(200);
	return { id, key: (await dataOf<{ token: string }>(minted)).token };
}

test.describe("Minting a project agent credential", () => {
	test.beforeEach(async ({ request, context }) => {
		await authRequest(request);
		await cleanup(request);
		await context.clearCookies();
	});

	test.afterEach(async ({ request }) => {
		await cleanup(request);
	});

	for (const path of ["mcp-agent-key", "acp-bridge-token"]) {
		test(`A project Editor cannot mint a credential for an Admin agent (${path})`, async ({
			request,
			playwright,
		}) => {
			const projectId = await createProject(request, name("PROJECT"));
			const editorRole = await projectRoleIdByName(
				request,
				projectId,
				"Editor",
			);
			const adminRole = await projectRoleIdByName(request, projectId, "Admin");
			const editor = await createMember(
				request,
				playwright,
				projectId,
				name("EDITOR"),
				[editorRole],
			);
			const agent = await projectAgent(
				request,
				projectId,
				"ADMINBOT",
				adminRole,
			);

			await asUser(playwright, editor.username, async (api) => {
				const minted = await api.post(
					`${API_URL}/projects/${projectId}/agents/${agent.id}/${path}`,
				);
				expect(minted.status(), await minted.text()).toBe(403);
				expect(await minted.text()).not.toContain('"token"');
			});

			// The refused mint did not rotate the agent's key.
			await asAgent(playwright, agent.key, async (api) => {
				const res = await api.get(`${API_URL}/projects/${projectId}/members`);
				expect(res.status()).toBe(200);
			});
		});
	}

	test("The Editor still cannot hand out Admin through the agent", async ({
		request,
		playwright,
	}) => {
		const projectId = await createProject(request, name("ESC_PROJECT"));
		const editorRole = await projectRoleIdByName(request, projectId, "Editor");
		const adminRole = await projectRoleIdByName(request, projectId, "Admin");
		const editor = await createMember(
			request,
			playwright,
			projectId,
			name("ESC_EDITOR"),
			[editorRole],
		);
		const bob = await createMember(
			request,
			playwright,
			projectId,
			name("BOB"),
			[editorRole],
		);
		const agent = await projectAgent(request, projectId, "ESCBOT", adminRole);

		await asUser(playwright, editor.username, async (api) => {
			// The limit the attack tried to get around.
			const direct = await api.put(
				`${API_URL}/projects/${projectId}/members/${bob.memberId}/roles`,
				{ data: { role_ids: [adminRole] } },
			);
			expect(direct.status()).toBe(403);
			const minted = await api.post(
				`${API_URL}/projects/${projectId}/agents/${agent.id}/mcp-agent-key`,
			);
			expect(minted.status()).toBe(403);
		});
		// The agent's own key (the only one that exists) was never replaced.
		await asAgent(playwright, agent.key, async (api) => {
			const res = await api.put(
				`${API_URL}/projects/${projectId}/members/${bob.memberId}/roles`,
				{ data: { role_ids: [adminRole] } },
			);
			expect(res.ok(), await res.text()).toBe(true);
		});
	});

	test("An agent API key cannot mint credentials", async ({
		request,
		playwright,
	}) => {
		const projectId = await createProject(request, name("KEY_PROJECT"));
		const adminRole = await projectRoleIdByName(request, projectId, "Admin");
		const agent = await projectAgent(request, projectId, "KEYBOT", adminRole);
		// The agent holds Admin, so only the session requirement stops it.
		await asAgent(playwright, agent.key, async (api) => {
			for (const path of ["mcp-agent-key", "acp-bridge-token"]) {
				const minted = await api.post(
					`${API_URL}/projects/${projectId}/agents/${agent.id}/${path}`,
				);
				expect(minted.ok(), `${path}: ${await minted.text()}`).toBe(false);
			}
		});
	});

	test("A project Admin can still mint for an agent in its project", async ({
		request,
		playwright,
	}) => {
		const projectId = await createProject(request, name("OK_PROJECT"));
		const adminRole = await projectRoleIdByName(request, projectId, "Admin");
		const admin = await createMember(
			request,
			playwright,
			projectId,
			name("PADMIN"),
			[adminRole],
		);
		const agent = await projectAgent(request, projectId, "OKBOT", adminRole);
		await asUser(playwright, admin.username, async (api) => {
			const minted = await api.post(
				`${API_URL}/projects/${projectId}/agents/${agent.id}/mcp-agent-key`,
			);
			expect(minted.status(), await minted.text()).toBe(200);
			expect((await dataOf<{ token: string }>(minted)).token).toBeTruthy();
		});
	});
});
