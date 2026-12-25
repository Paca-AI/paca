import { expect, it, vi } from "vitest";

const loaded: string[] = [];
vi.mock("@blocknote/core", async (importOriginal) => {
	loaded.push("@blocknote/core");
	return importOriginal();
});
vi.mock("jsdom", async (importOriginal) => {
	loaded.push("jsdom");
	return importOriginal();
});

it("loads BlockNote and jsdom only when Markdown is converted", async () => {
	await import("../../api/index.js");
	expect(loaded).toEqual([]);

	const { toBlocks } = await import("../../api/markdown.js");
	const blocks = await toBlocks("# Title");
	expect(blocks[0]).toMatchObject({ type: "heading" });
	expect(loaded.sort()).toEqual(["@blocknote/core", "jsdom"]);
});
