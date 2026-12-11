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

const DownloadFileSchema = z.object({
	projectId: z.string().uuid(),
	fileId: z.string().uuid(),
});

const projectIdProperty = {
	type: "string",
	format: "uuid",
	description: "Project UUID from list_projects.",
};

export const DRIVE_FILE_TOOL_NAMES = new Set([
	"list_files",
	"get_file_download_url",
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
		case "get_file_download_url": {
			const { projectId, fileId } = DownloadFileSchema.parse(args);
			const download = await client.getProjectFileDownloadURL(
				projectId,
				fileId,
			);
			return { content: [{ type: "text", text: JSON.stringify(download) }] };
		}
		default:
			throw new Error(`Unknown Drive tool: ${name}`);
	}
}
