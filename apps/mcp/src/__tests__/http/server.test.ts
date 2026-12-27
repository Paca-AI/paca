import type { IncomingMessage } from "node:http";
import { type AddressInfo, connect as connectSocket } from "node:net";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";
import { StreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/streamableHttp.js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	clientAddress,
	createHttpServer,
	serveHttp,
} from "../../http/server.js";

// The Paca API is faked at the fetch boundary. Everything else is real: a
// node:http server on a random port, the SDK's Streamable HTTP transport on
// both ends, and createServer's real tool handlers.
const API = "http://paca-api.test";
const KEY_A = "paca_key_alice";
const KEY_B = "paca_key_bob";
// An OAuth access token a connector (a Claude custom connector) holds. The
// API takes it as Authorization: Bearer, never as X-API-Key.
const TOKEN_OAUTH = "ory_at_bW9ja3Rva2Vu.c2ln";
// An agent (service-account) key: valid, but it is not a user, so the API
// answers 404 to /users/me.
const KEY_AGENT = "paca_key_agent";
const PROJECT_A = "11111111-1111-4111-8111-111111111111";
const PROJECT_B = "22222222-2222-4222-8222-222222222222";

interface ApiCall {
	path: string;
	key: string | null;
	/** How the credential reached the API. */
	via: "api-key" | "bearer" | null;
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
	const headers = new Headers(init?.headers);
	const bearer = headers.get("Authorization")?.match(/^Bearer (\S+)$/)?.[1];
	// Like the API: an ory_at_ token only counts as a Bearer token, and a
	// stored API key only as X-API-Key.
	const apiKey = headers.get("X-API-Key");
	const key = bearer?.startsWith("ory_at_")
		? bearer
		: apiKey?.startsWith("ory_at_")
			? null
			: apiKey;
	const via = bearer ? "bearer" : apiKey ? "api-key" : null;
	apiCalls.push({ path, key: key ?? null, via });
	if (!key || !validKeys.has(key)) {
		return Promise.resolve(
			json(401, { success: false, error: { code: "UNAUTHENTICATED" } }),
		);
	}
	if (path === "/api/v1/users/me" && key === KEY_AGENT) {
		return Promise.resolve(json(404, { success: false }));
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

let servers: ReturnType<typeof createHttpServer>[];
let base: string;

async function listen(
	options: Partial<Parameters<typeof createHttpServer>[0]> = {},
): Promise<string> {
	const server = createHttpServer({ baseURL: API, ...options });
	servers.push(server);
	await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
	return `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
}

beforeEach(async () => {
	apiCalls = [];
	validKeys = new Set([KEY_A, KEY_B, KEY_AGENT, TOKEN_OAUTH]);
	vi.stubGlobal("fetch", vi.fn(fakeApi));
	vi.spyOn(console, "error").mockImplementation(() => {});
	servers = [];
	base = await listen();
});

afterEach(async () => {
	vi.useRealTimers();
	for (const server of servers) {
		server.closeAllConnections();
		await new Promise((resolve) => server.close(resolve));
	}
	vi.unstubAllGlobals();
	vi.restoreAllMocks();
});

// Idle expiry runs on setInterval and Date.now; faking just those keeps the
// expiry tests deterministic while sockets keep their real timers.
function fakeClock() {
	vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] });
}

async function elapse(ms: number) {
	await vi.advanceTimersByTimeAsync(ms);
	await new Promise((resolve) => setImmediate(resolve));
}

async function connect(key: string, at = base): Promise<Client> {
	const client = new Client({ name: "test", version: "0" });
	await client.connect(
		new StreamableHTTPClientTransport(new URL(`${at}/mcp`), {
			requestInit: { headers: { Authorization: `Bearer ${key}` } },
		}),
	);
	return client;
}

async function openQuietSession(at: string): Promise<string> {
	const res = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);
	return res.headers.get("mcp-session-id") ?? "";
}

function sessionOf(client: Client): string {
	return (client.transport as StreamableHTTPClientTransport).sessionId ?? "";
}

function listToolsIn(sessionId: string, key: string, at = base) {
	return realFetch(`${at}/mcp`, {
		method: "POST",
		headers: {
			"Content-Type": "application/json",
			Accept: "application/json, text/event-stream",
			"Mcp-Protocol-Version": "2025-06-18",
			"Mcp-Session-Id": sessionId,
			Authorization: `Bearer ${key}`,
		},
		body: JSON.stringify({ jsonrpc: "2.0", id: 2, method: "tools/list" }),
	});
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

function post(headers: Record<string, string>, path = "/mcp", at = base) {
	return realFetch(`${at}${path}`, {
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

	it("forwards an OAuth access token to the API as a Bearer token, unchanged", async () => {
		const client = await connect(TOKEN_OAUTH);

		const result = await client.callTool({
			name: "get_project",
			arguments: { projectId: PROJECT_A },
		});

		expect(result.isError).toBeFalsy();
		expect(apiCalls.length).toBeGreaterThan(1);
		expect(apiCalls.every((c) => c.key === TOKEN_OAUTH)).toBe(true);
		expect(apiCalls.every((c) => c.via === "bearer")).toBe(true);
		await client.close();
	});

	it("still forwards a Paca API key as X-API-Key", async () => {
		const client = await connect(KEY_A);
		await client.callTool({
			name: "get_project",
			arguments: { projectId: PROJECT_A },
		});

		expect(apiCalls.every((c) => c.via === "api-key")).toBe(true);
		await client.close();
	});

	it("answers 401 when the API rejects the OAuth token (revoked or expired)", async () => {
		validKeys.delete(TOKEN_OAUTH);

		const res = await post({ Authorization: `Bearer ${TOKEN_OAUTH}` });

		expect(res.status).toBe(401);
		expect(res.headers.get("www-authenticate")).toBe('Bearer realm="paca"');
	});

	it("keeps a session to the token that opened it", async () => {
		const client = await connect(TOKEN_OAUTH);

		const other = await listToolsIn(sessionOf(client), KEY_A);

		expect(other.status).toBe(404);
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
		expect((await res.json()).error.message).toMatch(/API key or OAuth access token/);
		expect(apiCalls).toHaveLength(0);
	});

	it("points clients at the OAuth metadata in the 401 when configured (RFC 9728)", async () => {
		const meta =
			"https://paca.example.com/.well-known/oauth-protected-resource/mcp";
		const at = await listen({ resourceMetadataURL: meta });
		const want = `Bearer realm="paca", resource_metadata="${meta}"`;

		const missing = await post({}, "/mcp", at);
		const rejected = await post(
			{ Authorization: "Bearer not-a-real-key" },
			"/mcp",
			at,
		);

		expect(missing.status).toBe(401);
		expect(missing.headers.get("www-authenticate")).toBe(want);
		expect(rejected.headers.get("www-authenticate")).toBe(want);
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

	it("answers 403 to an agent key, saying only user keys are supported", async () => {
		const res = await post({ Authorization: `Bearer ${KEY_AGENT}` });

		expect(res.status).toBe(403);
		expect(await res.text()).toContain("only user API keys");
	});

	it("answers 502 when the API does not answer the key check in time", async () => {
		// An API that accepts the connection and never answers, except by
		// honouring the request's abort signal.
		vi.stubGlobal(
			"fetch",
			vi.fn(
				(_input: RequestInfo | URL, init?: RequestInit) =>
					new Promise((_resolve, reject) => {
						init?.signal?.addEventListener("abort", () =>
							reject(init.signal?.reason),
						);
					}),
			),
		);
		const at = await listen({ verifyTimeoutMs: 50 });

		const res = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(res.status).toBe(502);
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

describe("unauthenticated initialize requests", () => {
	/** An API whose key check stays open until release() is called. */
	function holdKeyChecks() {
		const held: Array<(res: Response) => void> = [];
		vi.stubGlobal(
			"fetch",
			vi.fn((input: RequestInfo | URL, init?: RequestInit) =>
				String(input).startsWith(API)
					? new Promise<Response>((resolve) => held.push(resolve))
					: realFetch(input, init),
			),
		);
		return {
			held,
			release: () => {
				for (const resolve of held) resolve(json(401, {}));
			},
		};
	}

	const open = (source: string) =>
		post({
			Authorization: "Bearer made-up",
			"X-Forwarded-For": source,
		});

	it("caps how many one client address has in flight", async () => {
		const api = holdKeyChecks();
		const pending = Array.from({ length: 8 }, () => open("198.51.100.1"));
		await vi.waitFor(() => expect(api.held).toHaveLength(8));

		expect((await open("198.51.100.1")).status).toBe(429);
		// Only the last entry, the one the gateway wrote, counts.
		expect((await open("203.0.113.9, 198.51.100.1")).status).toBe(429);
		const other = open("198.51.100.2");
		await vi.waitFor(() => expect(api.held).toHaveLength(9));

		api.release();
		for (const res of await Promise.all([...pending, other])) {
			expect(res.status).toBe(401);
		}
	});

	it("caps the total and frees the slots afterwards", async () => {
		const api = holdKeyChecks();
		const pending = Array.from({ length: 32 }, (_, i) =>
			open(`198.51.100.${i}`),
		);
		await vi.waitFor(() => expect(api.held).toHaveLength(32));

		expect((await open("203.0.113.1")).status).toBe(429);
		expect(api.held).toHaveLength(32);

		api.release();
		await Promise.all(pending);
		const after = open("203.0.113.1");
		await vi.waitFor(() => expect(api.held).toHaveLength(33));
		api.release();
		expect((await after).status).toBe(401);
	});
});

describe("clientAddress", () => {
	const from = (peer: string, forwarded?: string) =>
		clientAddress({
			headers: forwarded ? { "x-forwarded-for": forwarded } : {},
			socket: { remoteAddress: peer },
		} as unknown as IncomingMessage);

	it.each([
		"127.0.0.1",
		"::1",
		"10.1.2.3",
		"172.18.0.5",
		"192.168.1.9",
		"100.64.0.1",
		"::ffff:172.18.0.5",
		"fd00::5",
	])("believes what the proxy at %s wrote", (peer) => {
		expect(from(peer, "203.0.113.9, 198.51.100.1")).toBe("198.51.100.1");
		expect(from(peer)).toBe(peer);
	});

	it.each(["198.51.100.7", "::ffff:198.51.100.7", "2001:db8::7", "172.32.0.1"])(
		"ignores what a client connecting from %s wrote",
		(peer) => {
			expect(from(peer, "10.0.0.1")).toBe(peer);
		},
	);
});

describe("sessions", () => {
	it("serves a session to the key that opened it", async () => {
		const client = await connect(KEY_A);

		const res = await listToolsIn(sessionOf(client), KEY_A);

		expect(res.status).toBe(200);
		await client.close();
	});

	it("answers 404 when a session ID is presented with another valid key", async () => {
		const client = await connect(KEY_A);
		apiCalls = [];

		const res = await listToolsIn(sessionOf(client), KEY_B);

		expect(res.status).toBe(404);
		expect(apiCalls).toHaveLength(0);
		await client.close();
	});

	it("expires a session once its client has gone quiet", async () => {
		fakeClock();
		const at = await listen({ idleSeconds: 0.2 });
		// A raw initialize opens a session with no stream: a client gone quiet.
		const id = await openQuietSession(at);

		await elapse(500);
		const res = await listToolsIn(id, KEY_A, at);

		expect(res.status).toBe(404);
	});

	it("caps the sessions one key may hold open, and frees a slot on DELETE", async () => {
		const at = await listen({ maxSessionsPerKey: 2 });
		const first = await connect(KEY_A, at);
		const second = await connect(KEY_A, at);

		const third = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);
		const otherKey = await connect(KEY_B, at);
		await (first.transport as StreamableHTTPClientTransport).terminateSession();
		const afterDelete = await connect(KEY_A, at);

		expect(third.status).toBe(429);
		expect(sessionOf(otherKey)).not.toBe("");
		expect(sessionOf(afterDelete)).not.toBe("");
		await Promise.all([second.close(), otherKey.close(), afterDelete.close()]);
	});

	it("counts sessions that are still opening against the cap", async () => {
		const at = await listen({ maxSessionsPerKey: 1 });

		const results = await Promise.all(
			Array.from({ length: 3 }, () =>
				post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at),
			),
		);

		expect(results.map((r) => r.status).sort()).toEqual([200, 429, 429]);
	});

	it("frees an idle session's slot without any further request to it", async () => {
		fakeClock();
		const at = await listen({ idleSeconds: 0.2, maxSessionsPerKey: 1 });
		await openQuietSession(at);

		await elapse(500);
		const next = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(next.status).toBe(200);
	});

	it("does not expire a session while it holds a stream open", async () => {
		fakeClock();
		const at = await listen({ idleSeconds: 0.2 });
		const init = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);
		const id = init.headers.get("mcp-session-id") ?? "";
		const controller = new AbortController();
		const stream = await realFetch(`${at}/mcp`, {
			headers: {
				Accept: "text/event-stream",
				"Mcp-Protocol-Version": "2025-06-18",
				"Mcp-Session-Id": id,
				Authorization: `Bearer ${KEY_A}`,
			},
			signal: controller.signal,
		});

		await elapse(500);
		const res = await listToolsIn(id, KEY_A, at);

		expect(stream.status).toBe(200);
		expect(res.status).toBe(200);
		controller.abort();
	});

	it("starts the idle clock when the stream closes, then expires the session", async () => {
		// Sweeps run every idleSeconds (1 s here): at 1 s the stream is still
		// open; at 2 s the session has been quiet for only 0.8 s.
		fakeClock();
		const at = await listen({ idleSeconds: 1 });
		const id = await openQuietSession(at);
		const controller = new AbortController();
		await realFetch(`${at}/mcp`, {
			headers: {
				Accept: "text/event-stream",
				"Mcp-Protocol-Version": "2025-06-18",
				"Mcp-Session-Id": id,
				Authorization: `Bearer ${KEY_A}`,
			},
			signal: controller.signal,
		});
		await elapse(1200);
		controller.abort();
		// Let the server see the close (a late close only keeps it alive longer).
		await new Promise((resolve) => setTimeout(resolve, 50));

		await elapse(1100);
		const res = await listToolsIn(id, KEY_A, at);
		await elapse(2000);
		const later = await listToolsIn(id, KEY_A, at);

		expect(res.status).toBe(200);
		expect(later.status).toBe(404);
	});

	it("gives back the slot of an initialize the transport rejects", async () => {
		const at = await listen({ maxSessionsPerKey: 1 });

		const rejected = await post(
			{ Authorization: `Bearer ${KEY_A}`, Accept: "text/plain" },
			"/mcp",
			at,
		);
		const next = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(rejected.status).toBe(406);
		expect(next.status).toBe(200);
	});

	it("gives back the slot when server.connect fails during initialize", async () => {
		const at = await listen({ maxSessionsPerKey: 1 });
		vi.spyOn(
			StreamableHTTPServerTransport.prototype,
			"start",
		).mockRejectedValueOnce(new Error("connect failed"));

		const failed = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);
		const next = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(failed.status).toBe(500);
		expect(next.status).toBe(200);
	});

	it("gives back the slot when transport.handleRequest throws during initialize", async () => {
		const at = await listen({ maxSessionsPerKey: 1 });
		vi.spyOn(
			StreamableHTTPServerTransport.prototype,
			"handleRequest",
		).mockRejectedValueOnce(new Error("handleRequest failed"));

		const failed = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);
		const next = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(failed.status).toBe(500);
		expect(next.status).toBe(200);
	});

	it("releases the slot and cleans up if handleRequest throws after session initialization", async () => {
		const at = await listen({ maxSessionsPerKey: 1 });
		const origHandleRequest =
			StreamableHTTPServerTransport.prototype.handleRequest;
		let createdSessionId = "";
		vi.spyOn(
			StreamableHTTPServerTransport.prototype,
			"handleRequest",
		).mockImplementationOnce(async function (this: StreamableHTTPServerTransport, req, res, body) {
			await origHandleRequest.call(this, req, res, body);
			createdSessionId = this.sessionId ?? "";
			throw new Error("post-init failure");
		});

		await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);
		expect(createdSessionId).not.toBe("");

		const stale = await listToolsIn(createdSessionId, KEY_A, at);
		const next = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(stale.status).toBe(404);
		expect(next.status).toBe(200);
	});

	it("ends a session on DELETE", async () => {
		const client = await connect(KEY_A);
		const id = sessionOf(client);

		await (
			client.transport as StreamableHTTPClientTransport
		).terminateSession();
		const res = await listToolsIn(id, KEY_A);

		expect(res.status).toBe(404);
		await client.close();
	});
});

describe("origin", () => {
	it("accepts the Origin of PACA_MCP_PUBLIC_URL", async () => {
		const at = await listen({ publicURL: "https://mcp.example.com/mcp" });

		const res = await post(
			{ Authorization: `Bearer ${KEY_A}`, Origin: "https://mcp.example.com" },
			"/mcp",
			at,
		);

		expect(res.status).toBe(200);
	});

	it("refuses any other Origin with 403 before reading credentials", async () => {
		const at = await listen({ publicURL: "https://mcp.example.com" });

		const res = await post(
			{ Authorization: `Bearer ${KEY_A}`, Origin: "https://evil.example" },
			"/mcp",
			at,
		);

		expect(res.status).toBe(403);
		expect(apiCalls).toHaveLength(0);
	});

	it("refuses every browser Origin when no public URL is configured", async () => {
		const res = await post({
			Authorization: `Bearer ${KEY_A}`,
			Origin: "http://127.0.0.1",
		});

		expect(res.status).toBe(403);
	});

	it("accepts requests with no Origin (non-browser clients)", async () => {
		const at = await listen({ publicURL: "https://mcp.example.com" });

		const res = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(res.status).toBe(200);
	});
});

describe("operations", () => {
	it("answers GET /mcp/healthz without credentials", async () => {
		const res = await realFetch(`${base}/mcp/healthz`);

		expect(res.status).toBe(200);
		expect(await res.json()).toEqual({ status: "ok" });
		expect(apiCalls).toHaveLength(0);
	});

	it("logs one line per request with its ID, status and latency", async () => {
		const lines: string[] = [];
		const at = await listen({ log: (line) => lines.push(line) });

		const res = await post({}, "/mcp", at);
		await vi.waitFor(() => expect(lines.length).toBeGreaterThan(0));

		const id = res.headers.get("x-request-id");
		const entry = lines
			.map((line) => JSON.parse(line))
			.find((e) => e.msg === "request");
		expect(id).toMatch(/^[0-9a-f-]{36}$/);
		expect(entry).toMatchObject({
			request_id: id,
			method: "POST",
			path: "/mcp",
			status: 401,
		});
		expect(typeof entry.duration_ms).toBe("number");
	});

	it("logs a failed authentication with its reason", async () => {
		const lines: string[] = [];
		const at = await listen({ log: (line) => lines.push(line) });

		const res = await post({ Authorization: "Bearer wrong-key" }, "/mcp", at);
		await vi.waitFor(() => expect(lines.length).toBeGreaterThan(1));

		const entry = lines
			.map((line) => JSON.parse(line))
			.find((e) => e.msg === "auth failed");
		expect(entry).toMatchObject({
			request_id: res.headers.get("x-request-id"),
			reason: "rejected by the API",
		});
	});

	it("never writes a credential to the log", async () => {
		const lines: string[] = [];
		const at = await listen({ log: (line) => lines.push(line) });
		const client = await connect(KEY_A, at);
		await client.callTool({
			name: "get_project",
			arguments: { projectId: PROJECT_A },
		});
		await listToolsIn(sessionOf(client), KEY_B, at);
		const oauthClient = await connect(TOKEN_OAUTH, at);
		await oauthClient.callTool({
			name: "get_project",
			arguments: { projectId: PROJECT_A },
		});
		await oauthClient.close();
		await post({ Authorization: "Bearer wrong-key" }, "/mcp", at);
		await post({ Authorization: `Bearer ${KEY_B}` }, `/mcp?token=${KEY_B}`, at);
		await post({ Authorization: `ApiKey ${KEY_A}` }, "/mcp", at);
		await client.close();

		await vi.waitFor(() => expect(lines.length).toBeGreaterThan(6));
		const all = lines.join("\n");
		expect(all).not.toContain(KEY_A);
		expect(all).not.toContain(KEY_B);
		expect(all).not.toContain(TOKEN_OAUTH);
		expect(all).not.toContain("ory_at_");
		expect(all).not.toContain("wrong-key");
		expect(all).not.toContain("token=");
	});

	it("answers 400 to a request line it cannot parse, and keeps serving", async () => {
		const port = Number(new URL(base).port);
		const reply = await new Promise<string>((resolve) => {
			const socket = connectSocket(port, "127.0.0.1", () => {
				socket.write("GET http://[bad/mcp HTTP/1.1\r\nHost: x\r\n\r\n");
			});
			let data = "";
			socket.on("data", (chunk) => {
				data += chunk;
				socket.end();
			});
			socket.on("close", () => resolve(data));
		});

		expect(reply).toMatch(/^HTTP\/1\.1 400/);
		expect((await realFetch(`${base}/mcp/healthz`)).status).toBe(200);
	});

	it("shuts down gracefully while clients hold streams open", async () => {
		const server = createHttpServer({ baseURL: API });
		await new Promise<void>((resolve) =>
			server.listen(0, "127.0.0.1", resolve),
		);
		const at = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
		const id = await openQuietSession(at);
		const stream = await realFetch(`${at}/mcp`, {
			headers: {
				Accept: "text/event-stream",
				"Mcp-Protocol-Version": "2025-06-18",
				"Mcp-Session-Id": id,
				Authorization: `Bearer ${KEY_A}`,
			},
		});

		await server.shutdown();

		expect(stream.status).toBe(200);
		expect(server.listening).toBe(false);
		await stream.body?.cancel();
	}, 3000);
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

	it("reads the session cap from PACA_MCP_MAX_SESSIONS_PER_KEY", async () => {
		const http = await serveHttp({
			PACA_MCP_HTTP_PORT: "0",
			PACA_API_URL: API,
			PACA_MCP_MAX_SESSIONS_PER_KEY: "1",
		});
		servers.push(http);
		const at = `http://127.0.0.1:${(http.address() as AddressInfo).port}`;
		const client = await connect(KEY_A, at);

		const res = await post({ Authorization: `Bearer ${KEY_A}` }, "/mcp", at);

		expect(res.status).toBe(429);
		await client.close();
	});

