// spec: features/realtime/collab-access.feature
// seed: tests/seed.spec.ts
//
// What the collaborative-editing relay must refuse, checked with plain
// socket.io clients: a crafted client is not bound by what the web app's
// editor would do.

import { type APIRequestContext, expect, test } from "@playwright/test";
import * as Y from "yjs";
import {
	API_URL,
	createProject,
	createUserWithProjectPermissions,
} from "../helpers/e2e-api";
import { createTask } from "../helpers/iam";
import { loginContext } from "../helpers/profile-users";
import {
	connectAs,
	cookieHeaderOf,
	Probe,
	QUIET_MS,
	sleep,
	track,
} from "../helpers/realtime";
import { blocks, data, useSyncScaffold } from "../helpers/sync";

const { name } = useSyncScaffold("E2E_COLLABSEC_");

const EDITOR = {
	"docs:read": true,
	"docs:write": true,
	"tasks:read": true,
	"tasks:write": true,
} as const;

interface Room {
	projectId: string;
	kind: "doc" | "task";
	id: string;
}

type JoinAck = { ok: boolean; seed?: boolean; reason?: string };

const join = (probe: Probe, room: Room): Promise<JoinAck> =>
	probe.socket.timeout(10_000).emitWithAck("collab:join", { ...room });

/** A document update that adds one block of text. */
function textUpdate(text: string): Uint8Array {
	const doc = new Y.Doc();
	const el = new Y.XmlElement("blockContainer");
	const content = new Y.XmlText();
	content.insert(0, text);
	el.insert(0, [content]);
	doc.getXmlFragment("document-store").insert(0, [el]);
	return Y.encodeStateAsUpdate(doc);
}

/** y-protocols' awareness update for one client: count, id, clock, state. */
function awarenessUpdate(clientId: number, state: object): Uint8Array {
	const out: number[] = [];
	const uint = (n: number) => {
		for (; n > 0x7f; n = Math.floor(n / 128)) out.push(0x80 | (n % 128));
		out.push(n);
	};
	const json = Buffer.from(JSON.stringify(state));
	uint(1);
	uint(clientId);
	uint(1);
	uint(json.length);
	return Buffer.concat([Buffer.from(out), json]);
}

/** Records what `probe` receives under `event`. */
function record(probe: Probe, event: string): unknown[] {
	const seen: unknown[] = [];
	probe.socket.on(event, (m: unknown) => seen.push(m));
	return seen;
}

async function project(
	request: APIRequestContext,
	playwright: Parameters<typeof createUserWithProjectPermissions>[1],
) {
	const projectId = await createProject(request, name("p"));
	for (const who of ["ann", "bob"]) {
		await createUserWithProjectPermissions(request, playwright, {
			projectId,
			username: name(who),
			roleName: name(`role_${who}`),
			permissions: EDITOR,
		});
	}
	return { projectId, ann: name("ann"), bob: name("bob") };
}

async function managedCopy(
	request: APIRequestContext,
	projectId: string,
	lock: boolean,
): Promise<Room> {
	const doc = await data<{ id: string }>(
		await request.put(`${API_URL}/projects/${projectId}/docs/by-path`, {
			data: {
				path: "plan.md",
				content: blocks("Pushed text"),
				source: {
					repository: "github.com/acme/app",
					path: "plan.md",
					commit: "0123456789abcdef",
				},
				lock,
			},
		}),
	);
	return { projectId, kind: "doc", id: doc.id };
}

const setLock = async (
	request: APIRequestContext,
	room: Room,
	locked: boolean,
) =>
	data(
		await request.patch(
			`${API_URL}/projects/${room.projectId}/docs/${room.id}`,
			{ data: { source_locked: locked } },
		),
	);

test("a locked managed copy has no editing room", async ({
	request,
	playwright,
}) => {
	const { projectId, ann } = await project(request, playwright);
	const room = await managedCopy(request, projectId, true);
	const { probe } = await connectAs(playwright, ann);

	expect(await join(probe, room)).toEqual({ ok: false, reason: "locked" });
});

