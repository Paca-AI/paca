import {
	infiniteQueryOptions,
	type QueryClient,
	queryOptions,
} from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import { createLimiter, mapPool } from "./concurrency";
import type { FileChangedPayload, FileNode } from "./files-api";

// ── API shapes ────────────────────────────────────────────────────────────────

export interface AttachmentFile {
	id: string;
	file_name: string;
	content_type: string;
	file_size: number;
	created_at: string;
}

export interface TaskAttachment {
	id: string;
	task_id: string;
	file_id: string;
	created_by?: string | null;
	created_at: string;
	file: AttachmentFile;
}

/** A folder inside a task's folder. `file_count` is the files directly in it. */
export interface AttachmentFolder {
	id: string;
	parent_id: string;
	name: string;
	file_count: number;
}

/** Every folder of a task, flat. `root_id` is null until the task has a folder. */
export interface AttachmentFolders {
	root_id: string | null;
	folders: AttachmentFolder[];
}

/**
 * An attachment in the shape the file viewer takes. Its id stays the
 * attachment id, so the viewer's URL lookup can go through the task
 * attachment API (and its permissions) instead of the file manager's.
 */
export function attachmentAsFileNode(
	a: TaskAttachment,
	projectId: string,
): FileNode {
	return {
		id: a.id,
		project_id: projectId,
		parent_id: null,
		kind: "file",
		name: a.file.file_name,
		content_type: a.file.content_type,
		size: a.file.file_size,
		owner_id: a.created_by ?? null,
		created_at: a.created_at,
		updated_at: a.created_at,
		starred: false,
		locked: true,
	};
}

export const TASK_ATTACHMENTS_PAGE_SIZE = 30;

/** One page of a task's attachments; `total_count` covers all of them. */
interface AttachmentListResult {
	items: TaskAttachment[];
	page_size: number;
	next_cursor: string | null;
	total_count: number;
}

interface PresignedPart {
	part_number: number;
	upload_url: string;
}

interface MultipartUpload {
	upload_id: string;
	parts: PresignedPart[];
}

export interface UploadSession {
	file_id: string;
	is_multipart: boolean;
	upload_url?: string;
	multipart?: MultipartUpload;
}

interface CompletedPart {
	part_number: number;
	etag: string;
}

interface DownloadURLResult {
	url: string;
}

const MULTIPART_CHUNK_SIZE = 5 * 1024 * 1024; // 5 MiB — matches server DefaultPartSize
/** Parts of one file uploaded at the same time. */
const MULTIPART_CONCURRENCY = 4;
/**
 * Files uploaded at the same time. Module-scoped, so the cap is app-wide:
 * uploads from other tasks and inline description pastes share these slots.
 */
const limitFileUploads = createLimiter(3);

// ── API calls ─────────────────────────────────────────────────────────────────

export async function listTaskAttachments(
	projectId: string,
	taskId: string,
	cursor?: string,
	folderId?: string | null,
): Promise<AttachmentListResult> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AttachmentListResult>
	>(`/projects/${projectId}/tasks/${taskId}/attachments`, {
		params: {
			page_size: TASK_ATTACHMENTS_PAGE_SIZE,
			cursor,
			folder_id: folderId ?? undefined,
		},
	});
	return data.data;
}

export async function listAttachmentFolders(
	projectId: string,
	taskId: string,
): Promise<AttachmentFolders> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<AttachmentFolders>
	>(`/projects/${projectId}/tasks/${taskId}/attachments/folders`);
	return data.data;
}

/** Without `parentId` the folder goes to the top of the task's attachments. */
export async function createAttachmentFolder(
	projectId: string,
	taskId: string,
	name: string,
	parentId?: string | null,
): Promise<AttachmentFolder> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<AttachmentFolder>
	>(`/projects/${projectId}/tasks/${taskId}/attachments/folders`, {
		name,
		parent_id: parentId ?? undefined,
	});
	return data.data;
}