	it("reads the idle timeout from PACA_MCP_SESSION_IDLE_SECONDS", async () => {
		fakeClock();
		const http = await serveHttp({
			PACA_MCP_HTTP_PORT: "0",
			PACA_API_URL: API,
			PACA_MCP_SESSION_IDLE_SECONDS: "0.2",
		});
		servers.push(http);
		const at = `http://127.0.0.1:${(http.address() as AddressInfo).port}`;
		const id = await openQuietSession(at);

		await elapse(500);

		expect((await listToolsIn(id, KEY_A, at)).status).toBe(404);
	});

	it.each([
		["PACA_MCP_SESSION_IDLE_SECONDS", "soon"],
		["PACA_MCP_SESSION_IDLE_SECONDS", "0"],
		["PACA_MCP_SESSION_IDLE_SECONDS", "Infinity"],
		["PACA_MCP_MAX_SESSIONS_PER_KEY", "0"],
		["PACA_MCP_MAX_SESSIONS_PER_KEY", "1.5"],
	])("refuses %s=%s", async (name, value) => {
		await expect(
			serveHttp({ PACA_MCP_HTTP_PORT: "0", [name]: value }),
		).rejects.toThrow(name);
	});

	it("reads the OAuth metadata URL from PACA_MCP_RESOURCE_METADATA_URL", async () => {
		const meta =
			"https://paca.example.com/.well-known/oauth-protected-resource/mcp";
		const http = await serveHttp({
			PACA_MCP_HTTP_PORT: "0",
			PACA_API_URL: API,
			PACA_MCP_RESOURCE_METADATA_URL: meta,
		});
		servers.push(http);
		const at = `http://127.0.0.1:${(http.address() as AddressInfo).port}`;

		const res = await post({}, "/mcp", at);

		expect(res.headers.get("www-authenticate")).toBe(
			`Bearer realm="paca", resource_metadata="${meta}"`,
		);
	});

