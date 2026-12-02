// Files that belong to a document: the images shown in it. A document
// refers to one by a `docfile://` URI in an image block (see
// utils/doc-files.ts), so uploading is one step and showing it is another.

import { readFile } from "node:fs/promises";
import { basename } from "node:path";
import type { Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import { FileTooLargeError, type PacaAPIDocClient } from "../api/index.js";
import { assertAllowedPath } from "../utils/allowed-paths.js";
import {
	docFileUri,
	guessContentType,
	parseDocFileUri,
} from "../utils/doc-files.js";
import { formatFileSize, markdownToBlocknote } from "../utils/index.js";

const UploadDocFileSchema = z.object({
	projectId: z.string(),
	docId: z.string().optional(),
	path: z.string().min(1).optional(),
	filePath: z.string().min(1),
	fileName: z.string().min(1).optional(),
	contentType: z.string().min(1).optional(),
	insertMarkdown: z.boolean().optional().default(false),
});

const DocFileRefSchema = z.object({
	projectId: z.string(),
	uri: z.string().optional(),
	docId: z.string().optional(),
	fileId: z.string().optional(),
});

// Images an MCP client can show; anything else is not returned inline.
const IMAGE_TYPES = new Set([
	"image/png",
	"image/jpeg",
	"image/gif",
	"image/webp",
]);
const MAX_IMAGE_BYTES = 5 * 1024 * 1024; // 5 MB, as read_task_attachment

const PROJECT_ID =
	"The technical UUID of the project. Use list_projects to get the project ID.";
const FILE_REF = {
	uri: {
		type: "string",
		description:
			"The file's docfile:// URI, as read_doc shows it in an image line. Or pass docId and fileId.",
	},
	docId: {
		type: "string",
		description: "The document's UUID (with fileId, instead of uri).",
	},
	fileId: {
		type: "string",
		description: "The file's UUID (with docId, instead of uri).",
	},
};

export const DOC_FILE_TOOL_NAMES = new Set([
	"upload_doc_file",
	"read_doc_file",
	"delete_doc_file",
]);

export function getDocFileTools(): Tool[] {
	return [
		{
			name: "upload_doc_file",
			description:
				"Upload a local file (an image, usually) to a document, so the document can show it. " +
				"Reads the file at filePath from the machine this MCP server runs on; it must be inside the server's working directory, the system temp folder or PACA_MCP_FILE_ROOTS. " +
				"Returns the file's docfile:// URI and a ready Markdown line. " +
				"To show the image in the document, put this Markdown line in it with write_doc, edit_doc or push_docs; the file belongs to this document, so the URI only works inside it. " +
				"Or pass insertMarkdown: true to append the line to the end of the document in the same call. " +
				"push_docs uploads the local images a Markdown file shows by itself, so this tool is for adding one image to a document that is edited in Paca. " +
				"read_doc_file returns an uploaded image; delete_doc_file removes one.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID },
					docId: {
						type: "string",
						description: "The document's UUID. Or pass path.",
					},
					path: {
						type: "string",
						description:
							"The document's path, 'Folder/Title', as read_doc takes it. Or pass docId.",
					},
					filePath: {
						type: "string",
						description:
							"Absolute or working-directory-relative path to the local file to upload.",
					},
					fileName: {
						type: "string",
						description:
							"Optional name to store the file under. Defaults to the base name of filePath.",
					},
					contentType: {
						type: "string",
						description:
							"Optional MIME type (e.g. 'image/png'). Defaults to a guess from the file extension.",
					},
					insertMarkdown: {
						type: "boolean",
						description:
							"Append the image to the end of the document in the same call. Default false.",
					},
				},
				required: ["projectId", "filePath"],
			},
		},
		{
			name: "read_doc_file",
			description:
				"Download an image that belongs to a document (a docfile:// URI in the Markdown read_doc returns) and return it as a viewable image. " +
				"PNG, JPEG, GIF and WebP up to 5 MB; anything else is reported, not returned. " +
				"The bytes come from the storage's public address, which this MCP server must be able to reach.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID },
					...FILE_REF,
				},
				required: ["projectId"],
			},
		},
		{
			name: "delete_doc_file",
			description:
				"Delete a file that belongs to a document, such as an image uploaded by mistake. " +
				"The document is not edited: remove the image line from it first, or it will show a broken image.",
			inputSchema: {
				type: "object",
				properties: {
					projectId: { type: "string", description: PROJECT_ID },
					...FILE_REF,
				},
				required: ["projectId"],
			},
		},
	];
}

const text = (t: string, isError = false) => ({
	content: [{ type: "text" as const, text: t }],
	...(isError ? { isError: true } : {}),
});

/** The document and file a call names, by URI or by the two ids. */
function fileRef(
	args: z.infer<typeof DocFileRefSchema>,
): { docId: string; fileId: string } | string {
	if (args.uri) {
		const ref = parseDocFileUri(args.uri);
		if (!ref)
			return `"${args.uri}" is not a document file URI (docfile://<project>/<document>/<file>).`;
		if (ref.projectId !== args.projectId)
			return `"${args.uri}" belongs to another project than projectId.`;
		return { docId: ref.docId, fileId: ref.fileId };
	}
	if (args.docId && args.fileId)
		return { docId: args.docId, fileId: args.fileId };
	return "Pass uri, or both docId and fileId.";
}

