import type {
	Attachment,
	BulkMoveTasksInput,
	CreateCustomFieldInput,
	CreateViewInput,
	CustomFieldDefinition,
	MoveTaskPositionInput,
	PacaConfig,
	ProjectFileDownload,
	ProjectFileNode,
	ReorderViewsInput,
	SuccessEnvelope,
	TaskPosition,
	UpdateCustomFieldInput,
	UpdateViewInput,
	UploadSession,
	View,
} from "../types/index.js";
import { apiPath } from "../utils/api-path.js";
import { formatApiRequestError } from "../utils/index.js";
import { authHeader } from "./auth-header.js";
import {
	LIST_PAGE_SIZE,
	type Page,
	type PageOptions,
	toPage,
	withPaging,
} from "./paginate.js";
import { type UploadInput, uploadFile } from "./upload.js";

/**
 * Extended API client for Views, Custom Fields, and Attachments.
 */
export class PacaAPIViewsClient {
	private config: PacaConfig;

	constructor(config: PacaConfig) {
		this.config = config;
	}

	private async request(
		method: string,
		path: string,
		body?: any,
	): Promise<any> {
		const url = `${this.config.baseURL}${path}`;
		const headers: Record<string, string> = {
			"Content-Type": "application/json",
			...authHeader(this.config.apiKey),
		};

		const options: RequestInit = {
			method,
			headers,
		};

		if (body) {
			options.body = JSON.stringify(body);
		}

		const response = await fetch(url, options);

		if (!response.ok) {
			const errorText = await response.text();
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}

		if (response.status === 204) {
			return undefined;
		}

		const jsonResponse = await response.json();

		// Handle SuccessEnvelope wrapper
		if (
			jsonResponse &&
			typeof jsonResponse === "object" &&
			"success" in jsonResponse
		) {
			const envelope = jsonResponse as SuccessEnvelope<any>;
			if (envelope.success) {
				return envelope.data;
			}
		}

		// Fallback for responses not wrapped in SuccessEnvelope
		return jsonResponse;
	}

	private async get(path: string): Promise<any> {
		return this.request("GET", path);
	}

	private async post(path: string, body: any): Promise<any> {
		return this.request("POST", path, body);
	}

	private async patch(path: string, body: any): Promise<any> {
		return this.request("PATCH", path, body);
	}

	private async delete(path: string): Promise<any> {
		return this.request("DELETE", path);
	}

	private async put(path: string, body: any): Promise<any> {
		return this.request("PUT", path, body);
	}

	// ==================== Views ====================

