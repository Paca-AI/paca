import { describe, expect, it, vi } from "vitest";
import type { Document } from "@/lib/doc-api";
import { createDocSaver, DocConflictError } from "./doc-save";

const para = (text: string) => ({
	type: "paragraph",
	props: {},
	content: [{ type: "text", text, styles: {} }],
	children: [],
});

type Blocks = unknown[] | null;

/** An in-memory API: PATCH checks If-Match against the stored content hash. */
function fakeServer(initial: Blocks) {
	let n = 0;
	const state = { content: initial, hash: "h0", patches: [] as unknown[] };
	const doc = (): Document =>
		({
			id: "d",
			title: "t",
			content: state.content,
			content_hash: state.hash,
		}) as Document;
	return {
		state,
		doc,
		/** The document as the editor loaded it, before any later write. */
		initial: doc(),
		// A write by someone else (a peer's save or an agent's PATCH).
		write(content: Blocks) {
			state.content = content;
			state.hash = `h${++n}`;
			return state.hash;
		},
		save: vi.fn(async (content: Blocks, ifMatch?: string) => {
			if (ifMatch !== undefined && ifMatch !== state.hash) {
				throw { response: { status: 412 } };
			}
			state.patches.push(content);
			state.content = content;
			state.hash = `h${++n}`;
			return doc();
		}),
		load: vi.fn(async () => doc()),
	};
}

function setup(
	server: ReturnType<typeof fakeServer>,
	over: Partial<Parameters<typeof createDocSaver>[1]> = {},
) {
	const saved: Document[] = [];
	const deps = {
		save: server.save,
		load: server.load,
		editorBlocks: () => undefined as Blocks | undefined,
		isPeerSave: () => false,
		onSaved: (d: Document) => void saved.push(d),
		wait: vi.fn(async () => {}),
		...over,
	};
	return { saver: createDocSaver(server.initial, deps), deps, saved };
}

describe("doc saver: the token", () => {
	it("sends the hash from load as If-Match on the first save", async () => {
		const server = fakeServer([para("a")]);
		const { saver } = setup(server);
		await saver.save([para("ab")]);
		expect(server.save).toHaveBeenCalledWith([para("ab")], "h0");
	});

	it("advances the token after a save", async () => {
		const server = fakeServer([para("a")]);
		const { saver } = setup(server);
		await saver.save([para("ab")]);
		await saver.save([para("abc")]);
		expect(server.save.mock.calls.map((c) => c[1])).toEqual(["h0", "h1"]);
		expect(server.load).not.toHaveBeenCalled();
	});

	it("queues overlapping saves so the second uses the first's token", async () => {
		const server = fakeServer([para("a")]);
		const { saver } = setup(server);
		await Promise.all([saver.save([para("ab")]), saver.save([para("abc")])]);
		expect(server.save.mock.calls.map((c) => c[1])).toEqual(["h0", "h1"]);
		expect(server.state.content).toEqual([para("abc")]);
	});

	it("announces each successful save to the room", async () => {
		const server = fakeServer([para("a")]);
		const { saver, saved } = setup(server);
		await saver.save([para("ab")]);
		expect(saved.map((d) => d.content_hash)).toEqual(["h1"]);
	});

	it("sends no precondition when the API gave no content hash", async () => {
		const server = fakeServer([para("a")]);
		const old = { ...server.initial, content_hash: undefined } as Document;
		const saver = createDocSaver(old, {
			...setup(server).deps,
		});
		await saver.save([para("ab")]);
		expect(server.save).toHaveBeenCalledWith([para("ab")], undefined);
	});

	it("passes a non-412 failure through without reloading", async () => {
		const server = fakeServer([para("a")]);
		server.save.mockRejectedValueOnce({ response: { status: 500 } });
		const { saver } = setup(server);
		await expect(saver.save([para("ab")])).rejects.toMatchObject({
			response: { status: 500 },
		});
		expect(server.load).not.toHaveBeenCalled();
	});
});

describe("doc saver: a 412 from a peer in the room", () => {
	it("recovers silently: adopts the peer's token and saves the room's text", async () => {
		const server = fakeServer([para("a")]);
		const peerHash = server.write([para("a"), para("from peer")]);
		// The room already holds the peer's text plus mine.
		const mine = [para("a"), para("from peer"), para("mine")];
		const { saver, deps } = setup(server, {
			editorBlocks: () => mine,
			isPeerSave: (h) => h === peerHash,
		});
		await saver.save([para("a"), para("mine")]);
		expect(server.state.content).toEqual(mine);
		expect(server.save).toHaveBeenCalledTimes(2);
		expect(deps.wait).not.toHaveBeenCalled();
	});

	it("recovers even when the peer kept typing in a block after saving", async () => {
		const server = fakeServer([para("a")]);
		const peerHash = server.write([para("peer ab")]);
		const mine = [para("peer abc")];
		const { saver } = setup(server, {
			editorBlocks: () => mine,
			isPeerSave: (h) => h === peerHash,
		});
		await saver.save(mine);
		expect(server.state.content).toEqual(mine);
	});

	it("does not loop between two browsers that both keep saving", async () => {
		const server = fakeServer([para("a")]);
		const announced = new Set<string>();
		const room = [para("a"), para("A"), para("B")];
		const a = setup(server, {
			editorBlocks: () => room,
			isPeerSave: (h) => announced.has(h),
			onSaved: (d) => void announced.add(d.content_hash as string),
		});
		const b = setup(server, {
			editorBlocks: () => room,
			isPeerSave: (h) => announced.has(h),
			onSaved: (d) => void announced.add(d.content_hash as string),
		});
		await a.saver.save(room);
		await b.saver.save(room);
		await a.saver.save(room);
		await b.saver.save(room);
		expect(server.save.mock.calls.length).toBeLessThanOrEqual(8);
		expect(server.state.content).toEqual(room);
	});
});

