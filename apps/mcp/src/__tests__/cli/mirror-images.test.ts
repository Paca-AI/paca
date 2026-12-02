import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { runPull } from "../../cli/pull.js";
import { type PushOptions, runPush } from "../../cli/push.js";
import { docFileUri, imageBlocks } from "../../utils/doc-files.js";
import { docId, fakeDocsServer, storedBlocks } from "./fake-docs-server.js";

const ID = docId(1);
const PNG = (n: number) => Buffer.from([0x89, 0x50, 0x4e, 0x47, n, n, n]);

describe("images in a pull mirror", () => {
	let root: string;
	let mirror: string;
	let lines: string[];
	let server: ReturnType<typeof fakeDocsServer>;
	/** The docfile URI of the image the document starts with. */
	let diagram: string;
	const io = {
		out: (l: string) => lines.push(l),
		err: (l: string) => lines.push(l),
	};
	const output = () => lines.join("\n");
	const pull = (images = false) =>
		runPull(
			{ projectId: "p1", dir: mirror, force: false, images },
			server.client,
			io,
		);
	const push = (file: string, extra: Partial<PushOptions> = {}) =>
		runPush(
			{
				projectId: "p1",
				file,
				lock: false,
				force: false,
				dryRun: false,
				client: "paca-cli",
				...extra,
			},
			server.client as any,
			io,
			{ cwd: root },
		);
	const file = (rel = "Plan.md") => path.join(mirror, rel);
	const read = (rel = "Plan.md") => fs.readFileSync(file(rel), "utf8");
	const state = () =>
		JSON.parse(fs.readFileSync(path.join(mirror, ".paca-sync.json"), "utf8"));
	const stored = () => server.docs.get(ID)?.content as any[];
	const shown = () => imageBlocks(stored()).map((b) => b.props.url as string);
	const upload = async (name: string, data: Buffer) => {
		const f = await server.client.uploadDocFile("p1", ID, {
			fileName: name,
			contentType: "image/png",
			data,
		});
		return docFileUri("p1", ID, f.id);
	};
	const ASSET = `.paca-assets/${ID}/Diagram_1.png`;

	beforeEach(async () => {
		root = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), "paca-mi-")));
		mirror = path.join(root, ".paca", "docs");
		lines = [];
		server = fakeDocsServer();
		server.add(ID, "Plan", []);
		diagram = await upload("Diagram 1.png", PNG(1));
		server.edit(ID, (b) => {
			b.push(...storedBlocks(`# Plan\n\n![Diagram](${diagram})\n\nText.\n`));
		});
		server.client.uploadDocFile.mockClear();
	});
	afterEach(() => fs.rmSync(root, { recursive: true, force: true }));

	it("by default an image stays its docfile URI and nothing is downloaded", async () => {
		expect(await pull()).toBe(0);
		expect(read()).toBe(`# Plan\n\n![Diagram](${diagram})\n\nText.\n`);
		expect(fs.existsSync(path.join(mirror, ".paca-assets"))).toBe(false);
		expect(state().assets).toBeUndefined();
		expect(server.client.downloadDocFile).not.toHaveBeenCalled();
	});

	it("with images, the file is downloaded and the Markdown names it by its local path", async () => {
		expect(await pull(true)).toBe(0);

		expect(read()).toBe(`# Plan\n\n![Diagram](${ASSET})\n\nText.\n`);
		expect(fs.readFileSync(path.join(mirror, ASSET))).toEqual(PNG(1));
		expect(state().assets[ID][ASSET]).toMatchObject({
			file_id: diagram.split("/").pop(),
		});
		expect(state().assets[ID][ASSET].sha256).toHaveLength(64);
		expect(output()).toContain("1 image downloaded");
		// The presigned URL is a credential: it is never printed.
		expect(output()).not.toContain("X-Amz-Signature");
	});

	it("a push right after such a pull is unchanged and uploads nothing", async () => {
		await pull(true);
		lines = [];
		expect(await push(file())).toBe(0);
		expect(lines).toEqual(["unchanged"]);
		expect(server.client.uploadDocFile).not.toHaveBeenCalled();
		expect(server.client.patchDocument).not.toHaveBeenCalled();
	});

	it("pulling again, with or without images, changes nothing", async () => {
		await pull(true);
		const before = { md: read(), state: state() };
		lines = [];
		expect(await pull(true)).toBe(0);
		expect(await pull(false)).toBe(0);
		expect(read()).toBe(before.md);
		expect(state().assets).toEqual(before.state.assets);
		expect(server.client.downloadDocFile).toHaveBeenCalledTimes(1);
	});

	it("an edit pushed from such a mirror sends the image back as its docfile URI", async () => {
		await pull(true);
		const imageBefore = JSON.stringify(
			stored().find((b) => b.type === "image"),
		);
		fs.writeFileSync(file(), read().replace("Text.", "Edited text."));
		lines = [];

		expect(await push(file())).toBe(0);

		expect(shown()).toEqual([diagram]);
		// Untouched blocks keep their stored JSON.
		expect(JSON.stringify(stored().find((b) => b.type === "image"))).toBe(
			imageBefore,
		);
		expect(server.client.uploadDocFile).not.toHaveBeenCalled();
		expect(read()).toContain(`![Diagram](${ASSET})`);
		expect(output()).toContain("(1 block changed)");
	});

	it("a change made in Paca is pulled with the local paths kept", async () => {
		await pull(true);
		const second = await upload("second.png", PNG(2));
		server.edit(ID, (b) => {
			b.push(...storedBlocks(`![Second](${second})\n`));
		});
		lines = [];

		expect(await pull(true)).toBe(0);

		expect(read()).toBe(
			`# Plan\n\n![Diagram](${ASSET})\n\nText.\n\n![Second](.paca-assets/${ID}/second.png)\n`,
		);
		expect(
			fs.readFileSync(path.join(mirror, ".paca-assets", ID, "second.png")),
		).toEqual(PNG(2));
		// The first image was not fetched again.
		expect(server.client.downloadDocFile).toHaveBeenCalledTimes(2);
	});

	it("a renamed document keeps its Markdown and its images", async () => {
		await pull(true);
		(server.docs.get(ID) as { title: string }).title = "Renamed";
		lines = [];
		expect(await pull(true)).toBe(0);
		expect(read("Renamed.md")).toContain(`![Diagram](${ASSET})`);
		expect(fs.existsSync(path.join(mirror, ASSET))).toBe(true);
	});

	it("a document moved to a folder takes its images along", async () => {
		await pull(true);
		(server.docs.get(ID) as { folder_id: string | null }).folder_id = "fold1";
		const feed = await server.client.getChanges("p1", "c1");
		server.client.getChanges.mockResolvedValueOnce({
			...feed,
			folders: [{ id: "fold1", parent_id: null, name: "Specs" }] as never[],
		});
		server.client.downloadDocFile.mockClear();
		lines = [];

		expect(await pull(true)).toBe(0);

		// The Markdown is the same text at its new place, and so is the image.
		expect(read("Specs/Plan.md")).toContain(`![Diagram](${ASSET})`);
		expect(fs.readFileSync(path.join(mirror, "Specs", ASSET))).toEqual(PNG(1));
		expect(fs.existsSync(path.join(mirror, ".paca-assets"))).toBe(false);
		expect(server.client.downloadDocFile).not.toHaveBeenCalled();
	});

	it("the images of a document removed in Paca are removed", async () => {
		await pull(true);
		server.docs.delete(ID);
		// The change feed reports a removed document as a tombstone.
		server.client.getChanges.mockResolvedValueOnce({
			status: "ok",
			cursor: "c-removed",
			reset: false,
			docs: [
				{
					id: ID,
					folder_id: null,
					title: "",
					content_hash: null as unknown as string,
					updated_at: "t",
					deleted: true,
				},
			],
			folders: [],
		});
		lines = [];
		expect(await pull(true)).toBe(0);
		expect(fs.existsSync(file())).toBe(false);
		expect(fs.existsSync(path.join(mirror, ".paca-assets"))).toBe(false);
		expect(state().assets).toBeUndefined();
	});

	describe("an image removed from the document in Paca", () => {
		const SECOND = `.paca-assets/${ID}/second.png`;
		beforeEach(async () => {
			const second = await upload("second.png", PNG(2));
			server.edit(ID, (b) => {
				b.push(...storedBlocks(`![Second](${second})\n`));
			});
			await pull(true);
			server.edit(ID, (b) => {
				b.pop();
			});
			server.client.downloadDocFile.mockClear();
			lines = [];
		});

		it("leaves the mirror: its line, its file and its entry", async () => {
			expect(await pull()).toBe(0);

			expect(read()).toBe(`# Plan\n\n![Diagram](${ASSET})\n\nText.\n`);
			expect(fs.existsSync(path.join(mirror, SECOND))).toBe(false);
			expect(fs.existsSync(path.join(mirror, ASSET))).toBe(true);
			expect(Object.keys(state().assets[ID])).toEqual([ASSET]);
			expect(server.client.downloadDocFile).not.toHaveBeenCalled();
		});

		it("is not fetched again by a later pull", async () => {
			await pull();
			expect(await pull(true)).toBe(0);
			expect(fs.existsSync(path.join(mirror, SECOND))).toBe(false);
			expect(server.client.downloadDocFile).not.toHaveBeenCalled();
		});

		it("keeps a file whose bytes were changed here", async () => {
			fs.writeFileSync(path.join(mirror, SECOND), "retouched");
			expect(await pull()).toBe(0);
			expect(fs.readFileSync(path.join(mirror, SECOND), "utf8")).toBe(
				"retouched",
			);
			expect(Object.keys(state().assets[ID])).toEqual([ASSET]);
		});

		it("a file merged with the change lets the image go", async () => {
			fs.writeFileSync(file(), read().replace("# Plan", "# Plan, edited here"));
			expect(await pull()).toBe(0);
			expect(read()).toBe(
				`# Plan, edited here\n\n![Diagram](${ASSET})\n\nText.\n`,
			);
			expect(fs.existsSync(path.join(mirror, SECOND))).toBe(false);
			expect(Object.keys(state().assets[ID])).toEqual([ASSET]);
		});

		it("a file left conflicted that still names the image keeps it", async () => {
			fs.writeFileSync(
				file(),
				read().replace("![Second]", "![Second, annotated here]"),
			);

			expect(await pull()).toBe(2);

			expect(read()).toContain(`![Second, annotated here](${SECOND})`);
			expect(fs.readFileSync(path.join(mirror, SECOND))).toEqual(PNG(2));
			expect(Object.keys(state().assets[ID]).sort()).toEqual(
				[ASSET, SECOND].sort(),
			);
		});

		it("a new image of the same name does not write over a file changed here", async () => {
			fs.writeFileSync(path.join(mirror, SECOND), "retouched");
			const again = await upload("second.png", PNG(3));
			server.edit(ID, (b) => {
				b.push(...storedBlocks(`![Again](${again})\n`));
			});

			expect(await pull(true)).toBe(0);

			expect(fs.readFileSync(path.join(mirror, SECOND), "utf8")).toBe(
				"retouched",
			);
			const kept = Object.keys(state().assets[ID]).filter((k) => k !== ASSET);
			expect(kept).toHaveLength(1);
			expect(kept[0]).not.toBe(SECOND);
			expect(read()).toContain(`![Again](${kept[0]})`);
			expect(fs.readFileSync(path.join(mirror, kept[0]))).toEqual(PNG(3));
		});

		it("the last image going takes the folder and the state key with it", async () => {
			await pull();
			server.edit(ID, (b) => {
				b.splice(1, 1);
			});
			expect(await pull()).toBe(0);
			expect(read()).toBe("# Plan\n\nText.\n");
			expect(fs.existsSync(path.join(mirror, ".paca-assets"))).toBe(false);
			expect(state().assets).toBeUndefined();
		});
	});

	it("an image file that went missing is downloaded again", async () => {
		await pull(true);
		fs.rmSync(path.join(mirror, ASSET));
		lines = [];
		expect(await pull()).toBe(0);
		expect(fs.readFileSync(path.join(mirror, ASSET))).toEqual(PNG(1));
	});

	describe("push of a mirror file that shows a new local image", () => {
		const NEW = "![New](pics/new.png)";
		beforeEach(async () => {
			await pull();
			fs.mkdirSync(path.join(mirror, "pics"));
			fs.writeFileSync(path.join(mirror, "pics/new.png"), PNG(7));
			fs.writeFileSync(file(), `${read()}\n${NEW}\n`);
			lines = [];
		});

		it("uploads it, shows it in the document, and leaves the file as written", async () => {
			const written = read();
			expect(await push(file())).toBe(0);

			expect(server.client.uploadDocFile).toHaveBeenCalledTimes(1);
			const [first, added] = shown();
			expect(first).toBe(diagram);
			expect(added).toMatch(new RegExp(`^docfile://p1/${ID}/`));
			const f = server.files.get(added.split("/").pop() as string);
			expect(f?.fileName).toBe("new.png");
			expect(Buffer.from(f?.data as Uint8Array)).toEqual(PNG(7));
			expect(read()).toBe(written);
			expect(state().assets[ID]["pics/new.png"].file_id).toBe(f?.id);
			expect(output()).toContain("uploaded 1 image");
		});

		it("is unchanged on the next push and the next pull", async () => {
			await push(file());
			const written = read();
			lines = [];
			expect(await push(file())).toBe(0);
			expect(lines).toEqual(["unchanged"]);
			expect(await pull()).toBe(0);
			expect(read()).toBe(written);
			expect(server.client.uploadDocFile).toHaveBeenCalledTimes(1);
			// The user's own file is never pull's to fetch or remove.
			expect(server.client.downloadDocFile).not.toHaveBeenCalled();
			expect(fs.existsSync(path.join(mirror, "pics/new.png"))).toBe(true);
		});

		it("a dry run names the image and sends nothing", async () => {
			expect(await push(file(), { dryRun: true })).toBe(0);
			expect(output()).toContain(
				"image pics/new.png (7 Bytes): would be uploaded",
			);
			expect(server.client.uploadDocFile).not.toHaveBeenCalled();
			expect(server.client.patchDocument).not.toHaveBeenCalled();
		});

		it("a missing image stops the push before anything is sent", async () => {
			fs.rmSync(path.join(mirror, "pics/new.png"));
			expect(await push(file())).toBe(1);
			expect(output()).toContain("image pics/new.png (line 7)");
			expect(output()).toContain("does not exist");
			expect(server.client.uploadDocFile).not.toHaveBeenCalled();
			expect(server.client.patchDocument).not.toHaveBeenCalled();
			expect(state().assets).toBeUndefined();
		});
	});
});
