import type { CallToolResult, Tool } from "@modelcontextprotocol/sdk/types.js";
import { z } from "zod";
import { LIST_PAGE_SIZE, pagingFields } from "../api/paginate.js";
import type { PacaAPIViewsClient } from "../api/views-client.js";

const ListFilesSchema = z.object({
	projectId: z.string().uuid(),
	parentId: z.string().uuid().optional(),
	pageSize: pagingFields.pageSize,
	offset: z.number().int().safe().nonnegative().optional(),
});

// One file or folder of a project: shared by the single-node tools.
const ListTrashedFilesSchema = ListFilesSchema.omit({ parentId: true });

const FileNodeSchema = z.object({
	projectId: z.string().uuid(),
	fileId: z.string().uuid(),
});

const TrashFileSchema = FileNodeSchema.extend({
	force: z.boolean().optional(),
});

const projectIdProperty = {
	type: "string",
	format: "uuid",
	description: "Project UUID from list_projects.",
};

const CreateFolderSchema = z.object({
	projectId: z.string().uuid(),
	name: z.string().min(1),
	parentId: z.string().uuid().optional(),
});

const UpdateFileSchema = z
	.object({
		projectId: z.string().uuid(),
		fileId: z.string().uuid(),
		name: z.string().min(1).optional(),
		parentId: z.string().uuid().nullable().optional(),
	})
	.refine((a) => a.name !== undefined || a.parentId !== undefined, {
		message: "Provide name, parentId, or both",
	});

const StartUploadSchema = z.object({
	projectId: z.string().uuid(),
	name: z.string().min(1),
	contentType: z.string().min(1),
	size: z.number().int().safe().positive(),
	parentId: z.string().uuid().optional(),
});

const CompleteUploadSchema = z
	.object({
		projectId: z.string().uuid(),
		fileId: z.string().uuid(),
		uploadId: z.string().min(1).optional(),
		parts: z
			.array(
				z.object({
					partNumber: z.number().int().positive(),
					etag: z.string().min(1),
				}),
			)
			.min(1)
			.optional(),
	})
	.refine((a) => (a.uploadId === undefined) === (a.parts === undefined), {
		message: "Provide uploadId and parts together (multipart), or neither",
	});

const nodeIdProperty = {
	type: "string",
	format: "uuid",
	description: "ID of a file or folder from list_files.",
};

export const DRIVE_FILE_TOOL_NAMES = new Set([
	"list_files",
	"list_trashed_files",
	"get_file_download_url",
	"create_file_folder",
	"update_file",
	"trash_file",
	"restore_file",
	"start_file_upload",
	"complete_file_upload",
]);