async function initiateUpload(
	projectId: string,
	taskId: string,
	payload: {
		file_name: string;
		content_type: string;
		file_size: number;
		folder_id?: string;
	},
): Promise<UploadSession> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<UploadSession>
	>(
		`/projects/${projectId}/tasks/${taskId}/attachments/initiate-upload`,
		payload,
	);
	return data.data;
}

async function completeUpload(
	projectId: string,
	taskId: string,
	payload: {
		file_id: string;
		upload_id?: string;
		parts?: CompletedPart[];
	},
): Promise<TaskAttachment> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<TaskAttachment>
	>(
		`/projects/${projectId}/tasks/${taskId}/attachments/complete-upload`,
		payload,
	);
	return data.data;
}

export async function getTaskAttachment(
	projectId: string,
	taskId: string,
	attachmentId: string,
): Promise<TaskAttachment> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<TaskAttachment>
	>(`/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}`);
	return data.data;
}

export async function getAttachmentDownloadURL(
	projectId: string,
	taskId: string,
	attachmentId: string,
	options: { download?: boolean } = {},
): Promise<string> {
	const params = options.download ? "?download=true" : "";
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<DownloadURLResult>
	>(
		`/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}/download-url${params}`,
	);
	return data.data.url;
}

export async function deleteTaskAttachment(
	projectId: string,
	taskId: string,
	attachmentId: string,
): Promise<void> {
	await apiClient.instance.delete(
		`/projects/${projectId}/tasks/${taskId}/attachments/${attachmentId}`,
	);
}

// ── Upload orchestration ──────────────────────────────────────────────────────

interface UploadOptions {
	/** A folder of the task; without it the file goes to the top. */
	folderId?: string | null;
	/** Receives the bytes uploaded so far. */
	onProgress?: (loaded: number, total: number) => void;
}

/**
 * Uploads a single File directly to the object store via a presigned URL,
 * then confirms with the API.  Handles both single-part (< 5 MiB) and
 * multipart (≥ 5 MiB) uploads transparently.
 */
export function uploadAttachment(
	projectId: string,
	taskId: string,
	file: File,
	options: UploadOptions = {},
): Promise<TaskAttachment> {
	// Files are uploaded a few at a time across the whole app; the rest wait.
	return limitFileUploads(() =>
		uploadAttachmentNow(projectId, taskId, file, options),
	);
}

async function uploadAttachmentNow(
	projectId: string,
	taskId: string,
	file: File,
	{ folderId, onProgress }: UploadOptions,
): Promise<TaskAttachment> {
	// 1. Initiate upload — get presigned URL(s) from the server.
	const session = await initiateUpload(projectId, taskId, {
		file_name: file.name,
		content_type: file.type || "application/octet-stream",
		file_size: file.size,
		folder_id: folderId ?? undefined,
	});

	if (session.is_multipart && session.multipart) {
		// 2a. Multipart path: upload parts a few at a time.
		const { upload_id, parts } = session.multipart;
		const partLoaded = new Map<number, number>();
		const contentType = file.type || "application/octet-stream";

		const completedParts: CompletedPart[] = await mapPool(
			parts,
			MULTIPART_CONCURRENCY,
			async (part, _i, signal) => {
				const start = (part.part_number - 1) * MULTIPART_CHUNK_SIZE;
				const end = Math.min(start + MULTIPART_CHUNK_SIZE, file.size);
				const chunk = file.slice(start, end);

				const resp = await fetch(part.upload_url, {
					method: "PUT",
					body: chunk,
					signal,
					headers: { "Content-Type": contentType },
				});

				if (!resp.ok) {
					throw new Error(
						`Part ${part.part_number} upload failed: ${resp.status}`,
					);
				}

				// The S3-compatible store returns the ETag in the response headers.
				const etag = resp.headers.get("ETag") ?? resp.headers.get("etag");
				if (!etag) {
					throw new Error(
						`Part ${part.part_number} upload succeeded but did not return an ETag header. ` +
							`Multipart uploads require the object store to expose ETag via CORS.`,
					);
				}

				partLoaded.set(part.part_number, chunk.size);
				let loaded = 0;
				for (const v of partLoaded.values()) loaded += v;
				onProgress?.(loaded, file.size);
				return { part_number: part.part_number, etag };
			},
		);

		// 3a. Complete multipart upload.
		return completeUpload(projectId, taskId, {
			file_id: session.file_id,
			upload_id,
			parts: completedParts,
		});
	} else {
		// 2b. Single-part path: upload the entire file.
		if (!session.upload_url) {
			throw new Error("Server returned no upload URL");
		}
		const uploadUrl = session.upload_url;

		await new Promise<void>((resolve, reject) => {
			const xhr = new XMLHttpRequest();
			xhr.open("PUT", uploadUrl);
			xhr.setRequestHeader(
				"Content-Type",
				file.type || "application/octet-stream",
			);

			xhr.upload.addEventListener("progress", (e) => {
				if (e.lengthComputable) onProgress?.(e.loaded, e.total);
			});
			xhr.addEventListener("load", () =>
				xhr.status >= 200 && xhr.status < 300
					? resolve()
					: reject(new Error(`Upload failed: ${xhr.status}`)),
			);
			xhr.addEventListener("error", () => reject(new Error("Upload error")));
			xhr.send(file);
		});

		// 3b. Confirm single-part upload.
		return completeUpload(projectId, taskId, { file_id: session.file_id });
	}
}

