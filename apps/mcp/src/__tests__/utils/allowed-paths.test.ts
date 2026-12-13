import { promises as fs } from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { fileSha256, removeRemoteCopy } from "../../cli/state.js";
import {
	assertAllowedPath,
	isInsideRelative,
} from "../../utils/allowed-paths.js";

const dirs: string[] = [];

async function tempDir(): Promise<string> {
	const dir = await fs.mkdtemp(path.join(os.tmpdir(), "paca-allowed-"));
	dirs.push(dir);
	return dir;
}

afterEach(async () => {
	await Promise.all(
		dirs.splice(0).map((d) => fs.rm(d, { recursive: true, force: true })),
	);
});

describe("isInsideRelative", () => {
	it("accepts names that only start with two dots", () => {
		expect(isInsideRelative("")).toBe(true);
		expect(isInsideRelative("..notes.md")).toBe(true);
		expect(isInsideRelative(path.join("docs", "..draft.md"))).toBe(true);
	});

	it("rejects paths that climb out of the base", () => {
		expect(isInsideRelative("..")).toBe(false);
		expect(isInsideRelative(path.join("..", "x.md"))).toBe(false);
		expect(isInsideRelative(path.resolve("/abs"))).toBe(false);
	});
});

describe("assertAllowedPath", () => {
	it("allows a file whose name starts with two dots in an allowed folder", async () => {
		// Directly in an allowed root, so the relative path is "..notes.md".
		await expect(
			assertAllowedPath(path.join(os.tmpdir(), "..notes.md"), "File"),
		).resolves.toBeUndefined();
	});

	it("still refuses a path outside the allowed folders", async () => {
		await expect(
			assertAllowedPath(
				path.join(path.parse(os.tmpdir()).root, "etc", "passwd"),
				"File",
			),
		).rejects.toThrow(/outside the folders/);
	});
});

describe("removeRemoteCopy", () => {
	it("removes an unedited remote copy whose name starts with two dots", async () => {
		const root = await tempDir();
		const file = path.join(root, "..notes.remote.md");
		await fs.writeFile(file, "paca version\n");
		const sha256 = (await fileSha256(file)) as string;
		await removeRemoteCopy(root, { file: "..notes.remote.md", sha256 });
		await expect(fs.stat(file)).rejects.toThrow();
	});
});