export function getDriveFileTools(): Tool[] {
	return [
		{
			name: "list_files",
			description:
				"List one page of items in a project's Files root or a folder. Use a folder's id as parentId to open it. If nextOffset is not null, call again with offset set to that value and the same projectId, parentId and pageSize.",
			annotations: { readOnlyHint: true },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					parentId: {
						type: "string",
						format: "uuid",
						description: "Folder UUID from list_files. Omit for the root.",
					},
					pageSize: {
						type: "integer",
						minimum: 1,
						maximum: 100,
						description: `Items per page (default ${LIST_PAGE_SIZE}).`,
					},
					offset: {
						type: "integer",
						minimum: 0,
						description:
							"The previous page's nextOffset. Omit for the first page.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "get_file_download_url",
			description:
				"Get a short-lived download URL and its expiration for a project Files item of kind file. Use list_files to get the file ID. The file appears in the caller's recent items.",
			annotations: { readOnlyHint: false, destructiveHint: false },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					fileId: {
						type: "string",
						format: "uuid",
						description: "ID of an item of kind file from list_files.",
					},
				},
				required: ["projectId", "fileId"],
			},
		},
		{
			name: "create_file_folder",
			description:
				"Create a folder in a project's Files, at the root or under parentId.",
			annotations: { readOnlyHint: false, destructiveHint: false },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					name: { type: "string", minLength: 1, description: "Folder name." },
					parentId: {
						type: "string",
						format: "uuid",
						description:
							"Parent folder UUID from list_files. Omit for the root.",
					},
				},
				required: ["projectId", "name"],
			},
		},
		{
			name: "update_file",
			description:
				'Rename and/or move a project Files item (file or folder). Set name to rename. Set parentId to a folder UUID to move into it, or null to move to the root. Provide at least one. Items in the folder of a task (Task attachments/<KEY-n>) are its attachments: they move only between the folders of the same task, and nothing moves in from elsewhere. Cannot rename or move documents (kind "doc") or Documentation folders; use move_doc for those.',
			annotations: { readOnlyHint: false, destructiveHint: false },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					fileId: nodeIdProperty,
					name: { type: "string", minLength: 1, description: "New name." },
					parentId: {
						type: ["string", "null"],
						format: "uuid",
						description:
							"Destination folder UUID, or null for the root. Omit to leave the location unchanged.",
					},
				},
				required: ["projectId", "fileId"],
			},
		},
		{
			name: "trash_file",
			description:
				"Delete a project Files item (file or folder). Folders and ordinary files go to the trash and can be restored with restore_file. Files used by a document or an annotation (source doc or annotation in list_files) are deleted permanently and cannot be restored. Check the item's source with list_files first. The items in a task's folder (Task attachments/<KEY-n>) are the task's attachments: a file deleted there leaves the task, and a folder that still has files is refused unless force is true.",
			annotations: { readOnlyHint: false, destructiveHint: true },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					fileId: nodeIdProperty,
					force: {
						type: "boolean",
						description:
							"Delete a folder in a task's folder together with the files in it.",
					},
				},
				required: ["projectId", "fileId"],
			},
		},
		{
			name: "list_trashed_files",
			description:
				"List one page of trashed items in a project's Files. Use an item's id with restore_file. If nextOffset is not null, call again with offset set to that value and the same projectId and pageSize.",
			annotations: { readOnlyHint: true },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					pageSize: {
						type: "integer",
						minimum: 1,
						maximum: 100,
						description: `Items per page (default ${LIST_PAGE_SIZE}).`,
					},
					offset: {
						type: "integer",
						minimum: 0,
						description:
							"The previous page's nextOffset. Omit for the first page.",
					},
				},
				required: ["projectId"],
			},
		},
		{
			name: "restore_file",
			description:
				"Restore a trashed project Files item. Get the id from list_trashed_files.",
			annotations: { readOnlyHint: false, destructiveHint: false },
			inputSchema: {
				type: "object",
				properties: { projectId: projectIdProperty, fileId: nodeIdProperty },
				required: ["projectId", "fileId"],
			},
		},
		{
			name: "start_file_upload",
			description:
				"Start uploading a file to a project's Files, at the root or under parentId. Returns file_id and a presigned upload_url; PUT the raw bytes to that URL yourself (this tool sends no bytes and reads no local path), then call complete_file_upload. The PUT must send the same Content-Type as contentType. URLs expire after 1 hour, and the URL is a credential: do not share or log it. For size of 5 MiB or more the response has is_multipart true and multipart.parts, one URL per part: PUT 5 MiB of the file to each part in order (the last part takes the remainder), and keep the ETag response header of each PUT; pass them to complete_file_upload with multipart.upload_id.",
			annotations: { readOnlyHint: false, destructiveHint: false },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					name: { type: "string", minLength: 1, description: "File name." },
					contentType: {
						type: "string",
						minLength: 1,
						description:
							"MIME type, e.g. application/pdf. Send the same value as the Content-Type header when you PUT.",
					},
					size: {
						type: "integer",
						minimum: 1,
						description: "Exact size of the file in bytes.",
					},
					parentId: {
						type: "string",
						format: "uuid",
						description: "Folder UUID from list_files. Omit for the root.",
					},
				},
				required: ["projectId", "name", "contentType", "size"],
			},
		},
		{
			name: "complete_file_upload",
			description:
				"Finish an upload started with start_file_upload, after the bytes were PUT to the presigned URL(s). Returns the new file. For a single-part upload pass only projectId and fileId. For a multipart upload also pass uploadId (multipart.upload_id) and parts: each part's partNumber and the ETag response header value its PUT returned, exactly as received.",
			annotations: { readOnlyHint: false, destructiveHint: false },
			inputSchema: {
				type: "object",
				properties: {
					projectId: projectIdProperty,
					fileId: {
						type: "string",
						format: "uuid",
						description: "file_id from start_file_upload.",
					},
					uploadId: {
						type: "string",
						minLength: 1,
						description: "multipart.upload_id. Multipart uploads only.",
					},
					parts: {
						type: "array",
						minItems: 1,
						description:
							"One entry per uploaded part. Multipart uploads only; give with uploadId.",
						items: {
							type: "object",
							properties: {
								partNumber: { type: "integer", minimum: 1 },
								etag: {
									type: "string",
									minLength: 1,
									description: "ETag header of that part's PUT response.",
								},
							},
							required: ["partNumber", "etag"],
						},
					},
				},
				required: ["projectId", "fileId"],
			},
		},
	];
}