// ── React Query options ───────────────────────────────────────────────────────

/** Prefix of everything cached about a task's attachments, for invalidation. */
export const taskAttachmentsKey = (projectId: string, taskId: string) =>
	["projects", projectId, "tasks", taskId, "attachments"] as const;

/** With `folderId` only the files directly in that folder, else all of them. */
export const taskAttachmentsQueryOptions = (
	projectId: string,
	taskId: string,
	folderId: string | null = null,
) =>
	infiniteQueryOptions({
		queryKey: [
			...taskAttachmentsKey(projectId, taskId),
			"files",
			folderId,
		] as const,
		queryFn: ({ pageParam }: { pageParam: string | undefined }) =>
			listTaskAttachments(projectId, taskId, pageParam, folderId),
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (lastPage) => lastPage.next_cursor ?? undefined,
		enabled: !!projectId && !!taskId,
		staleTime: 30_000,
	});

export const attachmentFoldersQueryOptions = (
	projectId: string,
	taskId: string,
) =>
	queryOptions({
		queryKey: [...taskAttachmentsKey(projectId, taskId), "folders"] as const,
		queryFn: () => listAttachmentFolders(projectId, taskId),
		enabled: !!projectId && !!taskId,
		staleTime: 30_000,
	});

/**
 * Refreshes the open tasks that changes in the project's files belong to: a
 * task's folders can be made, renamed, moved and deleted there. Uploads and
 * deletes of its files arrive as `task.attachment.*` events of their own.
 */
export function refreshAttachmentsForChanges(
	qc: QueryClient,
	projectId: string,
	changes: readonly FileChangedPayload[],
): void {
	const touched = new Set(
		changes.flatMap((c) => [...(c.folder_ids ?? []), c.node_id]),
	);
	const madeFolder = changes.some(
		(c) => c.kind === "folder" && c.change === "created",
	);
	const cached = qc.getQueriesData<AttachmentFolders>({
		predicate: ({ queryKey: k }) =>
			k[0] === "projects" &&
			k[1] === projectId &&
			k[2] === "tasks" &&
			k[4] === "attachments" &&
			k[5] === "folders",
	});
	for (const [key, data] of cached) {
		if (!data) continue;
		// A task without a folder cannot tell whether the new one is its own.
		const isIts = data.root_id
			? touched.has(data.root_id) || data.folders.some((f) => touched.has(f.id))
			: madeFolder;
		if (isIts) {
			void qc.invalidateQueries({
				queryKey: taskAttachmentsKey(projectId, String(key[3])),
			});
		}
	}
}
