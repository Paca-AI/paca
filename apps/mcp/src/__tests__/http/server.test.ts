import type { AddressInfo } from "node:net";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createHttpServer, serveHttp } from "../../http/server.js";

// The Paca API is faked at the fetch boundary. Everything else is real: a
// node:http server on a random port, the SDK's Streamable HTTP transport on
// both ends, and createServer's real tool handlers.
const API = "http://paca-api.test";
const KEY_A = "paca_key_alice";
const KEY_B = "paca_key_bob";
const PROJECT_A = "11111111-1111-4111-8111-111111111111";
const PROJECT_B = "22222222-2222-4222-8222-222222222222";

interface ApiCall {
	path: string;
	key: string | null;
}

let apiCalls: ApiCall[];
let validKeys: Set<string>;
const realFetch = globalThis.fetch;

function json(status: number, body: unknown): Response {
	return new Response(JSON.stringify(body), {
		status,
		headers: { "Content-Type": "application/json" },
	});
}

function fakeApi(input: RequestInfo | URL, init?: RequestInit) {
	const url = String(input instanceof Request ? input.url : input);
	if (!url.startsWith(API)) return realFetch(input, init);
	const path = new URL(url).pathname;
	const key = new Headers(init?.headers).get("X-API-Key");
	apiCalls.push({ path, key });
	if (!key || !validKeys.has(key)) {
		return Promise.resolve(
			json(401, { success: false, error: { code: "UNAUTHENTICATED" } }),
		);
	}
	if (path === "/api/v1/users/me") {
		return Promise.resolve(json(200, { success: true, data: { id: key } }));
	}
	if (path === "/api/v1/plugins") {
		return Promise.resolve(json(200, { success: true, data: { plugins: [] } }));
	}
	const project = path.match(/^\/api\/v1\/projects\/([^/]+)$/);
	if (project) {
		return Promise.resolve(
			json(200, {
				success: true,
				data: { id: project[1], name: `project ${project[1]}` },
			}),
		);
	}
	return Promise.resolve(json(404, { success: false }));
}

let server: ReturnType<typeof createHttpServer>;
let base: string;

