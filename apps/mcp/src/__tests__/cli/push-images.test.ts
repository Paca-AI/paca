import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { type PushOptions, runPush } from "../../cli/push.js";
import { imageBlocks, parseDocFileUri } from "../../utils/doc-files.js";
import { fakeDocsServer } from "./fake-docs-server.js";

function git(cwd: string, ...args: string[]) {
	return execFileSync("git", args, {
		cwd,
		encoding: "utf8",
		env: {
			...process.env,
			GIT_AUTHOR_NAME: "t",
			GIT_AUTHOR_EMAIL: "t@example.com",
			GIT_COMMITTER_NAME: "t",
			GIT_COMMITTER_EMAIL: "t@example.com",
			GIT_CONFIG_GLOBAL: "/dev/null",
			GIT_CONFIG_NOSYSTEM: "1",
		},
	}).trim();
}

const PNG = (n: number) => Buffer.from([0x89, 0x50, 0x4e, 0x47, n, n, n]);

const INDEX = [
	"# Wireframes",
	"![P1](png/P1.png)",
	"Some text.",
	"![P2](png/P2.png)",
	"![remote](https://example.com/logo.png)",
].join("\n\n");

describe("push of a repository file that shows local images", () => {
	let root: string;
	let lines: string[];
	let server: ReturnType<typeof fakeDocsServer>;
	const io = {
		out: (l: string) => lines.push(l),
		err: (l: string) => lines.push(l),
	};
	const output = () => lines.join("\n");
	const push = (extra: Partial<PushOptions> = {}) =>
		runPush(
			{
				projectId: "p1",
				file: "docs/wireframes/index.md",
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
	const write = (rel: string, data: string | Buffer) => {
		fs.mkdirSync(path.dirname(path.join(root, rel)), { recursive: true });
		fs.writeFileSync(path.join(root, rel), data);
	};
	const state = () =>
		JSON.parse(fs.readFileSync(path.join(root, ".paca/push.json"), "utf8"))[
			"docs/wireframes/index.md"
		];
	const doc = () => [...server.docs.values()][0];
	/** The image targets the stored document shows, in order. */
	const shown = () =>
		imageBlocks(doc().content).map((b) => b.props.url as string);

	beforeEach(() => {
		root = fs.realpathSync(
			fs.mkdtempSync(path.join(os.tmpdir(), "paca-push-img-")),
		);
		lines = [];
		server = fakeDocsServer();
		git(root, "init", "-q");
		git(root, "remote", "add", "origin", "git@github.com:Acme/widgets.git");
		write("docs/wireframes/index.md", `${INDEX}\n`);
		write("docs/wireframes/png/P1.png", PNG(1));
		write("docs/wireframes/png/P2.png", PNG(2));
		git(root, "add", ".");
		git(root, "commit", "-q", "-m", "Add the wireframes");
	});
	afterEach(() => fs.rmSync(root, { recursive: true, force: true }));

	it("a new document is written, gets its images, and is written again with them", async () => {
		expect(await push()).toBe(0);

		// Two writes: the document has to exist before a file can belong to it.
		expect(server.client.putByPath).toHaveBeenCalledTimes(2);
		expect(server.client.uploadDocFile).toHaveBeenCalledTimes(2);
		// First without the local images (a line of text stands for each).
		const versions = server.snapshots.get(doc().id) as { content: any[] }[];
		const first = versions[versions.length - 2].content;
		expect(imageBlocks(first).map((b) => b.props.url)).toEqual([
			"https://example.com/logo.png",
		]);
		expect(JSON.stringify(first)).toContain("[image: P1]");
		// The second write must not overwrite a change made in between.
		const second = server.client.putByPath.mock.calls[1];
		expect(second[2]?.ifMatch).toBeTruthy();

		const [p1, p2, remote] = shown();
		expect(remote).toBe("https://example.com/logo.png");
		for (const [uri, bytes, name] of [
			[p1, PNG(1), "P1.png"],
			[p2, PNG(2), "P2.png"],
		] as const) {
			const ref = parseDocFileUri(uri);
			expect(ref).toMatchObject({ projectId: "p1", docId: doc().id });
			const file = server.files.get(ref?.fileId as string);
			expect(file?.fileName).toBe(name);
			expect(file?.contentType).toBe("image/png");
			expect(Buffer.from(file?.data as Uint8Array)).toEqual(bytes);
		}
		expect(Object.keys(state().images).sort()).toEqual([
			"docs/wireframes/png/P1.png",
			"docs/wireframes/png/P2.png",
		]);
		expect(output()).toContain("created Plans/index");
		expect(output()).toContain("images: 2 uploaded");
	});

	it("never rewrites the Markdown file", async () => {
		await push();
		expect(
			fs.readFileSync(path.join(root, "docs/wireframes/index.md"), "utf8"),
		).toBe(`${INDEX}\n`);
	});

	it("pushing again unchanged uploads nothing and writes nothing", async () => {
		await push();
		const before = doc().hash;
		lines = [];
		expect(await push()).toBe(0);
		expect(lines).toEqual(["unchanged"]);
		expect(server.client.uploadDocFile).toHaveBeenCalledTimes(2);
		expect(server.client.putByPath).toHaveBeenCalledTimes(2);
		expect(doc().hash).toBe(before);
	});

	it("an image whose bytes changed is uploaded again, the other is reused", async () => {
		await push();
		const [, p2Before] = shown();
		write("docs/wireframes/png/P1.png", PNG(9));
		lines = [];

		expect(await push()).toBe(0);

		expect(server.client.uploadDocFile).toHaveBeenCalledTimes(3);
		// One write this time: the document is known.
		expect(server.client.putByPath).toHaveBeenCalledTimes(3);
		const [p1, p2] = shown();
		expect(p2).toBe(p2Before);
		const file = server.files.get(parseDocFileUri(p1)?.fileId as string);
		expect(Buffer.from(file?.data as Uint8Array)).toEqual(PNG(9));
		expect(output()).toContain("images: 1 uploaded, 1 already in Paca");
	});

	it("a text edit with the same images uploads nothing", async () => {
		await push();
		write("docs/wireframes/index.md", `${INDEX}\n\nMore text.\n`);
		expect(await push()).toBe(0);
		expect(server.client.uploadDocFile).toHaveBeenCalledTimes(2);
		expect(output()).toContain("images: 0 uploaded, 2 already in Paca");
	});

	it("a missing image is an error that names the file and line, before anything is written", async () => {
		fs.rmSync(path.join(root, "docs/wireframes/png/P2.png"));
		expect(await push()).toBe(1);
		expect(output()).toContain("image png/P2.png (line 7)");
		expect(output()).toContain("does not exist");
		expect(server.client.putByPath).not.toHaveBeenCalled();
		expect(server.client.uploadDocFile).not.toHaveBeenCalled();
		expect(fs.existsSync(path.join(root, ".paca/push.json"))).toBe(false);
	});

	it("an empty image is refused", async () => {
		write("docs/wireframes/png/P1.png", Buffer.alloc(0));
		expect(await push()).toBe(1);
		expect(output()).toContain("the file is empty");
		expect(server.client.putByPath).not.toHaveBeenCalled();
	});

	it("an image outside the folders the server may read is refused", async () => {
		const outside = path.join(
			path.parse(root).root,
			"paca-not-allowed",
			"x.png",
		);
		write("docs/wireframes/index.md", `![x](${outside})\n`);
		expect(await push()).toBe(1);
		expect(output()).toContain("is outside the folders");
		expect(server.client.putByPath).not.toHaveBeenCalled();
		expect(server.client.uploadDocFile).not.toHaveBeenCalled();
	});

	it("http and docfile targets are left as they are", async () => {
		write(
			"docs/wireframes/index.md",
			"![a](https://example.com/a.png)\n\n![b](docfile://p1/d1/f1)\n",
		);
		expect(await push()).toBe(0);
		expect(server.client.uploadDocFile).not.toHaveBeenCalled();
		expect(server.client.putByPath).toHaveBeenCalledTimes(1);
		expect(shown()).toEqual([
			"https://example.com/a.png",
			"docfile://p1/d1/f1",
		]);
		expect(state().images).toBeUndefined();
	});

	it("a dry run lists what would be uploaded and sends nothing", async () => {
		expect(await push({ dryRun: true })).toBe(0);
		expect(output()).toContain(
			"image docs/wireframes/png/P1.png (7 Bytes): would be uploaded",
		);
		expect(server.client.putByPath).not.toHaveBeenCalled();
		expect(server.client.uploadDocFile).not.toHaveBeenCalled();

		await push();
		write("docs/wireframes/png/P2.png", PNG(8));
		lines = [];
		expect(await push({ dryRun: true })).toBe(0);
		expect(output()).toContain(
			"image docs/wireframes/png/P1.png (7 Bytes): already uploaded, reused",
		);
		expect(output()).toContain(
			"image docs/wireframes/png/P2.png (7 Bytes): would be uploaded",
		);
		expect(server.client.uploadDocFile).toHaveBeenCalledTimes(2);
	});

	it("an image the file no longer shows is kept, and deleted only when asked", async () => {
		await push();
		const [, p2] = shown();
		const p2File = parseDocFileUri(p2)?.fileId as string;
		write("docs/wireframes/index.md", "# Wireframes\n\n![P1](png/P1.png)\n");
		lines = [];

		expect(await push()).toBe(0);
		expect(server.files.has(p2File)).toBe(true);
		expect(output()).toContain("left in Paca (docs/wireframes/png/P2.png)");
		expect(state().images["docs/wireframes/png/P2.png"]).toBeDefined();

		// Without the flag the file is as pushed: nothing to do.
		lines = [];
		expect(await push()).toBe(0);
		expect(lines).toEqual(["unchanged"]);

		// With it, the image is deleted even though the file did not change.
		lines = [];
		expect(await push({ pruneImages: true })).toBe(0);
		expect(server.files.has(p2File)).toBe(false);
		expect(output()).toContain("deleted 1 image");
		expect(state().images["docs/wireframes/png/P2.png"]).toBeUndefined();
		expect(Object.keys(state().images)).toEqual(["docs/wireframes/png/P1.png"]);
	});

	it("a file that stops showing any image still reports the ones left in Paca", async () => {
		await push();
		write("docs/wireframes/index.md", "# Wireframes\n\nNo images now.\n");
		lines = [];
		expect(await push()).toBe(0);
		expect(output()).toContain("2 images uploaded before are no longer in");
		expect(Object.keys(state().images)).toHaveLength(2);
		expect(server.files.size).toBe(2);
	});

	it("a document that is gone is a conflict, and --force puts it back with its images", async () => {
		await push();
		server.docs.clear();
		write("docs/wireframes/index.md", `${INDEX}\n\nEdited.\n`);
		lines = [];

		expect(await push()).toBe(2);
		expect(output()).toContain("is gone or was moved since the last push");

		lines = [];
		expect(await push({ force: true })).toBe(0);
		const [p1, p2] = shown();
		for (const uri of [p1, p2]) {
			const ref = parseDocFileUri(uri);
			expect(ref?.docId).toBe(doc().id);
			expect(server.files.get(ref?.fileId as string)?.docId).toBe(doc().id);
		}
	});

	it("old state without images keeps working", async () => {
		write("docs/wireframes/index.md", "# Plain\n\ntext\n");
		await push();
		expect(state().images).toBeUndefined();
		lines = [];
		expect(await push()).toBe(0);
		expect(lines).toEqual(["unchanged"]);

		// The file starts showing an image: the recorded document gets it.
		write("docs/wireframes/index.md", "# Plain\n\n![P1](png/P1.png)\n");
		lines = [];
		expect(await push()).toBe(0);
		expect(server.client.uploadDocFile).toHaveBeenCalledTimes(1);
		expect(server.client.putByPath).toHaveBeenCalledTimes(2);
		expect(parseDocFileUri(shown()[0])?.docId).toBe(doc().id);
	});
});
