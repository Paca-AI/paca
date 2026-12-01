import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { FileTooLargeError } from "../../api/doc-client.js";
import {
	DOC_FILE_TOOL_NAMES,
	getDocFileTools,
	handleDocFileTool,
} from "../../tools/doc-file-tools.js";
import { imageBlocks } from "../../utils/doc-files.js";

const PNG = Buffer.from([0x89, 0x50, 0x4e, 0x47, 1, 2, 3]);

function makeClient(overrides: Record<string, any> = {}) {
	return {
		getByPath: vi.fn().mockResolvedValue({
			status: "found",
			doc: { id: "doc-by-path" },
		}),
		uploadDocFile: vi.fn().mockImplementation(async (_p, _d, input) => ({
			id: "file-1",
			file_name: input.fileName,
			content_type: input.contentType,
			file_size: input.data.byteLength,
			created_at: "",
		})),
		batchGet: vi.fn().mockResolvedValue({
			status: "ok",
			items: [
				{
					id: "d1",
					content: [{ type: "paragraph", content: [] }],
					content_hash: "h1",
				},
			],
		}),
		patchDocument: vi.fn().mockResolvedValue({ doc: {} }),
		downloadDocFile: vi.fn().mockResolvedValue({
			data: new Uint8Array(PNG),
			contentType: "image/png",
			fileName: "P1.png",
		}),
		deleteDocFile: vi.fn().mockResolvedValue(undefined),
		...overrides,
	} as any;
}