beforeEach(async () => {
	apiCalls = [];
	validKeys = new Set([KEY_A, KEY_B]);
	vi.stubGlobal("fetch", vi.fn(fakeApi));
	vi.spyOn(console, "error").mockImplementation(() => {});
	server = createHttpServer({ baseURL: API });
	await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
	base = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

afterEach(async () => {
	server.closeAllConnections();
	await new Promise((resolve) => server.close(resolve));
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

async function connect(key: string): Promise<Client> {
	const client = new Client({ name: "test", version: "0" });
	await client.connect(
		new StreamableHTTPClientTransport(new URL(`${base}/mcp`), {
			requestInit: { headers: { Authorization: `Bearer ${key}` } },
		}),
	);
	return client;
}

function initializeBody() {
	return JSON.stringify({
		jsonrpc: "2.0",
		id: 1,
		method: "initialize",
		params: {
			protocolVersion: "2025-06-18",
			capabilities: {},
			clientInfo: { name: "raw", version: "0" },
		},
	});
}

function post(headers: Record<string, string>, path = "/mcp") {
	return realFetch(`${base}${path}`, {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json, text/event-stream",
			...headers,
		},
		body: initializeBody(),
	});
}

describe("paca-mcp serve-http", () => {
	it("runs initialize, tools/list and tools/call with the caller's key", async () => {
		const client = await connect(KEY_A);

		const { tools } = await client.listTools();
		const result = await client.callTool({
			name: "get_project",
			arguments: { projectId: PROJECT_A },
		});

		expect(tools.some((t) => t.name === "get_project")).toBe(true);
		expect(result.isError).toBeFalsy();
		expect(apiCalls.some((c) => c.path.endsWith(PROJECT_A))).toBe(true);
		expect(apiCalls.every((c) => c.key === KEY_A)).toBe(true);
		await client.close();
	});

	it("serves the remote tool set: local-only tools are hidden", async () => {
		const client = await connect(KEY_A);

		const names = (await client.listTools()).tools.map((t) => t.name);

		expect(names).not.toContain("pull_docs");
		expect(names).not.toContain("upload_doc_file");
		await client.close();
	});

	it("never crosses two callers' keys", async () => {
		const [alice, bob] = await Promise.all([connect(KEY_A), connect(KEY_B)]);

		await Promise.all(
			Array.from({ length: 5 }, () => [
				alice.callTool({
					name: "get_project",
					arguments: { projectId: PROJECT_A },
				}),
				bob.callTool({
					name: "get_project",
					arguments: { projectId: PROJECT_B },
				}),
			]).flat(),
		);

		const toA = apiCalls.filter((c) => c.path.endsWith(PROJECT_A));
		const toB = apiCalls.filter((c) => c.path.endsWith(PROJECT_B));
		expect(toA).toHaveLength(5);
		expect(toB).toHaveLength(5);
		expect(toA.every((c) => c.key === KEY_A)).toBe(true);
		expect(toB.every((c) => c.key === KEY_B)).toBe(true);
		await Promise.all([alice.close(), bob.close()]);
	});

	it("answers 401 with WWW-Authenticate when the credential is missing", async () => {
		const res = await post({});

		expect(res.status).toBe(401);
		expect(res.headers.get("www-authenticate")).toBe('Bearer realm="paca"');
		expect(apiCalls).toHaveLength(0);
	});

	it("answers 401 when the scheme is not Bearer", async () => {
		const res = await post({ Authorization: `ApiKey ${KEY_A}` });

		expect(res.status).toBe(401);
	});

	it("answers 401 with WWW-Authenticate when the API rejects the key", async () => {
		const res = await post({ Authorization: "Bearer not-a-real-key" });

		expect(res.status).toBe(401);
		expect(res.headers.get("www-authenticate")).toBe('Bearer realm="paca"');
	});

	it("rejects a token in the query string with 400, without reading it", async () => {
		const res = await post(
			{ Authorization: `Bearer ${KEY_A}` },
			`/mcp?token=${KEY_A}`,
		);

		expect(res.status).toBe(400);
		expect(apiCalls).toHaveLength(0);
	});

	it("answers 404 for an unknown session, even while others are open", async () => {
		const open = await connect(KEY_A);

		const res = await post({
			Authorization: `Bearer ${KEY_A}`,
			"Mcp-Session-Id": "no-such-session",
		});

		expect(res.status).toBe(404);
		await open.close();
	});

	it("answers 400 to a first request that is not initialize, without calling the API", async () => {
		const res = await realFetch(`${base}/mcp`, {
			method: "POST",
			headers: {
				"Content-Type": "application/json",
				Accept: "application/json, text/event-stream",
				Authorization: `Bearer ${KEY_A}`,
			},
			body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list" }),
		});

		expect(res.status).toBe(400);
		expect(apiCalls).toHaveLength(0);
	});

	it("answers 404 off the /mcp path", async () => {
		const res = await post({ Authorization: `Bearer ${KEY_A}` }, "/other");

		expect(res.status).toBe(404);
	});
});

describe("serveHttp (the serve-http command)", () => {
	it("listens on PACA_MCP_HTTP_PORT and talks to PACA_API_URL, ignoring PACA_API_KEY", async () => {
		const http = await serveHttp({
			PACA_MCP_HTTP_PORT: "0",
			PACA_MCP_HTTP_HOST: "127.0.0.1",
			PACA_API_URL: API,
			PACA_API_KEY: "a-shared-instance-key",
		});
		const port = (http.address() as AddressInfo).port;

		const client = new Client({ name: "test", version: "0" });
		await client.connect(
			new StreamableHTTPClientTransport(
				new URL(`http://127.0.0.1:${port}/mcp`),
				{
					requestInit: { headers: { Authorization: `Bearer ${KEY_B}` } },
				},
			),
		);
		await client.close();
		http.closeAllConnections();
		await new Promise((resolve) => http.close(resolve));

		expect(apiCalls.length).toBeGreaterThan(0);
		expect(apiCalls.every((c) => c.key === KEY_B)).toBe(true);
	});

	it("refuses a port that is not a number", async () => {
		await expect(serveHttp({ PACA_MCP_HTTP_PORT: "http" })).rejects.toThrow(
			"PACA_MCP_HTTP_PORT",
		);
	});
});