test("locking a copy closes its editing room", async ({
	request,
	playwright,
}) => {
	const { projectId, ann, bob } = await project(request, playwright);
	const room = await managedCopy(request, projectId, false);
	const a = (await connectAs(playwright, ann)).probe;
	const b = (await connectAs(playwright, bob)).probe;
	const updates = record(b, "collab:update");
	const removedA = record(a, "collab:locked");
	const removedB = record(b, "collab:locked");

	expect((await join(a, room)).ok).toBe(true);
	expect((await join(b, room)).ok).toBe(true);
	a.socket.emit("collab:update", { room, update: textUpdate("before") });
	await expect.poll(() => updates.length).toBe(1);

	await setLock(request, room, true);
	await expect.poll(() => removedA.length).toBe(1);
	await expect.poll(() => removedB.length).toBe(1);

	a.socket.emit("collab:update", { room, update: textUpdate("after") });
	await sleep(QUIET_MS);
	expect(updates).toHaveLength(1);
	expect(await join(a, room)).toEqual({ ok: false, reason: "locked" });

	await setLock(request, room, false);
	// A fresh room: the next editor is told to write the stored content.
	await expect.poll(async () => (await join(a, room)).seed).toBe(true);
});

test("a signed-out session is disconnected from its editing room", async ({
	request,
	playwright,
}) => {
	// The server may answer from its cache for up to 30 s after the sign-out.
	test.setTimeout(120_000);
	const { projectId, ann, bob } = await project(request, playwright);
	const task = await createTask(request, projectId, name("t"));
	const room: Room = { projectId, kind: "task", id: task };

	// The session that stays connects first: its token, still good, must not
	// vouch for the other one.
	const laptop = await connectAs(playwright, ann, projectId);
	const phone = await connectAs(playwright, ann, projectId);
	const peer = (await connectAs(playwright, bob)).probe;
	const updates = record(peer, "collab:update");

	expect((await join(phone.probe, room)).ok).toBe(true);
	expect((await join(peer, room)).ok).toBe(true);

	await data(await laptop.api.delete(`${API_URL}/users/me/sessions`));

	await expect
		.poll(
			() => {
				phone.probe.socket.emit("collab:update", {
					room,
					update: textUpdate("from a dead session"),
				});
				return phone.probe.connected;
			},
			{ timeout: 80_000, intervals: [2_000] },
		)
		.toBe(false);
	expect(phone.probe.disconnects[0]?.reason).toBe("io server disconnect");

	await sleep(QUIET_MS);
	const relayed = updates.length;
	phone.probe.socket.emit("collab:update", {
		room,
		update: textUpdate("after the disconnect"),
	});
	await sleep(QUIET_MS);
	expect(updates).toHaveLength(relayed);
	expect(laptop.probe.connected).toBe(true);
});

test("one editor announces only a few cursors", async ({
	request,
	playwright,
}) => {
	const { projectId, ann, bob } = await project(request, playwright);
	const task = await createTask(request, projectId, name("t"));
	const room: Room = { projectId, kind: "task", id: task };
	const api = await loginContext(playwright, ann);
	track({ close: () => api.dispose() });
	const a = track(await Probe.connect({ cookie: await cookieHeaderOf(api) }));
	const b = (await connectAs(playwright, bob)).probe;
	const cursors = record(b, "collab:awareness");
	expect((await join(a, room)).ok).toBe(true);
	expect((await join(b, room)).ok).toBe(true);

	const announce = (clientId: number, state: object) =>
		a.socket.emit("collab:awareness", {
			room,
			update: awarenessUpdate(clientId, state),
		});
	announce(1, { pad: "x".repeat(20_000) });
	for (let id = 2; id <= 41; id++) announce(id, { n: id });

	await expect.poll(() => cursors.length).toBeGreaterThan(0);
	await sleep(QUIET_MS);
	expect(cursors).toHaveLength(4);
});
