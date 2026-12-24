// A socket is authenticated by its handshake, so a client that lost its
// connection has to pass that handshake again. A socket.io client remembers the
// session id and the last event it received and presents them when it
// reconnects; that must not bring the old session (identity and rooms) back.

import { type APIRequestContext, expect, test } from "@playwright/test";
import { io, type Socket } from "socket.io-client";
import {
	API_URL,
	authRequest,
	BASE_URL,
	cleanupProjectsByPrefix,
	cleanupUsersByPrefix,
	createProject,
	newRunId,
} from "../helpers/e2e-api";
import {
	allow,
	createMember,
	createTask,
	projectRoleFrom,
} from "../helpers/iam";
import {
	accessTokenOf,
	connectAs,
	mintToken,
	QUIET_MS,
	SOCKET_PATH,
	sleep,
} from "../helpers/realtime";

const PREFIX = "E2E_RTRECOVER_";
const RUN_ID = newRunId();
const name = (label: string) => `${PREFIX}${label}_${RUN_ID}`;

const sockets: Socket[] = [];

async function cleanup(request: APIRequestContext) {
	await cleanupProjectsByPrefix(request, PREFIX);
	await cleanupUsersByPrefix(request, PREFIX);
}

test.beforeEach(async ({ request, context }) => {
	await authRequest(request);
	await cleanup(request);
	await context.clearCookies();
});

test.afterEach(async ({ request }) => {
	for (const socket of sockets.splice(0)) socket.close();
	await authRequest(request);
	await cleanup(request);
});

/** Connects, resolving with the server's refusal message, if any. */
function connect(socket: Socket): Promise<string | undefined> {
	return new Promise((resolve) => {
		const connected = () => done(undefined);
		const refused = (err: Error) => done(err.message);
		function done(message: string | undefined) {
			socket.off("connect", connected);
			socket.off("connect_error", refused);
			resolve(message);
		}
		socket.on("connect", connected);
		socket.on("connect_error", refused);
		socket.connect();
	});
}

test("a dropped connection is not restored without authenticating again", async ({
	request,
	playwright,
}) => {
	await authRequest(request);
	const projectId = await createProject(request, name("p"));
	const role = await projectRoleFrom(
		request,
		projectId,
		name("role"),
		allow(["projects:read", "tasks:read"], [`project/${projectId}/*`]),
	);
	const member = await createMember(
		request,
		playwright,
		projectId,
		name("bob"),
		[role],
	);
	const session = await connectAs(playwright, member.username);
	const token = await accessTokenOf(session.api);
	const taskId = await createTask(request, projectId, name("t"));
	const touch = async () => {
		const response = await request.patch(
			`${API_URL}/projects/${projectId}/tasks/${taskId}`,
			{ data: { title: name(`t_${Math.random().toString(36).slice(2, 7)}`) } },
		);
		expect(response.ok(), await response.text()).toBeTruthy();
	};

	// What the client sends in the next handshake.
	let auth: { token?: string } = { token };
	const socket = io(BASE_URL, {
		path: SOCKET_PATH,
		transports: ["websocket"],
		auth: (send) => send(auth),
		reconnection: false,
		autoConnect: false,
		forceNew: true,
	});
	sockets.push(socket);
	let events = 0;
	socket.on("event", () => events++);

	// Cuts the transport under a socket that has received an event, the state
	// socket.io's connection state recovery restores from.
	const receiveThenDrop = async () => {
		expect(await connect(socket)).toBeUndefined();
		await socket.timeout(10_000).emitWithAck("join", { projectId });
		const before = events;
		await touch();
		await expect.poll(() => events).toBeGreaterThan(before);
		const dropped = new Promise((resolve) =>
			socket.once("disconnect", resolve),
		);
		socket.io.engine.close();
		await dropped;
	};

	await test.step("reconnecting with no token is refused", async () => {
		await receiveThenDrop();
		auth = {};
		expect(await connect(socket)).toBe("missing authentication");
	});

	await test.step("reconnecting with an expired token is refused", async () => {
		auth = { token };
		await receiveThenDrop();
		auth = { token: mintToken(token, -60) };
		expect(await connect(socket)).toBe("invalid or expired token");
	});

	await test.step("reconnecting with a valid token starts with no project rooms", async () => {
		auth = { token };
		await receiveThenDrop();
		expect(await connect(socket)).toBeUndefined();
		expect(socket.recovered).toBeFalsy();
		const before = events;
		await touch();
		await sleep(QUIET_MS);
		expect(events).toBe(before);
		// Joining again, as every client does on connect, resumes delivery.
		await socket.timeout(10_000).emitWithAck("join", { projectId });
		await touch();
		await expect.poll(() => events).toBeGreaterThan(before);
	});
});
