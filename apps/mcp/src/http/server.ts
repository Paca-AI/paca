import { createHash, randomUUID, timingSafeEqual } from "node:crypto";
import {
	createServer as createNodeServer,
	type IncomingMessage,
	type Server,
	type ServerResponse,
} from "node:http";
import { StreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/streamableHttp.js";
import { isInitializeRequest } from "@modelcontextprotocol/sdk/types.js";
import { createServer } from "../server.js";

export interface HttpServerOptions {
	baseURL: string;
	gatewayURL?: string;
	/** A session unused for this long is closed. Default 1800 (30 minutes). */
	idleSeconds?: number;
	/** Most sessions one API key may hold open at once. Default 10. */
	maxSessionsPerKey?: number;
}

interface Session {
	transport: StreamableHTTPServerTransport;
	/** SHA-256 of the API key that opened the session; the key itself is not kept. */
	keyHash: Buffer;
	lastSeen: number;
	/** Requests in flight, including open SSE streams. */
	active: number;
}

// An initialize request is small; anything bigger is refused before parsing.
const MAX_INIT_BODY_BYTES = 1024 * 1024;

/**
 * The remote (Streamable HTTP) mode of the Paca MCP server. Each caller
 * authenticates with their own Paca API key as a Bearer token, and each
 * session gets its own createServer() built from that key, so every API call
 * runs as the caller and the API's permission checks stay the only authority.
 */
export function createHttpServer(options: HttpServerOptions): Server {
	const idleMs = (options.idleSeconds ?? 1800) * 1000;
	const maxPerKey = options.maxSessionsPerKey ?? 10;
	const sessions = new Map<string, Session>();
	// Open plus still-opening sessions per key hash, so concurrent
	// initialize requests can't race past the cap.
	const openPerKey = new Map<string, number>();

	const httpServer = createNodeServer((req, res) => {
		handle(req, res).catch((error) => {
			console.error("[paca-mcp http] request failed:", error);
			if (!res.headersSent) sendError(res, 500, "Internal server error");
			else res.end();
		});
	});
	// ponytail: a session may outlive idleSeconds by up to one sweep interval.
	const sweep = setInterval(
		() => {
			for (const session of sessions.values()) {
				if (isIdle(session)) void session.transport.close();
			}
		},
		Math.min(idleMs, 60_000),
	);
	sweep.unref();
	httpServer.on("close", () => clearInterval(sweep));
	return httpServer;

	function isIdle(session: Session) {
		return session.active === 0 && Date.now() - session.lastSeen > idleMs;
	}

	function release(hash: string) {
		const left = (openPerKey.get(hash) ?? 1) - 1;
		if (left > 0) openPerKey.set(hash, left);
		else openPerKey.delete(hash);
	}

	async function handle(req: IncomingMessage, res: ServerResponse) {
		const url = new URL(req.url ?? "/", "http://localhost");
		if (url.pathname !== "/mcp") return sendError(res, 404, "Not found");
		// Credentials only travel in the Authorization header: a query string
		// ends up in proxy and access logs, so it is refused and never read.
		if (url.search) {
			return sendError(res, 400, "Query parameters are not accepted");
		}

		const apiKey = bearerToken(req);
		if (!apiKey) return unauthorized(res);
		const keyHash = sha256(apiKey);

		const sessionId = req.headers["mcp-session-id"];
		if (typeof sessionId === "string") {
			const session = sessions.get(sessionId);
			// A session ID alone is not a credential: presented with any key
			// but the one that opened it, the session does not exist.
			if (!session || !timingSafeEqual(session.keyHash, keyHash)) {
				return sendError(res, 404, "Session not found");
			}
			session.active++;
			res.on("close", () => {
				session.active--;
				session.lastSeen = Date.now();
			});
			return session.transport.handleRequest(req, res);
		}

		// No session yet: only an initialize request may open one. Check that
		// before calling the API or building a server, so a stray request
		// costs nothing.
		const body = req.method === "POST" ? await readJson(req) : undefined;
		if (!isInitializeRequest(body)) {
			return sendError(res, 400, "Expected an initialize request");
		}

		const verdict = await verifyKey(options.baseURL, apiKey);
		if (verdict === "invalid") return unauthorized(res);
		if (verdict === "unavailable") {
			return sendError(res, 502, "Could not reach the Paca API");
		}

		const hash = keyHash.toString("hex");
		const open = openPerKey.get(hash) ?? 0;
		if (open >= maxPerKey) {
			return sendError(res, 429, "Too many open sessions for this key");
		}
		openPerKey.set(hash, open + 1);

		let server: Awaited<ReturnType<typeof createServer>>;
		try {
			server = await createServer({
				apiKey,
				baseURL: options.baseURL,
				gatewayURL: options.gatewayURL,
				remote: true,
			});
		} catch (error) {
			release(hash);
			throw error;
		}
		const transport = new StreamableHTTPServerTransport({
			sessionIdGenerator: () => randomUUID(),
			onsessioninitialized: (id) => {
				sessions.set(id, {
					transport,
					keyHash,
					lastSeen: Date.now(),
					active: 0,
				});
			},
		});
		transport.onclose = () => {
			if (transport.sessionId && sessions.delete(transport.sessionId)) {
				release(hash);
			}
		};
		await server.connect(transport);
		await transport.handleRequest(req, res, body);
		// A rejected initialize never opens a session; don't keep its server.
		if (!transport.sessionId) {
			release(hash);
			await server.close();
		}
	}
}

/**
 * `paca serve-http`: starts the remote mode from environment variables.
 * PACA_API_KEY is deliberately not read: every caller brings their own key,
 * and there is no shared instance identity.
 */
export async function serveHttp(
	env: NodeJS.ProcessEnv = process.env,
): Promise<Server> {
	const port = Number(env.PACA_MCP_HTTP_PORT ?? "3100");
	if (!Number.isInteger(port) || port < 0 || port > 65535) {
		throw new Error("PACA_MCP_HTTP_PORT must be a port number");
	}
	const host = env.PACA_MCP_HTTP_HOST || "127.0.0.1";
	const idleSeconds = Number(env.PACA_MCP_SESSION_IDLE_SECONDS ?? "1800");
	if (!(idleSeconds > 0)) {
		throw new Error("PACA_MCP_SESSION_IDLE_SECONDS must be a positive number");
	}
	const maxSessionsPerKey = Number(env.PACA_MCP_MAX_SESSIONS_PER_KEY ?? "10");
	if (!Number.isInteger(maxSessionsPerKey) || maxSessionsPerKey < 1) {
		throw new Error(
			"PACA_MCP_MAX_SESSIONS_PER_KEY must be a whole number of 1 or more",
		);
	}
	const server = createHttpServer({
		baseURL: env.PACA_API_URL || "http://localhost:8080",
		gatewayURL: env.PACA_GATEWAY_URL || undefined,
		idleSeconds,
		maxSessionsPerKey,
	});
	await new Promise<void>((resolve, reject) => {
		server.once("error", reject);
		server.listen(port, host, resolve);
	});
	return server;
}

function sha256(value: string): Buffer {
	return createHash("sha256").update(value).digest();
}

function bearerToken(req: IncomingMessage): string | undefined {
	const match = /^Bearer +(\S+) *$/i.exec(req.headers.authorization ?? "");
	return match?.[1];
}

/**
 * Asks the API whether the key is good. GET /users/me answers 401 for a
 * missing, unknown, revoked or expired key.
 */
async function verifyKey(
	baseURL: string,
	apiKey: string,
): Promise<"ok" | "invalid" | "unavailable"> {
	try {
		const res = await fetch(`${baseURL}/api/v1/users/me`, {
			headers: { "X-API-Key": apiKey },
		});
		await res.body?.cancel();
		if (res.ok) return "ok";
		return res.status === 401 || res.status === 403 ? "invalid" : "unavailable";
	} catch {
		return "unavailable";
	}
}

async function readJson(req: IncomingMessage): Promise<unknown> {
	const chunks: Buffer[] = [];
	let size = 0;
	for await (const chunk of req) {
		size += chunk.length;
		if (size > MAX_INIT_BODY_BYTES) return undefined;
		chunks.push(chunk);
	}
	try {
		return JSON.parse(Buffer.concat(chunks).toString("utf8"));
	} catch {
		return undefined;
	}
}

function unauthorized(res: ServerResponse) {
	res.setHeader("WWW-Authenticate", 'Bearer realm="paca"');
	sendError(res, 401, "A Paca API key is required as a Bearer token");
}

function sendError(res: ServerResponse, status: number, message: string) {
	res.writeHead(status, { "Content-Type": "application/json" });
	res.end(
		JSON.stringify({
			jsonrpc: "2.0",
			error: { code: -32000, message },
			id: null,
		}),
	);
}
