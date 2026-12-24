import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import type { AddressInfo } from "node:net";
import pino from "pino";
import { AccessDecider } from "./access.ts";
import { loadConfig } from "./config.ts";
import { createSocketServer, type SocketServer } from "./server.ts";

// Stands in for services/api: every token it is shown is a valid one.
const api = Bun.serve({
	port: 0,
	fetch: () => Response.json({ success: true, data: { permissions: [] } }),
});
const token = `h.${Buffer.from(JSON.stringify({ sub: "u1", username: "u", role: "USER" })).toString("base64url")}.s`;

let server: SocketServer;
let host: string;

beforeAll(async () => {
	process.env.API_URL = `http://localhost:${api.port}`;
	process.env.REDIS_URL = "redis://unused";
	process.env.CORS_ORIGINS = "https://paca.example.com/";
	const logger = pino({ level: "silent" });
	const config = loadConfig();
	server = createSocketServer(config, logger, new AccessDecider(config.apiUrl));
	await new Promise<void>((r) => server.httpServer.listen(0, r));
	host = `localhost:${(server.httpServer.address() as AddressInfo).port}`;
});

afterAll(async () => {
	server.resyncer.stop();
	server.expiry.stop();
	server.collab.close();
	void server.io.close();
	api.stop(true);
});

// handshake opens a raw WebSocket with the given headers (what a browser sends
// is not up to the page's script) and returns the server's answer to the
// Socket.IO connect packet: "40…" connected, "44…" refused.
function handshake(
	headers: Record<string, string>,
	auth?: { token: string },
): Promise<string> {
	const ws = new WebSocket(
		`ws://${host}/socket.io/?EIO=4&transport=websocket`,
		{
			headers,
		} as unknown as string[],
	);
	return new Promise((resolve, reject) => {
		ws.onerror = () => reject(new Error("websocket error"));
		ws.onmessage = ({ data }) => {
			const packet = String(data);
			if (packet.startsWith("0")) {
				ws.send(`40${auth ? JSON.stringify(auth) : ""}`);
			} else if (packet.startsWith("4")) {
				ws.close();
				resolve(packet);
			}
		};
	});
}

const cookie = `access_token=${token}`;

describe("handshake origin check", () => {
	test.each([
		["another site", "https://evil.example"],
		["a sandboxed frame", "null"],
		["another port of the same host", "http://localhost:30001"],
	])("refuses the cookie from %s", async (_, origin) => {
		const answer = await handshake({ cookie, origin });
		expect(answer).toStartWith("44");
		expect(answer).toContain("origin not allowed");
	});

	test("accepts the cookie from the server's own host", async () => {
		expect(await handshake({ cookie, origin: `http://${host}` })).toStartWith(
			"40",
		);
	});

	test("accepts the cookie from an origin in CORS_ORIGINS", async () => {
		expect(
			await handshake({ cookie, origin: "https://paca.example.com" }),
		).toStartWith("40");
	});

	test("accepts the cookie when no Origin is sent (not a browser page)", async () => {
		expect(await handshake({ cookie })).toStartWith("40");
	});

	test("accepts a token the client sends itself, from any origin", async () => {
		expect(
			await handshake({ origin: "chrome-extension://abc" }, { token }),
		).toStartWith("40");
	});
});
