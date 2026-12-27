import { createHash, randomUUID, timingSafeEqual } from "node:crypto";
import {
	createServer as createNodeServer,
	type IncomingMessage,
	type Server,
	type ServerResponse,
} from "node:http";
import { BlockList, isIP } from "node:net";
import { StreamableHTTPServerTransport } from "@modelcontextprotocol/sdk/server/streamableHttp.js";
import { isInitializeRequest } from "@modelcontextprotocol/sdk/types.js";
import { authHeader } from "../api/auth-header.js";
import { createServer } from "../server.js";

export interface HttpServerOptions {
	baseURL: string;
	gatewayURL?: string;
	/** A session unused for this long is closed. Default 1800 (30 minutes). */
	idleSeconds?: number;
	/** Most sessions one API key may hold open at once. Default 10. */
	maxSessionsPerKey?: number;
	/**
	 * The URL clients reach this server at. Its origin is the only browser
	 * Origin accepted; unset, every request carrying an Origin is refused.
	 */
	publicURL?: string;
	/**
	 * With OAuth on (Paca's OAUTH_ENABLED), the URL of the protected-resource
	 * metadata (PUBLIC_URL/.well-known/oauth-protected-resource/mcp). A 401
	 * then carries it as `resource_metadata` (RFC 9728 5.1), which is how an
	 * MCP client finds the authorization server. Unset, the header is unchanged.
	 */
	resourceMetadataURL?: string;
	/** How long the API may take to check a key before the caller gets 502. Default 5000. */
	verifyTimeoutMs?: number;
	/** Receives one JSON log line at a time. Default: stderr. */
	log?: (line: string) => void;
}

export type PacaHttpServer = Server & {
	/** Stops accepting connections, ends every session, then resolves. */
	shutdown(): Promise<void>;
};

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

// Until the API has accepted its credential, an initialize request is anonymous
// work: a body to parse and a call to the API. These cap how much of it runs at
// once, in total and for one client address.
const MAX_PENDING_INITS = 32;
const MAX_PENDING_INITS_PER_SOURCE = 8;

/**
 * The remote (Streamable HTTP) mode of the Paca MCP server. Each caller
 * authenticates with their own Paca API key, or an OAuth access token from the
 * API's authorization server, as a Bearer token. Each session gets its own
 * createServer() built from that credential, and the credential is forwarded
 * to the API unchanged, so every API call runs as the caller and the API's
 * permission checks stay the only authority.
 */
