// spec: features/mcp/remote-mcp.feature
// seed: tests/seed.spec.ts
//
// Remote MCP (#906) through the gateway.
//
// The e2e stack runs the mcp-http service and the gateway routes /mcp to it
// (deploy/docker-compose.e2e.yml). The specs speak the Streamable HTTP
// protocol with plain requests, as Claude's connector does, and sign in with
// user API keys. The OAuth sign-in has its own spec, remote-mcp-oauth.spec.ts.

import {
	type APIRequestContext,
	type APIResponse,
	expect,
	test,
} from "@playwright/test";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	createUserWithPassword,
	newRunId,
	RESTRICTED_PASSWORD,
} from "../helpers/e2e-api";
import { createTaskWith, doneStatusId } from "../helpers/initiatives";

const PREFIX = "E2E_RMCP_";
const MCP_URL = `${BASE_URL}/mcp`;
// PACA_MCP_MAX_SESSIONS_PER_KEY in deploy/docker-compose.e2e.yml.
const MAX_SESSIONS_PER_KEY = 3;

const ACCEPT = "application/json, text/event-stream";

interface RpcMessage {
	result?: {
		tools?: Array<{ name: string }>;
		content?: Array<{ type: string; text: string }>;
		isError?: boolean;
	};
	error?: { message: string };
}

const initializeBody = {
	jsonrpc: "2.0",
	id: 1,
	method: "initialize",
	params: {
		protocolVersion: "2025-03-26",
		capabilities: {},
		clientInfo: { name: "e2e-remote-mcp", version: "0.0.0" },
	},
};

/** The JSON-RPC message in a reply, which is JSON or a one-event SSE stream. */
async function rpc(res: APIResponse): Promise<RpcMessage> {
	const text = await res.text();
	const data = text
		.split("\n")
		.find((line) => line.startsWith("data:"))
		?.slice(5);
	return JSON.parse(data ?? text) as RpcMessage;
}

function headers(key?: string, session?: string): Record<string, string> {
	return {
		Accept: ACCEPT,
		"Content-Type": "application/json",
		...(key ? { Authorization: `Bearer ${key}` } : {}),
		...(session ? { "Mcp-Session-Id": session } : {}),
	};
}

/** Initializes with `key`; returns the response and the new session id. */
async function initialize(
	request: APIRequestContext,
	key?: string,
): Promise<{ res: APIResponse; session: string }> {
	const res = await request.post(MCP_URL, {
		headers: headers(key),
		data: initializeBody,
	});
	return { res, session: res.headers()["mcp-session-id"] ?? "" };
}

async function openSession(
	request: APIRequestContext,
	key: string,
): Promise<string> {
	const { res, session } = await initialize(request, key);
	expect(res.status(), await res.text()).toBe(200);
	expect(session).not.toBe("");
	// The protocol's handshake: the server expects this before other calls.
	const ready = await request.post(MCP_URL, {
		headers: headers(key, session),
		data: { jsonrpc: "2.0", method: "notifications/initialized" },
	});
	expect(ready.status()).toBe(202);
	return session;
}

async function call(
	request: APIRequestContext,
	key: string,
	session: string,
	method: string,
	params: unknown = {},
): Promise<RpcMessage> {
	const res = await request.post(MCP_URL, {
		headers: headers(key, session),
		data: { jsonrpc: "2.0", id: 2, method, params },
	});
	expect(res.status(), await res.text()).toBe(200);
	return rpc(res);
}

async function closeSession(
	request: APIRequestContext,
	key: string,
	session: string,
) {
	await request.delete(MCP_URL, { headers: headers(key, session) });
}

/** Creates a key for whoever `request` is signed in as. */
async function createKey(
	request: APIRequestContext,
	name: string,
): Promise<{ id: string; key: string }> {
	const res = await request.post(`${API_URL}/users/me/api-keys`, {
		data: { name },
	});
	expect(res.ok()).toBeTruthy();
	return (await res.json()).data as { id: string; key: string };
}

