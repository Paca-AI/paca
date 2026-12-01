import { describe, expect, it } from "vitest";
import {
	blocknoteToMarkdown,
	markdownToBlocknote,
} from "../../utils/converters.js";
import {
	docFileUri,
	fileNameFromUrl,
	guessContentType,
	imageBlocks,
	isLocalTarget,
	localizeImages,
	mapImageUrls,
	parseDocFileUri,
} from "../../utils/doc-files.js";

describe("document file URIs", () => {
	it("builds and parses docfile://project/document/file", () => {
		const uri = docFileUri("p1", "d1", "f1");
		expect(uri).toBe("docfile://p1/d1/f1");
		expect(parseDocFileUri(uri)).toEqual({
			projectId: "p1",
			docId: "d1",
			fileId: "f1",
		});
	});

	it("refuses anything that is not exactly such a URI", () => {
		for (const bad of [
			"https://example.com/a.png",
			"docfile://p1/d1",
			"docfile://p1/d1/f1/extra",
			"docfile://p1//f1",
			"png/P1.png",
			"",
		])
			expect(parseDocFileUri(bad)).toBeNull();
	});
});

describe("isLocalTarget", () => {
	it("takes relative and absolute paths, and a Windows drive", () => {
		for (const local of [
			"png/P1.png",
			"./a.png",
			"../a.png",
			"/tmp/a.png",
			"C:\\img\\a.png",
		])
			expect(isLocalTarget(local)).toBe(true);
	});

	it("leaves URLs of any scheme, and fragments, alone", () => {
		for (const remote of [
			"https://example.com/a.png",
			"http://example.com/a.png",
			"data:image/png;base64,AAAA",
			"docfile://p1/d1/f1",
			"//cdn.example.com/a.png",
			"#section",
			"",
		])
			expect(isLocalTarget(remote)).toBe(false);
	});
});

describe("Markdown images and the converter", () => {
	it("a docfile image line becomes an image block and comes back the same", () => {
		const md = "![alt text](docfile://p/d/f)\n";
		const blocks = markdownToBlocknote(md);
		expect(blocks).toHaveLength(1);
		expect(blocks[0].type).toBe("image");
		expect(blocks[0].props).toMatchObject({
			url: "docfile://p/d/f",
			name: "alt text",
		});
		expect(blocknoteToMarkdown(blocks)).toBe(md);
	});

	it("a local image line keeps its path, which is how push finds it", () => {
		const blocks = markdownToBlocknote("# T\n\n![P1](png/P1.png)\n\ntext\n");
		expect(imageBlocks(blocks).map((b) => b.props.url)).toEqual(["png/P1.png"]);
	});
});

describe("mapImageUrls", () => {
	const blocks = markdownToBlocknote(
		"# T\n\n![a](a.png)\n\ntext\n\n![b](https://example.com/b.png)\n",
	);

	it("returns the array it was given when nothing changes", () => {
		expect(mapImageUrls(blocks, () => undefined)).toBe(blocks);
		expect(mapImageUrls(blocks, (url) => url)).toBe(blocks);
	});

	it("copies only the blocks it changes, nested ones included", () => {
		const nested = [{ type: "paragraph", children: [blocks[1]] }, blocks[2]];
		const out = mapImageUrls(nested, (url) =>
			url === "a.png" ? "docfile://p/d/f" : undefined,
		);
		expect(out).not.toBe(nested);
		expect((out[0] as any).children[0].props.url).toBe("docfile://p/d/f");
		expect(out[1]).toBe(nested[1]);
		// The input is not modified.
		expect(blocks[1].props.url).toBe("a.png");
	});
});

describe("localizeImages", () => {
	const blocks = markdownToBlocknote(
		"![a](docfile://p/d1/f1)\n\n![b](docfile://p/d1/f2)\n\n![c](docfile://p/other/f1)\n",
	);

	it("names a kept image by its path, and only this document's", () => {
		const out = localizeImages(
			blocks,
			{ ".paca-assets/d1/a.png": { file_id: "f1", sha256: "x" } },
			"d1",
		);
		expect(imageBlocks(out).map((b) => b.props.url)).toEqual([
			".paca-assets/d1/a.png",
			"docfile://p/d1/f2",
			"docfile://p/other/f1",
		]);
	});

	it("is the same array when the document keeps no image", () => {
		expect(localizeImages(blocks, undefined, "d1")).toBe(blocks);
		expect(localizeImages(blocks, {}, "d1")).toBe(blocks);
	});
});

describe("file names and types", () => {
	it("reads the file name a presigned URL ends with", () => {
		expect(
			fileNameFromUrl("https://s/b/docs/d/f/My%20File.png?X-Amz-Signature=s"),
		).toBe("My File.png");
		expect(fileNameFromUrl("not a url")).toBe("");
	});

	it("guesses the content type from the extension", () => {
		expect(guessContentType("P1.PNG")).toBe("image/png");
		expect(guessContentType("photo.jpeg")).toBe("image/jpeg");
		expect(guessContentType("anim.gif")).toBe("image/gif");
		expect(guessContentType("pic.webp")).toBe("image/webp");
		expect(guessContentType("logo.svg")).toBe("image/svg+xml");
		expect(guessContentType("README")).toBe("application/octet-stream");
		expect(guessContentType("archive.xyz")).toBe("application/octet-stream");
	});
});