export function createHttpServer(options: HttpServerOptions): PacaHttpServer {
	const idleMs = (options.idleSeconds ?? 1800) * 1000;
	const maxPerKey = options.maxSessionsPerKey ?? 10;
	const sessions = new Map<string, Session>();
	// Open plus still-opening sessions per key hash, so concurrent
	// initialize requests can't race past the cap.
	const openPerKey = new Map<string, number>();
	// Initialize requests not yet authenticated, per client address.
	let pendingInits = 0;
	const pendingPerSource = new Map<string, number>();
	const log = options.log ?? ((line: string) => console.error(line));
	const allowedOrigin = options.publicURL
		? new URL(options.publicURL).origin
		: undefined;

	// Log lines carry the request ID, method, path (never the query string),
	// status and latency. No credential is ever passed to log().
	const httpServer = createNodeServer((req, res) => {
		const requestId = randomUUID();
		const started = performance.now();
		const url = parseURL(req.url);
		res.setHeader("X-Request-Id", requestId);
		res.on("close", () => {
			log(
				JSON.stringify({
					msg: "request",
					request_id: requestId,
					method: req.method,
					path: url?.pathname,
					status: res.statusCode,
					duration_ms: Math.round(performance.now() - started),
				}),
			);
		});
		if (!url) return sendError(res, 400, "Bad request URL");
		handle(req, res, url, requestId).catch((error) => {
			log(
				JSON.stringify({
					msg: "request failed",
					request_id: requestId,
					error: error instanceof Error ? error.message : String(error),
				}),
			);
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
	return Object.assign(httpServer, {
		async shutdown() {
			const closed = new Promise((resolve) => httpServer.close(resolve));
			// Ending the sessions ends their SSE streams, which would otherwise
			// hold close() open forever.
			await Promise.all(
				[...sessions.values()].map((session) => session.transport.close()),
			);
			httpServer.closeIdleConnections();
			await closed;
		},
	});

	function authFailed(res: ServerResponse, requestId: string, reason: string) {
		log(JSON.stringify({ msg: "auth failed", request_id: requestId, reason }));
		unauthorized(res, options.resourceMetadataURL);
	}

	function isIdle(session: Session) {
		return session.active === 0 && Date.now() - session.lastSeen > idleMs;
	}

	function release(hash: string) {
		const left = (openPerKey.get(hash) ?? 1) - 1;
		if (left > 0) openPerKey.set(hash, left);
		else openPerKey.delete(hash);
	}

	async function handle(
		req: IncomingMessage,
		res: ServerResponse,
		url: URL,
		requestId: string,
	) {
		if (url.pathname === "/mcp/healthz" && req.method === "GET") {
			res.writeHead(200, { "Content-Type": "application/json" });
			return res.end(JSON.stringify({ status: "ok" }));
		}
		if (url.pathname !== "/mcp") return sendError(res, 404, "Not found");
		// Against DNS rebinding (MCP spec): a browser always sends Origin, so
		// only the configured public origin may call from one.
		const origin = req.headers.origin;
		if (origin !== undefined && origin !== allowedOrigin) {
			return sendError(res, 403, "Origin not allowed");
		}
		// Credentials only travel in the Authorization header: a query string
		// ends up in proxy and access logs, so it is refused and never read.
		if (url.search) {
			return sendError(res, 400, "Query parameters are not accepted");
		}

		const apiKey = bearerToken(req);
		if (!apiKey) return authFailed(res, requestId, "no Bearer credential");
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
		const source = clientAddress(req);
		const fromSource = pendingPerSource.get(source) ?? 0;
		if (
			pendingInits >= MAX_PENDING_INITS ||
			fromSource >= MAX_PENDING_INITS_PER_SOURCE
		) {
			res.setHeader("Retry-After", "1");
			// The body is never read, so the connection cannot be reused.
			res.setHeader("Connection", "close");
			return sendError(res, 429, "Too many sessions are being opened");
		}
		pendingInits++;
		pendingPerSource.set(source, fromSource + 1);
		const timeoutMs = options.verifyTimeoutMs ?? 5000;
		let body: unknown;
		let verdict: Awaited<ReturnType<typeof verifyKey>>;
		try {
			// A body sent too slowly would otherwise hold its slot for minutes.
			const deadline = setTimeout(() => req.destroy(), timeoutMs);
			try {
				body = req.method === "POST" ? await readJson(req) : undefined;
			} finally {
				clearTimeout(deadline);
			}
			if (!isInitializeRequest(body)) {
				return sendError(res, 400, "Expected an initialize request");
			}
			verdict = await verifyKey(options.baseURL, apiKey, timeoutMs);
		} finally {
			pendingInits--;
			const left = (pendingPerSource.get(source) ?? 1) - 1;
			if (left > 0) pendingPerSource.set(source, left);
			else pendingPerSource.delete(source);
		}
		if (verdict === "invalid") {
			return authFailed(res, requestId, "rejected by the API");
		}
		if (verdict === "not-a-user") {
			return sendError(
				res,
				403,
				"This key is not a user's API key; remote mode supports only user API keys for now",
			);
		}
		if (verdict === "unavailable") {
			return sendError(res, 502, "Could not reach the Paca API");
		}

		const hash = keyHash.toString("hex");
		const open = openPerKey.get(hash) ?? 0;
		if (open >= maxPerKey) {
			return sendError(res, 429, "Too many open sessions for this key");
		}
		openPerKey.set(hash, open + 1);
		let slotReleased = false;
		const releaseOnce = () => {
			if (!slotReleased) {
				slotReleased = true;
				release(hash);
			}
		};

		let server: Awaited<ReturnType<typeof createServer>> | undefined;
		let transport: StreamableHTTPServerTransport | undefined;
		let sessionRegistered = false;
		try {
			server = await createServer({
				apiKey,
				baseURL: options.baseURL,
				gatewayURL: options.gatewayURL,
				remote: true,
			});
			const sessionTransport = new StreamableHTTPServerTransport({
				sessionIdGenerator: () => randomUUID(),
				onsessioninitialized: (id) => {
					sessionRegistered = true;
					sessions.set(id, {
						transport: sessionTransport,
						keyHash,
						lastSeen: Date.now(),
						active: 0,
					});
				},
			});
			transport = sessionTransport;
			sessionTransport.onclose = () => {
				if (
					sessionTransport.sessionId &&
					sessions.delete(sessionTransport.sessionId)
				) {
					releaseOnce();
				}
			};
			await server.connect(sessionTransport);
			await sessionTransport.handleRequest(req, res, body);
			// A rejected initialize never opens a session; don't keep its server.
			if (!sessionRegistered) {
				releaseOnce();
				await server.close();
			}
		} catch (error) {
			if (transport?.sessionId) {
				sessions.delete(transport.sessionId);
			}
			if (server) {
				try {
					await server.close();
				} catch {
					// Preserve the original initialization error.
				}
			}
			releaseOnce();
			throw error;
		}
	}
}

/**
 * `paca-mcp serve-http`: starts the remote mode from environment variables.
 * PACA_API_KEY is deliberately not read: every caller brings their own key,
 * and there is no shared instance identity.
 */
export async function serveHttp(
	env: NodeJS.ProcessEnv = process.env,
): Promise<PacaHttpServer> {
	const port = Number(env.PACA_MCP_HTTP_PORT ?? "3100");
	if (!Number.isInteger(port) || port < 0 || port > 65535) {
		throw new Error("PACA_MCP_HTTP_PORT must be a port number");
	}
	const host = env.PACA_MCP_HTTP_HOST || "127.0.0.1";
	const idleSeconds = Number(env.PACA_MCP_SESSION_IDLE_SECONDS ?? "1800");
	if (!Number.isFinite(idleSeconds) || idleSeconds <= 0) {
		throw new Error(
			"PACA_MCP_SESSION_IDLE_SECONDS must be a finite positive number",
		);
	}
	const maxSessionsPerKey = Number(env.PACA_MCP_MAX_SESSIONS_PER_KEY ?? "10");
	if (!Number.isInteger(maxSessionsPerKey) || maxSessionsPerKey < 1) {
		throw new Error(
			"PACA_MCP_MAX_SESSIONS_PER_KEY must be a whole number of 1 or more",
		);
	}
	const resourceMetadataURL = env.PACA_MCP_RESOURCE_METADATA_URL || undefined;
	if (
		resourceMetadataURL !== undefined &&
		!isHeaderSafeHttpURL(resourceMetadataURL)
	) {
		throw new Error(
			"PACA_MCP_RESOURCE_METADATA_URL must be a printable ASCII http(s) URL without quotes, backslashes, or spaces",
		);
	}
	const server = createHttpServer({
		baseURL: env.PACA_API_URL || "http://localhost:8080",
		gatewayURL: env.PACA_GATEWAY_URL || undefined,
		idleSeconds,
		maxSessionsPerKey,
		publicURL: env.PACA_MCP_PUBLIC_URL || undefined,
		resourceMetadataURL,
	});
	await new Promise<void>((resolve, reject) => {
		server.once("error", reject);
		server.listen(port, host, resolve);
	});
	return server;
}

// The value goes inside a quoted header parameter, so allow only visible ASCII
// characters that cannot break out of the quotes or fail Node header validation.
function isHeaderSafeHttpURL(raw: string): boolean {
	for (let i = 0; i < raw.length; i++) {
		const code = raw.charCodeAt(i);
		if (code < 0x21 || code > 0x7e || code === 0x22 || code === 0x5c) {
			return false;
		}
	}
	try {
		return ["http:", "https:"].includes(new URL(raw).protocol);
	} catch {
		return false;
	}
}

function parseURL(raw = "/"): URL | undefined {
	try {
		return new URL(raw, "http://localhost");
	} catch {
		return undefined;
	}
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
 * missing, unknown, revoked or expired key, and 404 for an agent or
 * service-account key, which has no user behind it. Remote mode serves
 * human users only for now (#906).
 */
async function verifyKey(
	baseURL: string,
	apiKey: string,
	timeoutMs: number,
): Promise<"ok" | "invalid" | "not-a-user" | "unavailable"> {
	try {
		const res = await fetch(`${baseURL}/api/v1/users/me`, {
			headers: authHeader(apiKey),
			signal: AbortSignal.timeout(timeoutMs),
		});
		await res.body?.cancel();
		if (res.ok) return "ok";
		if (res.status === 404) return "not-a-user";
		return res.status === 401 || res.status === 403 ? "invalid" : "unavailable";
	} catch {
		return "unavailable";
	}
}

// Where a reverse proxy in front of this server connects from: the same host or
// a private network. BlockList matches IPv4-mapped IPv6 against the IPv4 rules.
const proxyPeers = new BlockList();
proxyPeers.addSubnet("127.0.0.0", 8);
proxyPeers.addSubnet("10.0.0.0", 8);
proxyPeers.addSubnet("172.16.0.0", 12);
proxyPeers.addSubnet("192.168.0.0", 16);
proxyPeers.addSubnet("100.64.0.0", 10);
proxyPeers.addSubnet("169.254.0.0", 16);
proxyPeers.addAddress("::1", "ipv6");
proxyPeers.addSubnet("fc00::", 7, "ipv6");
proxyPeers.addSubnet("fe80::", 10, "ipv6");

/**
 * The address the gateway saw. Caddy sets X-Forwarded-For, replacing what an
 * untrusted client sent, so its last entry is the one to believe. A peer with a
 * public address is a client connecting directly, which could write anything
 * there, so its header is ignored.
 */
export function clientAddress(req: IncomingMessage): string {
	const peer = req.socket.remoteAddress ?? "";
	const family = isIP(peer);
	if (!family || !proxyPeers.check(peer, family === 6 ? "ipv6" : "ipv4")) {
		return peer;
	}
	const header = req.headers["x-forwarded-for"];
	const forwarded = (Array.isArray(header) ? header.join(",") : header)
		?.split(",")
		.pop()
		?.trim();
	return forwarded || peer;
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

function unauthorized(res: ServerResponse, resourceMetadataURL?: string) {
	res.setHeader(
		"WWW-Authenticate",
		resourceMetadataURL
			? `Bearer realm="paca", resource_metadata="${resourceMetadataURL}"`
			: 'Bearer realm="paca"',
	);
	sendError(res, 401, "A Paca API key or OAuth access token is required as a Bearer token");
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