test.describe("Remote MCP", () => {
	test.beforeEach(async ({ request }) => {
		await cleanupProjectsByPrefix(request, PREFIX);
		await cleanupUsersByPrefix(request, PREFIX);
	});

	test("the endpoint answers its health check through the gateway", async ({
		request,
	}) => {
		const res = await request.get(`${MCP_URL}/healthz`);
		expect(res.status()).toBe(200);
		expect(await res.json()).toEqual({ status: "ok" });
	});

	test("a request with no key, an unknown key or a revoked key gets a 401 challenge", async ({
		request,
		playwright,
	}) => {
		const anon = await playwright.request.newContext();
		try {
			await authRequest(request);
			const revoked = await createKey(request, `${PREFIX}revoked`);
			await request.delete(`${API_URL}/users/me/api-keys/${revoked.id}`);

			for (const key of [undefined, "paca_not-a-real-key", revoked.key]) {
				const { res } = await initialize(anon, key);
				expect(res.status(), `key ${key}`).toBe(401);
				const challenge = res.headers()["www-authenticate"] ?? "";
				expect(challenge).toContain('Bearer realm="paca"');
				// How an OAuth-capable client finds the authorization server.
				expect(challenge).toContain(
					`resource_metadata="${BASE_URL}/.well-known/oauth-protected-resource/mcp"`,
				);
			}
		} finally {
			await anon.dispose();
		}
	});

	test("a key opens a session; tools are listed without the ones that touch the server's disk", async ({
		request,
		playwright,
	}) => {
		const client = await playwright.request.newContext();
		await authRequest(request);
		const key = await createKey(request, `${PREFIX}tools`);
		try {
			const session = await openSession(client, key.key);
			const listed = await call(client, key.key, session, "tools/list");
			const names = (listed.result?.tools ?? []).map((t) => t.name);
			expect(names).toContain("list_projects");
			for (const local of [
				"pull_docs",
				"push_docs",
				"upload_doc_file",
				"upload_task_attachment",
				"clone_repository",
				"git_commit",
				"git_push",
			]) {
				expect(names, local).not.toContain(local);
			}

			// Refused by name as well, not only hidden.
			const refused = await call(client, key.key, session, "tools/call", {
				name: "pull_docs",
				arguments: {},
			});
			expect(refused.result?.isError).toBe(true);
			expect(refused.result?.content?.[0]?.text).toContain(
				"not available over a remote connection",
			);
			await closeSession(client, key.key, session);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await client.dispose();
		}
	});

	// GHSA-q6g7-6rw4-r4ff MED-09: an id is written by a model, which can be
	// steered by what it has read. It must not move the request to another route.
	test("an id in a tool's arguments cannot reach another API route", async ({
		request,
		playwright,
	}) => {
		const client = await playwright.request.newContext();
		await authRequest(request);
		const projectName = `${PREFIX}path_${newRunId()}`;
		const projectId = await createProject(request, projectName);
		const key = await createKey(request, `${PREFIX}paths`);
		try {
			const session = await openSession(client, key.key);
			const getProject = async (id: string) => {
				const reply = await call(client, key.key, session, "tools/call", {
					name: "get_project",
					arguments: { projectId: id },
				});
				// A refused call comes back as a JSON-RPC error for some tools
				// and as an isError result for others.
				return {
					isError: Boolean(reply.error ?? reply.result?.isError),
					text: reply.error?.message ?? reply.result?.content?.[0]?.text ?? "",
				};
			};

			expect((await getProject(projectId)).text).toContain(projectName);

			// Each of these, put into the path as is, reads the project above
			// through a route the tool was not written for.
			for (const id of [
				`${projectId}/../${projectId}`,
				`../projects/${projectId}`,
				`${projectId}?x=1`,
				`${projectId}#x`,
			]) {
				const reply = await getProject(id);
				expect(reply.isError, `${id}: ${reply.text}`).toBe(true);
				expect(reply.text, id).not.toContain(projectName);
			}

			const dots = await getProject("..");
			expect(dots.isError).toBe(true);
			expect(dots.text).toContain("Invalid id in request");
			await closeSession(client, key.key, session);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await client.dispose();
		}
	});

	test("list_tasks resumes a filtered page when the caller drops cursor padding", async ({
		request,
		playwright,
	}) => {
		await authRequest(request);
		const projectId = await createProject(
			request,
			`${PREFIX}tasks_${newRunId()}`,
		);
		const statusId = await doneStatusId(request, projectId);
		await createTaskWith(request, projectId, {
			title: "Finished A",
			status_id: statusId,
		});
		await createTaskWith(request, projectId, { title: "Still open" });
		await createTaskWith(request, projectId, {
			title: "Finished B",
			status_id: statusId,
		});

		const client = await playwright.request.newContext();
		const key = await createKey(request, `${PREFIX}tasks`);
		try {
			const session = await openSession(client, key.key);
			const list = async (cursor?: string) => {
				const reply = await call(client, key.key, session, "tools/call", {
					name: "list_tasks",
					arguments: { projectId, statusId, pageSize: 1, cursor },
				});
				expect(reply.error).toBeUndefined();
				const text = reply.result?.content?.[0]?.text ?? "";
				expect(reply.result?.isError, text).toBeFalsy();
				return text;
			};

			const first = await list();
			const cursor = first.match(/^next_cursor: (\S+)$/m)?.[1] ?? "";
			expect(cursor).not.toBe("");
			// Timestamp precision can make the token need no padding. In that
			// case a trailing JSON space preserves the key but forces padding.
			const unpadded = cursor.endsWith("=")
				? cursor.replace(/=+$/, "")
				: Buffer.from(`${Buffer.from(cursor, "base64url")} `).toString(
						"base64url",
					);
			const second = await list(unpadded);
			expect(second).not.toContain("next_cursor");
			expect(first + second).toContain("Finished A");
			expect(first + second).toContain("Finished B");
			expect(first + second).not.toContain("Still open");
			await closeSession(client, key.key, session);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await request.delete(`${API_URL}/projects/${projectId}`);
			await client.dispose();
		}
	});

	test("tool calls run as the key's owner and a session id alone is no credential", async ({
		request,
		playwright,
	}) => {
		const run = newRunId();
		const projectName = `${PREFIX}proj_${run}`;
		const username = `${PREFIX}user_${run}`;
		const client = await playwright.request.newContext();
		const other = await playwright.request.newContext();
		await authRequest(request);
		const projectId = await createProject(request, projectName);
		await createUserWithPassword(request, playwright, {
			username,
			fullName: username,
			roles: ["USER"],
		});
		const adminKey = await createKey(request, `${PREFIX}admin_${run}`);
		try {
			const login = await other.post(`${API_URL}/auth/login`, {
				data: {
					username,
					password: RESTRICTED_PASSWORD,
					rememberMe: false,
				},
			});
			expect(login.ok()).toBeTruthy();
			const userKey = await createKey(other, `${PREFIX}user_${run}`);

			const adminSession = await openSession(client, adminKey.key);
			const userSession = await openSession(client, userKey.key);
			const args = { name: "list_projects", arguments: { pageSize: 100 } };

			const asAdmin = await call(
				client,
				adminKey.key,
				adminSession,
				"tools/call",
				args,
			);
			expect(asAdmin.result?.content?.[0]?.text).toContain(projectName);

			// The second user is no member of the project: the API hides it.
			const asUser = await call(
				client,
				userKey.key,
				userSession,
				"tools/call",
				args,
			);
			// The call itself worked (an error text would pass the check below).
			expect(asUser.result?.isError).toBeFalsy();
			expect(asUser.result?.content?.[0]?.text).toContain("Projects:");
			expect(asUser.result?.content?.[0]?.text).not.toContain(projectName);

			// The admin's session id with the other user's key: no such session.
			const stolen = await client.post(MCP_URL, {
				headers: headers(userKey.key, adminSession),
				data: { jsonrpc: "2.0", id: 3, method: "tools/list" },
			});
			expect(stolen.status()).toBe(404);

			await closeSession(client, adminKey.key, adminSession);
			await closeSession(client, userKey.key, userSession);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${adminKey.id}`);
			await request.delete(`${API_URL}/projects/${projectId}`);
			await client.dispose();
			await other.dispose();
		}
	});

	test("a partial graph update skips activation but keeps successful edits", async ({
		request,
		playwright,
	}) => {
		await authRequest(request);
		const run = newRunId();
		const projectId = await createProject(request, `${PREFIX}graph_${run}`);
		const key = await createKey(request, `${PREFIX}graph_${run}`);
		const client = await playwright.request.newContext();
		try {
			const session = await openSession(client, key.key);
			const url = `${API_URL}/projects/${projectId}/automations`;
			const created = await request.post(url, { data: { name: "Comment" } });
			expect(created.ok()).toBeTruthy();
			const automationId = (await created.json()).data.id;
			const activate = (edits: Record<string, unknown> = {}) =>
				call(client, key.key, session, "tools/call", {
					name: "update_automation",
					arguments: { projectId, automationId, status: "active", ...edits },
				});

			// The valid siblings alone form a graph the API would allow to run.
			const partial = await activate({
				nodes: {
					set: [
						{ ref: "bad", kind: "action", type: "unknown_action" },
						{ ref: "t", kind: "trigger", type: "task_created" },
						{
							ref: "a",
							kind: "action",
							type: "add_comment",
							config: { comment: { text: "Created" } },
						},
					],
				},
				edges: { add: [{ source: "t", target: "a" }] },
			});
			const saved = await request.get(`${url}/${automationId}`);
			expect(saved.ok()).toBeTruthy();
			const graph = (await saved.json()).data;
			expect(graph.automation.status).toBe("inactive");
			expect(graph.nodes).toHaveLength(2);
			expect(graph.edges).toHaveLength(1);
			expect(partial.result?.content?.[0].text).toContain("node bad");
			expect(partial.result?.content?.[0].text).toContain("Activation skipped");

			const retry = await activate();
			expect(retry.result?.content?.[0].text).toContain("status: active");
			await closeSession(client, key.key, session);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await request.delete(`${API_URL}/projects/${projectId}`);
			await client.dispose();
		}
	});

	test("unsafe requests are refused before any work is done", async ({
		request,
		playwright,
	}) => {
		const client = await playwright.request.newContext();
		await authRequest(request);
		const key = await createKey(request, `${PREFIX}unsafe`);
		try {
			// A browser's Origin other than the public one (DNS rebinding).
			const origin = await client.post(MCP_URL, {
				headers: { ...headers(key.key), Origin: "http://evil.example" },
				data: initializeBody,
			});
			expect(origin.status()).toBe(403);

			// The public origin itself is accepted.
			const own = await client.post(MCP_URL, {
				headers: { ...headers(key.key), Origin: BASE_URL },
				data: initializeBody,
			});
			expect(own.status()).toBe(200);
			await closeSession(
				client,
				key.key,
				own.headers()["mcp-session-id"] ?? "",
			);

			// A credential in the query string is never read.
			const query = await client.post(`${MCP_URL}?api_key=${key.key}`, {
				headers: headers(),
				data: initializeBody,
			});
			expect(query.status()).toBe(400);

			// Only initialize may open a session.
			const notInit = await client.post(MCP_URL, {
				headers: headers(key.key),
				data: { jsonrpc: "2.0", id: 1, method: "tools/list" },
			});
			expect(notInit.status()).toBe(400);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await client.dispose();
		}
	});

	test("a client can pause, filter and resume an automation", async ({
		request,
		playwright,
	}) => {
		await authRequest(request);
		const run = newRunId();
		const projectId = await createProject(request, `${PREFIX}pause_${run}`);
		const key = await createKey(request, `${PREFIX}pause_${run}`);
		const client = await playwright.request.newContext();
		try {
			const session = await openSession(client, key.key);
			const tool = async (name: string, args: Record<string, unknown>) => {
				const reply = await call(client, key.key, session, "tools/call", {
					name,
					arguments: { projectId, ...args },
				});
				const text = reply.result?.content?.[0]?.text;
				expect(reply.result?.isError, text).toBeFalsy();
				return text;
			};
			const created = await tool("create_automation", {
				name: "Comment",
				nodes: [
					{ ref: "t", kind: "trigger", type: "task_created" },
					{
						ref: "a",
						kind: "action",
						type: "add_comment",
						config: { comment: { text: "Created" } },
					},
				],
				edges: [{ source: "t", target: "a" }],
				activate: true,
			});
			expect(created).toContain("status: active");
			const list = await request.get(
				`${API_URL}/projects/${projectId}/automations`,
			);
			expect(list.ok()).toBeTruthy();
			const automationId = (await list.json()).data.items[0].id;

			const paused = await tool("update_automation", {
				automationId,
				status: "inactive",
			});
			expect(paused).toContain("status: inactive");
			expect(await tool("get_automation", { status: "inactive" })).toContain(
				automationId,
			);
			expect(await tool("get_automation", { status: "active" })).not.toContain(
				automationId,
			);
			const resumed = await tool("update_automation", {
				automationId,
				status: "active",
			});
			expect(resumed).toContain("status: active");
			await closeSession(client, key.key, session);
		} finally {
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await request.delete(`${API_URL}/projects/${projectId}`);
			await client.dispose();
		}
	});

	test("a key may hold only a limited number of sessions", async ({
		request,
		playwright,
	}) => {
		const client = await playwright.request.newContext();
		await authRequest(request);
		const key = await createKey(request, `${PREFIX}cap`);
		const sessions: string[] = [];
		try {
			for (let i = 0; i < MAX_SESSIONS_PER_KEY; i++) {
				sessions.push(await openSession(client, key.key));
			}
			const over = await initialize(client, key.key);
			expect(over.res.status()).toBe(429);

			// Closing one frees a place.
			await closeSession(client, key.key, sessions.pop() ?? "");
			const again = await initialize(client, key.key);
			expect(again.res.status()).toBe(200);
			sessions.push(again.session);
		} finally {
			for (const s of sessions) await closeSession(client, key.key, s);
			await request.delete(`${API_URL}/users/me/api-keys/${key.id}`);
			await client.dispose();
		}
	});
});