	it.each([
		"not a url",
		"ftp://example.com/x",
		'https://a.example/x"; evil="1',
		"https://a.example/\u0000",
		"https://a.example/\u001b",
		"https://a.example/\u007f",
		"https://a.example/中文",
	])("refuses PACA_MCP_RESOURCE_METADATA_URL=%s", async (value) => {
		await expect(
			serveHttp({
				PACA_MCP_HTTP_PORT: "0",
				PACA_MCP_RESOURCE_METADATA_URL: value,
			}),
		).rejects.toThrow("PACA_MCP_RESOURCE_METADATA_URL");
	});

	it("reads the allowed Origin from PACA_MCP_PUBLIC_URL", async () => {
		const http = await serveHttp({
			PACA_MCP_HTTP_PORT: "0",
			PACA_API_URL: API,
			PACA_MCP_PUBLIC_URL: "https://mcp.example.com",
		});
		servers.push(http);
		const at = `http://127.0.0.1:${(http.address() as AddressInfo).port}`;

		const res = await post(
			{ Authorization: `Bearer ${KEY_A}`, Origin: "https://mcp.example.com" },
			"/mcp",
			at,
		);

		expect(res.status).toBe(200);
	});

	it("refuses a port that is not a number", async () => {
		await expect(serveHttp({ PACA_MCP_HTTP_PORT: "http" })).rejects.toThrow(
			"PACA_MCP_HTTP_PORT",
		);
	});
});