export async function handleDriveFileTool(
	name: string,
	args: unknown,
	client: PacaAPIViewsClient,
): Promise<CallToolResult> {
	switch (name) {
		case "list_files": {
			const { projectId, ...options } = ListFilesSchema.parse(args);
			const page = await client.listProjectFiles(projectId, options);
			return { content: [{ type: "text", text: JSON.stringify(page) }] };
		}
		case "list_trashed_files": {
			const { projectId, ...options } = ListTrashedFilesSchema.parse(args);
			const page = await client.listTrashedProjectFiles(projectId, options);
			return { content: [{ type: "text", text: JSON.stringify(page) }] };
		}
		case "get_file_download_url": {
			const { projectId, fileId } = FileNodeSchema.parse(args);
			const download = await client.getProjectFileDownloadURL(
				projectId,
				fileId,
			);
			return { content: [{ type: "text", text: JSON.stringify(download) }] };
		}
		case "create_file_folder": {
			const {
				projectId,
				name: folderName,
				parentId,
			} = CreateFolderSchema.parse(args);
			const folder = await client.createProjectFileFolder(
				projectId,
				folderName,
				parentId,
			);
			return { content: [{ type: "text", text: JSON.stringify(folder) }] };
		}
		case "update_file": {
			const { projectId, fileId, ...changes } = UpdateFileSchema.parse(args);
			const updated = await client.updateProjectFile(
				projectId,
				fileId,
				changes,
			);
			return { content: [{ type: "text", text: JSON.stringify(updated) }] };
		}
		case "trash_file": {
			const { projectId, fileId, force } = TrashFileSchema.parse(args);
			await client.trashProjectFile(projectId, fileId, force);
			return {
				content: [
					{
						type: "text",
						text: JSON.stringify({
							deleted: true,
							id: fileId,
							note: "Moved to the trash, or deleted permanently if the file is used by a document or annotation. Use list_trashed_files to check.",
						}),
					},
				],
			};
		}
		case "restore_file": {
			const { projectId, fileId } = FileNodeSchema.parse(args);
			const restored = await client.restoreProjectFile(projectId, fileId);
			return { content: [{ type: "text", text: JSON.stringify(restored) }] };
		}
		case "start_file_upload": {
			const { projectId, ...input } = StartUploadSchema.parse(args);
			const session = await client.startProjectFileUpload(projectId, input);
			return { content: [{ type: "text", text: JSON.stringify(session) }] };
		}
		case "complete_file_upload": {
			const { projectId, fileId, uploadId, parts } =
				CompleteUploadSchema.parse(args);
			const node = await client.completeProjectFileUpload(
				projectId,
				fileId,
				uploadId && parts ? { uploadId, parts } : undefined,
			);
			return { content: [{ type: "text", text: JSON.stringify(node) }] };
		}
		default:
			throw new Error(`Unknown Drive tool: ${name}`);
	}
}