	async listViews(
		projectId: string,
		context?: string,
		sprintId?: string | null,
	): Promise<View[]> {
		const params: string[] = [];
		if (context) params.push(`context=${encodeURIComponent(context)}`);
		if (sprintId !== undefined)
			params.push(`sprint_id=${encodeURIComponent(String(sprintId))}`);
		const queryString = params.length > 0 ? `?${params.join("&")}` : "";

		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/views` + queryString,
		);
		if (Array.isArray(response)) {
			return response;
		}
		return response.items || response.views || response.data || [];
	}

	async createView(
		projectId: string,
		input: CreateViewInput,
		context?: string,
		sprintId?: string | null,
	): Promise<View> {
		const params: string[] = [];
		if (context) params.push(`context=${encodeURIComponent(context)}`);
		if (sprintId !== undefined)
			params.push(`sprint_id=${encodeURIComponent(String(sprintId))}`);
		const queryString = params.length > 0 ? `?${params.join("&")}` : "";

		return this.post(
			apiPath`/api/v1/projects/${projectId}/views` + queryString,
			input,
		);
	}

	async reorderViews(
		projectId: string,
		input: ReorderViewsInput,
		context?: string,
		sprintId?: string | null,
	): Promise<void> {
		const params: string[] = [];
		if (context) params.push(`context=${encodeURIComponent(context)}`);
		if (sprintId !== undefined)
			params.push(`sprint_id=${encodeURIComponent(String(sprintId))}`);
		const queryString = params.length > 0 ? `?${params.join("&")}` : "";

		await this.put(
			apiPath`/api/v1/projects/${projectId}/views/positions` + queryString,
			{ view_ids: input.view_ids },
		);
	}

	async getView(projectId: string, viewId: string): Promise<View> {
		return this.get(apiPath`/api/v1/projects/${projectId}/views/${viewId}`);
	}

	async updateView(
		projectId: string,
		viewId: string,
		input: UpdateViewInput,
	): Promise<View> {
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/views/${viewId}`,
			input,
		);
	}

	async deleteView(projectId: string, viewId: string): Promise<void> {
		await this.delete(apiPath`/api/v1/projects/${projectId}/views/${viewId}`);
	}

	async listTaskPositions(
		projectId: string,
		viewId: string,
	): Promise<TaskPosition[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/views/${viewId}/task-positions`,
		);
		if (Array.isArray(response)) {
			return response;
		}
		return (
			response.items ||
			response.taskPositions ||
			response.positions ||
			response.data ||
			[]
		);
	}

	async bulkMoveViewTaskPositions(
		projectId: string,
		viewId: string,
		items: Array<{
			task_id: string;
			position: number;
			group_key?: string | null;
		}>,
	): Promise<void> {
		await this.put(
			apiPath`/api/v1/projects/${projectId}/views/${viewId}/task-positions`,
			{ items },
		);
	}

	async moveTaskPosition(
		projectId: string,
		viewId: string,
		taskId: string,
		input: MoveTaskPositionInput,
	): Promise<void> {
		await this.put(
			apiPath`/api/v1/projects/${projectId}/views/${viewId}/task-positions/${taskId}`,
			{ position: input.position, group_key: input.group_key ?? null },
		);
	}

	async bulkMoveTasks(
		projectId: string,
		viewId: string,
		input: BulkMoveTasksInput,
	): Promise<void> {
		await this.bulkMoveViewTaskPositions(projectId, viewId, input.items);
	}

	// ==================== Custom Fields ====================

	async listCustomFieldDefinitions(
		projectId: string,
	): Promise<CustomFieldDefinition[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/custom-fields`,
		);
		if (Array.isArray(response)) {
			return response;
		}
		return (
			response.items ||
			response.customFields ||
			response.fields ||
			response.data ||
			[]
		);
	}

	async getCustomFieldDefinition(
		projectId: string,
		fieldId: string,
	): Promise<CustomFieldDefinition> {
		return this.get(
			apiPath`/api/v1/projects/${projectId}/custom-fields/${fieldId}`,
		);
	}

	async createCustomFieldDefinition(
		projectId: string,
		input: CreateCustomFieldInput,
	): Promise<CustomFieldDefinition> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/custom-fields`,
			input,
		);
	}

	async updateCustomFieldDefinition(
		projectId: string,
		fieldId: string,
		input: UpdateCustomFieldInput,
	): Promise<CustomFieldDefinition> {
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/custom-fields/${fieldId}`,
			input,
		);
	}

	async deleteCustomFieldDefinition(
		projectId: string,
		fieldId: string,
	): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/custom-fields/${fieldId}`,
		);
	}

	// ==================== Project Files ====================

	async listProjectFiles(
		projectId: string,
		{
			parentId,
			...paging
		}: { parentId?: string; pageSize?: number; offset?: number } = {},
	) {
		return this.listFilePage(
			apiPath`/api/v1/projects/${projectId}/files/nodes`,
			paging,
			parentId ? { parent_id: parentId } : {},
		);
	}

	async listTrashedProjectFiles(
		projectId: string,
		paging: { pageSize?: number; offset?: number } = {},
	) {
		return this.listFilePage(
			apiPath`/api/v1/projects/${projectId}/files/trash`,
			paging,
		);
	}

	private async listFilePage(
		path: string,
		{
			pageSize = LIST_PAGE_SIZE,
			offset = 0,
		}: { pageSize?: number; offset?: number },
		extra: Record<string, string> = {},
	): Promise<{
		items: ProjectFileNode[];
		total: number;
		nextOffset: number | null;
	}> {
		const params = new URLSearchParams({
			page_size: String(pageSize),
			offset: String(offset),
			...extra,
		});
		const page: {
			items: ProjectFileNode[];
			total_count: number;
			offset: number;
			has_more: boolean;
		} = await this.get(`${path}?${params}`);
		return {
			items: page.items,
			total: page.total_count,
			nextOffset:
				page.has_more && page.items.length > 0
					? page.offset + page.items.length
					: null,
		};
	}

	async getProjectFileDownloadURL(
		projectId: string,
		fileId: string,
	): Promise<ProjectFileDownload> {
		return this.get(
			apiPath`/api/v1/projects/${projectId}/files/nodes/${fileId}/download-url` +
				`?download=true`,
		);
	}

	async createProjectFileFolder(
		projectId: string,
		name: string,
		parentId?: string,
	): Promise<ProjectFileNode> {
		return this.post(apiPath`/api/v1/projects/${projectId}/files/folders`, {
			parent_id: parentId ?? null,
			name,
		});
	}

	/** parentId: a folder to move into, null for the root, undefined to not move. */
	async updateProjectFile(
		projectId: string,
		fileId: string,
		{ name, parentId }: { name?: string; parentId?: string | null },
	): Promise<ProjectFileNode> {
		const move = parentId !== undefined;
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/files/nodes/${fileId}`,
			{
				...(name !== undefined && { name }),
				move,
				...(move && { parent_id: parentId }),
			},
		);
	}

	async trashProjectFile(
		projectId: string,
		fileId: string,
		force = false,
	): Promise<void> {
		const path = apiPath`/api/v1/projects/${projectId}/files/nodes/${fileId}`;
		await this.delete(force ? `${path}?force=true` : path);
	}

	async restoreProjectFile(
		projectId: string,
		fileId: string,
	): Promise<ProjectFileNode> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/files/nodes/${fileId}/restore`,
			{},
		);
	}

	/** Reserves a file and returns presigned PUT URL(s); the caller uploads the bytes. */
	async startProjectFileUpload(
		projectId: string,
		input: {
			name: string;
			contentType: string;
			size: number;
			parentId?: string;
		},
	): Promise<UploadSession> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/files/uploads/initiate`,
			{
				parent_id: input.parentId ?? null,
				file_name: input.name,
				content_type: input.contentType,
				file_size: input.size,
			},
		);
	}

	async completeProjectFileUpload(
		projectId: string,
		fileId: string,
		multipart?: {
			uploadId: string;
			parts: Array<{ partNumber: number; etag: string }>;
		},
	): Promise<ProjectFileNode> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/files/uploads/complete`,
			{
				file_id: fileId,
				...(multipart && {
					upload_id: multipart.uploadId,
					parts: multipart.parts.map((p) => ({
						part_number: p.partNumber,
						etag: p.etag,
					})),
				}),
			},
		);
	}

	// ==================== Attachments ====================

	async listTaskAttachments(
		projectId: string,
		taskId: string,
		opts: PageOptions = {},
	): Promise<Page<Attachment>> {
		return toPage<Attachment>(
			await this.get(
				withPaging(
					apiPath`/api/v1/projects/${projectId}/tasks/${taskId}/attachments`,
					opts,
				),
			),
		);
	}

	async getTaskAttachment(
		projectId: string,
		taskId: string,
		attachmentId: string,
	): Promise<Attachment> {
		return this.get(
			apiPath`/api/v1/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}`,
		);
	}

	async getAttachmentDownloadURL(
		projectId: string,
		taskId: string,
		attachmentId: string,
	): Promise<string> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}/download-url`,
		);
		return response.url || response.downloadUrl || "";
	}

	async deleteTaskAttachment(
		projectId: string,
		taskId: string,
		attachmentId: string,
	): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}`,
		);
	}

	/**
	 * Downloads the raw bytes of an attachment through the Paca API itself,
	 * rather than via a presigned object-store URL. Presigned URLs are
	 * rewritten to a browser-facing public host (see the backend's
	 * STORAGE_PUBLIC_URL), which server-side callers like this MCP server
	 * often can't reach — e.g. when running inside an agent sandbox
	 * container that can resolve `api`/`gateway` by their internal Docker
	 * hostname but not the public one the presigned URL points at. Going
	 * through config.baseURL instead reuses the same connectivity every
	 * other tool call in this client already depends on.
	 */
	async downloadAttachmentContent(
		projectId: string,
		taskId: string,
		attachmentId: string,
	): Promise<{ buffer: ArrayBuffer; contentType?: string }> {
		const url = `${this.config.baseURL}${apiPath`/api/v1/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}/content`}`;
		const headers: Record<string, string> = {
			...authHeader(this.config.apiKey),
		};

		const response = await fetch(url, { headers });
		if (!response.ok) {
			const errorText = await response.text().catch(() => "");
			throw new Error(
				formatApiRequestError(response.status, response.statusText, errorText),
			);
		}
		const buffer = await response.arrayBuffer();
		return {
			buffer,
			contentType: response.headers.get("content-type") ?? undefined,
		};
	}

	/** Uploads a file as a task attachment (see uploadFile for the flow and
	 *  for which host the bytes are sent to). */
	async uploadTaskAttachment(
		projectId: string,
		taskId: string,
		input: UploadInput,
	): Promise<Attachment> {
		return uploadFile(
			(path, body) => this.post(path, body),
			apiPath`/api/v1/projects/${projectId}/tasks/${taskId}/attachments`,
			input,
		);
	}
}