describe("document file tools", () => {
	let dir: string;
	let image: string;
	const text = (res: any) => res.content[0].text as string;

	beforeEach(() => {
		dir = fs.mkdtempSync(path.join(os.tmpdir(), "paca-docfile-"));
		image = path.join(dir, "P1.png");
		fs.writeFileSync(image, PNG);
	});
	afterEach(() => fs.rmSync(dir, { recursive: true, force: true }));

	it("lists upload, read and delete", () => {
		const names = getDocFileTools().map((t) => t.name);
		expect(names).toEqual([
			"upload_doc_file",
			"read_doc_file",
			"delete_doc_file",
		]);
		expect(new Set(names)).toEqual(DOC_FILE_TOOL_NAMES);
		const upload = getDocFileTools()[0].description as string;
		expect(upload).toContain(
			"put this Markdown line in it with write_doc, edit_doc or push_docs",
		);
		expect(upload).toContain("the URI only works inside it");
	});

	describe("upload_doc_file", () => {
		it("uploads by docId and returns the URI and a ready Markdown line", async () => {
			const client = makeClient();
			const res = await handleDocFileTool(
				"upload_doc_file",
				{ projectId: "p1", docId: "d1", filePath: image },
				client,
			);

			expect(res.isError).toBeUndefined();
			expect(client.getByPath).not.toHaveBeenCalled();
			const [projectId, docId, input] = client.uploadDocFile.mock.calls[0];
			expect([projectId, docId]).toEqual(["p1", "d1"]);
			expect(input.fileName).toBe("P1.png");
			expect(input.contentType).toBe("image/png");
			expect(Buffer.from(input.data)).toEqual(PNG);
			expect(text(res)).toContain(
				"Markdown: ![P1.png](docfile://p1/d1/file-1)",
			);
			expect(text(res)).toContain("URI: docfile://p1/d1/file-1");
			expect(text(res)).toContain("The document does not show it yet");
			expect(client.patchDocument).not.toHaveBeenCalled();
		});

		it("resolves the document by path", async () => {
			const client = makeClient();
			const res = await handleDocFileTool(
				"upload_doc_file",
				{ projectId: "p1", path: "Specs/Wireframes", filePath: image },
				client,
			);
			expect(client.getByPath).toHaveBeenCalledWith("p1", "Specs/Wireframes");
			expect(client.uploadDocFile.mock.calls[0][1]).toBe("doc-by-path");
			expect(text(res)).toContain("docfile://p1/doc-by-path/file-1");
		});

		it("reports a path with no document, without uploading", async () => {
			const client = makeClient({
				getByPath: vi.fn().mockResolvedValue({ status: "not_found" }),
			});
			const res = await handleDocFileTool(
				"upload_doc_file",
				{ projectId: "p1", path: "Nope/Missing", filePath: image },
				client,
			);
			expect(res.isError).toBe(true);
			expect(text(res)).toContain("No document at 'Nope/Missing'");
			expect(client.uploadDocFile).not.toHaveBeenCalled();
		});

		it("needs exactly one of docId and path", async () => {
			const client = makeClient();
			for (const args of [
				{ projectId: "p1", filePath: image },
				{ projectId: "p1", docId: "d1", path: "A/B", filePath: image },
			]) {
				const res = await handleDocFileTool("upload_doc_file", args, client);
				expect(res.isError).toBe(true);
			}
			expect(client.uploadDocFile).not.toHaveBeenCalled();
		});

		it("uses the given name and content type, and guesses the type otherwise", async () => {
			const client = makeClient();
			await handleDocFileTool(
				"upload_doc_file",
				{
					projectId: "p1",
					docId: "d1",
					filePath: image,
					fileName: "diagram.webp",
				},
				client,
			);
			await handleDocFileTool(
				"upload_doc_file",
				{
					projectId: "p1",
					docId: "d1",
					filePath: image,
					contentType: "image/x-custom",
				},
				client,
			);
			expect(client.uploadDocFile.mock.calls[0][2]).toMatchObject({
				fileName: "diagram.webp",
				contentType: "image/webp",
			});
			expect(client.uploadDocFile.mock.calls[1][2]).toMatchObject({
				fileName: "P1.png",
				contentType: "image/x-custom",
			});
		});

		it("refuses a file outside the folders the server may read", async () => {
			const client = makeClient();
			const outside = path.join(
				path.parse(dir).root,
				"paca-not-allowed",
				"x.png",
			);
			await expect(
				handleDocFileTool(
					"upload_doc_file",
					{ projectId: "p1", docId: "d1", filePath: outside },
					client,
				),
			).rejects.toThrow(/is outside the folders the Paca MCP server may use/);
			expect(client.uploadDocFile).not.toHaveBeenCalled();
		});

		it("refuses an empty file and reports a missing one", async () => {
			const client = makeClient();
			const empty = path.join(dir, "empty.png");
			fs.writeFileSync(empty, "");
			const a = await handleDocFileTool(
				"upload_doc_file",
				{ projectId: "p1", docId: "d1", filePath: empty },
				client,
			);
			expect(a.isError).toBe(true);
			expect(text(a)).toContain("is empty");
			const b = await handleDocFileTool(
				"upload_doc_file",
				{ projectId: "p1", docId: "d1", filePath: path.join(dir, "gone.png") },
				client,
			);
			expect(b.isError).toBe(true);
			expect(text(b)).toContain("Could not read file");
			expect(client.uploadDocFile).not.toHaveBeenCalled();
		});

		it("insertMarkdown appends the image to the document, guarded by its version", async () => {
			const client = makeClient();
			const res = await handleDocFileTool(
				"upload_doc_file",
				{ projectId: "p1", docId: "d1", filePath: image, insertMarkdown: true },
				client,
			);

			const [projectId, docId, input, opts] =
				client.patchDocument.mock.calls[0];
			expect([projectId, docId]).toEqual(["p1", "d1"]);
			expect(opts).toEqual({ ifMatch: "h1" });
			expect(input.content).toHaveLength(2);
			expect(input.content[0]).toEqual({ type: "paragraph", content: [] });
			const [added] = imageBlocks(input.content);
			expect(added.props).toMatchObject({
				url: "docfile://p1/d1/file-1",
				name: "P1.png",
			});
			expect(text(res)).toContain("Added the image to the end of the document");
		});
	});

	describe("read_doc_file", () => {
		it("returns an image as an image content block, by URI", async () => {
			const client = makeClient();
			const res = await handleDocFileTool(
				"read_doc_file",
				{ projectId: "p1", uri: "docfile://p1/d1/f1" },
				client,
			);
			expect(client.downloadDocFile).toHaveBeenCalledWith(
				"p1",
				"d1",
				"f1",
				5 * 1024 * 1024,
			);
			expect(res.content).toEqual([
				{ type: "image", data: PNG.toString("base64"), mimeType: "image/png" },
			]);
		});

		it("takes docId and fileId instead of a URI", async () => {
			const client = makeClient();
			await handleDocFileTool(
				"read_doc_file",
				{ projectId: "p1", docId: "d9", fileId: "f9" },
				client,
			);
			expect(client.downloadDocFile).toHaveBeenCalledWith(
				"p1",
				"d9",
				"f9",
				5 * 1024 * 1024,
			);
		});

		it("refuses a URI of another project, a malformed one, and no reference", async () => {
			const client = makeClient();
			for (const args of [
				{ projectId: "p1", uri: "docfile://other/d1/f1" },
				{ projectId: "p1", uri: "https://example.com/a.png" },
				{ projectId: "p1", docId: "d1" },
			]) {
				const res = await handleDocFileTool("read_doc_file", args, client);
				expect(res.isError).toBe(true);
			}
			expect(client.downloadDocFile).not.toHaveBeenCalled();
		});

		it("reports a file that is not an image, and one over the size limit", async () => {
			const pdf = makeClient({
				downloadDocFile: vi.fn().mockResolvedValue({
					data: new Uint8Array([1]),
					contentType: "application/pdf",
					fileName: "spec.pdf",
				}),
			});
			const a = await handleDocFileTool(
				"read_doc_file",
				{ projectId: "p1", uri: "docfile://p1/d1/f1" },
				pdf,
			);
			expect(a.isError).toBe(true);
			expect(text(a)).toContain("is not an image this tool can return");

			// The client stops at the limit it is given instead of reading on.
			const big = makeClient({
				downloadDocFile: vi
					.fn()
					.mockRejectedValue(new FileTooLargeError("big.png", 7 * 1024 * 1024)),
			});
			const b = await handleDocFileTool(
				"read_doc_file",
				{ projectId: "p1", uri: "docfile://p1/d1/f1" },
				big,
			);
			expect(b.isError).toBe(true);
			expect(text(b)).toBe(
				'"big.png" is 7 MB, which exceeds the 5 MB limit for returning images inline.',
			);

			const unsized = makeClient({
				downloadDocFile: vi
					.fn()
					.mockRejectedValue(new FileTooLargeError("big.png")),
			});
			const c = await handleDocFileTool(
				"read_doc_file",
				{ projectId: "p1", uri: "docfile://p1/d1/f1" },
				unsized,
			);
			expect(c.isError).toBe(true);
			expect(text(c)).toBe(
				'"big.png" exceeds the 5 MB limit for returning images inline.',
			);
		});
	});

	describe("delete_doc_file", () => {
		it("deletes the file a URI names", async () => {
			const client = makeClient();
			const res = await handleDocFileTool(
				"delete_doc_file",
				{ projectId: "p1", uri: "docfile://p1/d1/f1" },
				client,
			);
			expect(client.deleteDocFile).toHaveBeenCalledWith("p1", "d1", "f1");
			expect(text(res)).toContain("deleted");
		});
	});
});