describe("doc saver: a 412 from an outside write", () => {
	it("saves silently when the room already merged the whole outside write", async () => {
		const server = fakeServer([para("a")]);
		server.write([para("a"), para("agent")]);
		const merged = [para("a"), para("agent"), para("mine")];
		const { saver, deps } = setup(server, { editorBlocks: () => merged });
		await saver.save([para("a"), para("mine")]);
		expect(server.state.content).toEqual(merged);
		expect(deps.wait).not.toHaveBeenCalled();
	});

	it("waits for the room's merge before judging, then saves what it holds", async () => {
		const server = fakeServer([para("a")]);
		server.write([para("a"), para("agent")]);
		let waited = false;
		const merged = [para("a"), para("agent"), para("mine")];
		const { saver } = setup(server, {
			editorBlocks: () => (waited ? merged : [para("a"), para("mine")]),
			wait: async () => {
				waited = true;
			},
		});
		await saver.save([para("a"), para("mine")]);
		expect(server.state.content).toEqual(merged);
	});

	it("does not overwrite an outside block the room kept the person's version of", async () => {
		const server = fakeServer([para("title line")]);
		const theirs = [para("agent rewrote this")];
		server.write(theirs);
		const mine = [para("title line, and my typing")];
		const { saver, deps } = setup(server, { editorBlocks: () => mine });
		await expect(saver.save(mine)).rejects.toBeInstanceOf(DocConflictError);
		expect(deps.wait).toHaveBeenCalledTimes(1);
		expect(server.state.content).toEqual(theirs);
		expect(server.state.patches).toEqual([]);
	});

	it("does not silently bring back a block the outside write deleted", async () => {
		const server = fakeServer([para("keep"), para("agent deleted this")]);
		server.write([para("keep")]);
		// The editor never took the deletion in (not merged, or not collaborative).
		const mine = [para("keep"), para("agent deleted this"), para("mine")];
		const { saver } = setup(server, { editorBlocks: () => mine });
		await expect(saver.save(mine)).rejects.toBeInstanceOf(DocConflictError);
		expect(server.state.patches).toEqual([]);
	});

	it("saves silently when the room already merged the outside deletion", async () => {
		const server = fakeServer([para("keep"), para("agent deleted this")]);
		server.write([para("keep")]);
		const merged = [para("keep"), para("mine")];
		const { saver } = setup(server, { editorBlocks: () => merged });
		await saver.save([para("keep"), para("agent deleted this"), para("mine")]);
		expect(server.state.content).toEqual(merged);
	});

	it("keeps the person's text and lets them overwrite on purpose", async () => {
		const server = fakeServer([para("title line")]);
		server.write([para("agent rewrote this")]);
		const mine = [para("title line, and my typing")];
		const { saver } = setup(server, { editorBlocks: () => mine });
		await expect(saver.save(mine)).rejects.toBeInstanceOf(DocConflictError);
		await saver.keepMine(mine);
		expect(server.state.content).toEqual(mine);
		expect(server.save.mock.calls.at(-1)?.[1]).toBe("h1");
	});

	it("shows a conflict again if another write lands before keepMine", async () => {
		const server = fakeServer([para("a")]);
		server.write([para("x")]);
		const { saver } = setup(server, { editorBlocks: () => [para("mine")] });
		server.load.mockImplementationOnce(async () => {
			const d = server.doc();
			server.write([para("y")]);
			return d;
		});
		await expect(saver.keepMine([para("mine")])).rejects.toBeInstanceOf(
			DocConflictError,
		);
		expect(server.state.content).toEqual([para("y")]);
	});

	it("uses the content it was given when the editor is gone", async () => {
		const server = fakeServer([para("a")]);
		server.write([para("agent")]);
		const { saver } = setup(server, { editorBlocks: () => undefined });
		await expect(saver.save([para("a"), para("mine")])).rejects.toBeInstanceOf(
			DocConflictError,
		);
		expect(server.state.patches).toEqual([]);
	});
});

describe("doc saver: bounded retries", () => {
	it("gives up after a few attempts when the document changes every time", async () => {
		const server = fakeServer([para("a")]);
		const mine = [para("a"), para("mine")];
		let n = 0;
		server.save.mockImplementation(async () => {
			server.write([para("a"), para(`peer ${n++}`)]);
			throw { response: { status: 412 } };
		});
		const { saver } = setup(server, {
			editorBlocks: () => mine,
			isPeerSave: () => true,
		});
		await expect(saver.save(mine)).rejects.toBeInstanceOf(DocConflictError);
		expect(server.save.mock.calls.length).toBeLessThanOrEqual(3);
	});
});
