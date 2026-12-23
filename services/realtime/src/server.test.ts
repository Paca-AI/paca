import { afterAll, beforeAll, describe, expect, it } from "bun:test";
import type { AddressInfo } from "node:net";
import type { Logger } from "pino";

import type { AccessDecider } from "./access.ts";
import type { Config } from "./config.ts";
import { createSocketServer, type SocketServer } from "./server.ts";

// The handshake is where a socket is authenticated, so every connection must go
// through it: including a client that presents the session id (pid) and packet
// offset of an earlier connection, as Socket.IO's connection state recovery
// does. The client here speaks the protocol by hand, so it can send exactly
// those.

const revoked = new Set<string>();
let api: ReturnType<typeof Bun.serve>;
let server: SocketServer;
let url: string;

const silent = {
	warn() {},
	info() {},
	debug() {},
	error() {},
} as unknown as Logger;

function jwt(sub: string): string {
	const part = (v: object) =>
		Buffer.from(JSON.stringify(v)).toString("base64url");
	return `${part({ alg: "none" })}.${part({ sub, username: sub, role: "USER" })}.sig`;
}

beforeAll(async () => {
	api = Bun.serve({
		port: 0,
		fetch(req) {
			const token = req.headers.get("authorization")?.slice("Bearer ".length);
			if (!token || revoked.has(token))
				return new Response(null, { status: 401 });
			return Response.json({ data: { permissions: [] } });
		},
	});
	server = createSocketServer(
		{
			apiUrl: `http://localhost:${api.port}`,
			cors: { origins: [] },
			syncEnabled: false,
		} as unknown as Config,
		silent,
		{} as AccessDecider,
	);
	await new Promise<void>((resolve) => server.httpServer.listen(0, resolve));
	const { port } = server.httpServer.address() as AddressInfo;
	url = `ws://localhost:${port}/socket.io/?EIO=4&transport=websocket`;
});

afterAll(async () => {
	server.resyncer.stop();
	server.expiry.stop();
	server.collab.close();
	// Not awaited: under Bun the HTTP server's close callback may never fire.
	server.io.disconnectSockets(true);
	void server.io.close();
	api.stop(true);
});

// open connects and sends the namespace CONNECT packet with `auth`, resolving
// with the server's answer: CONNECT ("40") or CONNECT_ERROR ("44").
async function open(auth: object) {
	const ws = new WebSocket(url);
	const packets: string[] = [];
	let notify = () => {};
	ws.onmessage = ({ data }) => {
		const packet = String(data);
		if (packet.startsWith("0")) ws.send(`40${JSON.stringify(auth)}`);
		else packets.push(packet);
		notify();
	};
	async function next(prefix: string[]): Promise<string> {
		for (;;) {
			const found = packets.find((p) => prefix.some((x) => p.startsWith(x)));
			if (found) return found;
			await new Promise<void>((resolve) => {
				notify = resolve;
			});
		}
	}
	const answer = await next(["40", "44"]);
	const body = JSON.parse(answer.slice(2)) as {
		sid?: string;
		pid?: string;
		message?: string;
	};
	return { ws, next, connected: answer.startsWith("40"), ...body };
}

// dropped connects an account, has it receive one room event, and cuts the
// transport: all a client needs to ask for its session back.
async function dropped(userId: string) {
	const token = jwt(userId);
	const first = await open({ token });
	expect(first.connected).toBe(true);
	server.io.to(`user:${userId}:notifications`).emit("notification", {});
	const event = JSON.parse((await first.next(["42"])).slice(2)) as unknown[];
	// With recovery on, the server appends the packet's offset to the event.
	const offset = typeof event.at(-1) === "string" ? event.at(-1) : "0";

	const gone = new Promise<void>((resolve) => {
		server.io.sockets.sockets
			.get(first.sid as string)
			?.once("disconnect", () => resolve());
	});
	first.ws.close();
	await gone;
	return { token, sid: first.sid, pid: first.pid ?? "unknown", offset };
}

const socketsOf = (userId: string) => [
	...(server.io.sockets.adapter.rooms.get(`user:${userId}:notifications`) ??
		[]),
];

describe("reconnecting with an earlier session", () => {
	it("is refused without a token", async () => {
		const { pid, offset } = await dropped("u-anonymous");
		const again = await open({ pid, offset });
		expect(again.connected).toBe(false);
		expect(again.message).toBe("missing authentication");
		expect(socketsOf("u-anonymous")).toEqual([]);
		again.ws.close();
	});

	it("is refused once the token is revoked", async () => {
		const { token, pid, offset } = await dropped("u-revoked");
		revoked.add(token);
		const again = await open({ token, pid, offset });
		expect(again.connected).toBe(false);
		expect(again.message).toBe("invalid or expired token");
		expect(socketsOf("u-revoked")).toEqual([]);
		again.ws.close();
	});

	// Two connections restored from one session would share a socket id: the
	// server's socket list holds only one of them, so the other can be neither
	// re-synced nor disconnected.
	it("gives every connection its own socket, which the server can evict", async () => {
		const { token, sid, pid, offset } = await dropped("u-twice");
		const a = await open({ token, pid, offset });
		const b = await open({ token, pid, offset });
		expect(new Set([sid, a.sid, b.sid]).size).toBe(3);
		for (const client of [a, b]) {
			expect(server.io.sockets.sockets.has(client.sid as string)).toBe(true);
		}
		a.ws.close();
		b.ws.close();
	});
});