export async function handleDocFileTool(
	toolName: string,
	args: unknown,
	docClient: PacaAPIDocClient,
): Promise<any> {
	switch (toolName) {
		case "upload_doc_file": {
			const a = UploadDocFileSchema.parse(args);
			if (!a.docId === !a.path)
				return text("Pass docId or path (one of them).", true);
			await assertAllowedPath(a.filePath, "filePath");
			let data: Buffer;
			try {
				data = await readFile(a.filePath);
			} catch (err) {
				return text(
					`Could not read file at "${a.filePath}": ${(err as Error).message}`,
					true,
				);
			}
			if (data.byteLength === 0)
				return text(
					`File at "${a.filePath}" is empty (0 bytes); nothing to upload.`,
					true,
				);

			let docId = a.docId;
			if (!docId) {
				const found = await docClient.getByPath(a.projectId, a.path as string);
				if (found.status !== "found")
					return text(
						found.status === "folder"
							? `'${a.path}' is a folder, not a document.`
							: found.status === "unsupported"
								? "This Paca server cannot look a document up by path; pass docId."
								: `No document at '${a.path}'.`,
						true,
					);
				docId = found.doc.id;
			}

			const name = a.fileName || basename(a.filePath);
			const file = await docClient.uploadDocFile(a.projectId, docId, {
				fileName: name,
				contentType: a.contentType || guessContentType(name),
				data,
			});
			const uri = docFileUri(a.projectId, docId, file.id);
			// "]" would end the alt text early.
			const line = `![${name.replace(/[[\]]/g, "")}](${uri})`;
			const lines = [
				`Uploaded "${name}" (${formatFileSize(data.byteLength)}) to document ${docId}.`,
				"",
				`Markdown: ${line}`,
				`URI: ${uri}`,
				`File ID: ${file.id}`,
				`Type: ${file.content_type}`,
			];
			if (!a.insertMarkdown) {
				lines.push(
					"",
					"The document does not show it yet: put the Markdown line in it with write_doc, edit_doc or push_docs. The URI only works inside this document.",
				);
				return text(lines.join("\n"));
			}
			const read = await docClient.batchGet(a.projectId, [docId]);
			const doc =
				read.status === "ok"
					? read.items.find((d) => d.id === docId)
					: undefined;
			if (!doc?.content_hash)
				return text(
					[
						...lines,
						"",
						"The file is uploaded, but the document could not be read to add the image to it; put the Markdown line in it with edit_doc.",
					].join("\n"),
					true,
				);
			await docClient.patchDocument(
				a.projectId,
				docId,
				{
					content: [
						...((doc.content ?? []) as unknown[]),
						...markdownToBlocknote(line),
					],
				},
				{ ifMatch: doc.content_hash },
			);
			lines.push("", "Added the image to the end of the document.");
			return text(lines.join("\n"));
		}

		case "read_doc_file": {
			const a = DocFileRefSchema.parse(args);
			const ref = fileRef(a);
			if (typeof ref === "string") return text(ref, true);
			const limit = formatFileSize(MAX_IMAGE_BYTES);
			const file = await docClient
				.downloadDocFile(a.projectId, ref.docId, ref.fileId, MAX_IMAGE_BYTES)
				.catch((err) => {
					if (err instanceof FileTooLargeError) return err;
					throw err;
				});
			if (file instanceof FileTooLargeError)
				return text(
					file.bytes
						? `"${file.fileName || ref.fileId}" is ${formatFileSize(file.bytes)}, which exceeds the ${limit} limit for returning images inline.`
						: `"${file.fileName || ref.fileId}" exceeds the ${limit} limit for returning images inline.`,
					true,
				);
			const type = (file.contentType ?? "").split(";")[0].trim().toLowerCase();
			const mimeType = IMAGE_TYPES.has(type)
				? type
				: guessContentType(file.fileName);
			const size = formatFileSize(file.data.byteLength);
			if (!IMAGE_TYPES.has(mimeType))
				return text(
					`"${file.fileName || ref.fileId}" (${type || "unknown type"}, ${size}) is not an image this tool can return (PNG, JPEG, GIF, WebP).`,
					true,
				);
			return {
				content: [
					{
						type: "image",
						data: Buffer.from(file.data).toString("base64"),
						mimeType,
					},
				],
			};
		}

		case "delete_doc_file": {
			const a = DocFileRefSchema.parse(args);
			const ref = fileRef(a);
			if (typeof ref === "string") return text(ref, true);
			await docClient.deleteDocFile(a.projectId, ref.docId, ref.fileId);
			return text(
				`Document file ${ref.fileId} deleted. An image line that still names it in the document now shows a broken image.`,
			);
		}

		default:
			throw new Error(`Unknown document file tool: ${toolName}`);
	}
}
