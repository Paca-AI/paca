import type {
	CreateFolderInput,
	DocFile,
	DocSource,
	Document,
	DocumentActivity,
	DocumentFolder,
	DocumentSearchHit,
	DocumentSnapshot,
	PacaConfig,
	SuccessEnvelope,
	UpdateFolderInput,
} from "../types/index.js";
import { apiPath } from "../utils/api-path.js";
import { fileNameFromUrl } from "../utils/doc-files.js";
import { formatApiRequestError, markdownToBlocknote } from "../utils/index.js";
import { authHeader } from "./auth-header.js";
import { type Page, type PageOptions, toPage, withPaging } from "./paginate.js";
import { type UploadInput, uploadFile } from "./upload.js";

/** A document file larger than the caller asked to read. `bytes` is its
 *  size when the storage said it up front. */
export class FileTooLargeError extends Error {
	constructor(
		readonly fileName: string,
		readonly bytes?: number,
	) {
		super(`${fileName} is larger than the limit`);
		this.name = "FileTooLargeError";
	}
}

/** The body of `response`, read no further than `maxBytes`. */
async function readUpTo(
	response: Response,
	maxBytes: number,
	fileName: string,
): Promise<Uint8Array> {
	const declared = Number(response.headers?.get("content-length"));
	const reader = response.body?.getReader();
	if (declared > maxBytes) {
		await reader?.cancel().catch(() => {});
		throw new FileTooLargeError(fileName, declared);
	}
	if (!reader) {
		const data = new Uint8Array(await response.arrayBuffer());
		if (data.byteLength > maxBytes)
			throw new FileTooLargeError(fileName, data.byteLength);
		return data;
	}
	const chunks: Uint8Array[] = [];
	let total = 0;
	for (;;) {
		const { done, value } = await reader.read();
		if (done) break;
		total += value.byteLength;
		if (total > maxBytes) {
			await reader.cancel().catch(() => {});
			throw new FileTooLargeError(fileName);
		}
		chunks.push(value);
	}
	const data = new Uint8Array(total);
	let at = 0;
	for (const c of chunks) {
		data.set(c, at);
		at += c.byteLength;
	}
	return data;
}

/** An error answer from the Paca API, with its status, code and details. */
export class PacaAPIError extends Error {
	constructor(
		message: string,
		readonly status: number,
		readonly code?: string,
		readonly details?: Record<string, string>,
	) {
		super(message);
		this.name = "PacaAPIError";
	}
}

/** One document in the change feed (metadata only). A tombstone has
 *  `deleted: true`, an empty title and null folder_id and content_hash. */
export interface DocChange {
	id: string;
	folder_id: string | null;
	title: string;
	content_hash: string | null;
	updated_at: string;
	deleted: boolean;
}

/** One folder of the tree the change feed sends. */
export interface DocChangeFolder {
	id: string;
	parent_id: string | null;
	name: string;
}

/** A write by path: the document at `path` is created or updated. */
export interface PutByPathInput {
	/** "Folder/Sub folder/Title"; missing folders are created. */
	path: string;
	/** BlockNote blocks. */
	content: unknown[];
	/** The repository file this document is a managed copy of. */
	source?: DocSource;
	/** Lock the managed copy (needs `source`). */
	lock?: boolean;
	/** Why the write was made (plain text, at most 500 characters). */
	note?: string;
	/** What made it: an opaque label such as "claude-code/<session>" (at most 200). */
	client?: string;
	/** The task it belongs to, such as "PACA-88" (at most 50). */
	task?: string;
}

/** What GET /docs/by-path answered. `unsupported`: the server is older and
 *  has no by-path routes, so the caller walks the folders instead. */
export type GetByPathResult =
	| { status: "found"; doc: Document; etag?: string }
	| { status: "not_found" }
	| { status: "folder" }
	| { status: "unsupported" };

/** What PUT /docs/by-path answered (`unsupported` as for GetByPathResult). */
export type PutByPathResult =
	| {
			status: "written";
			doc: Document;
			created: boolean;
			/** false when the content, title, folder and position are as they were. */
			changed: boolean;
			etag?: string;
	  }
	| { status: "unsupported" };

/** A content write to one document by id (PATCH /docs/{docId}). */
export interface PatchDocumentInput {
	/** BlockNote blocks, sent as they are. */
	content: unknown[];
	/** Why the write was made (plain text, at most 500 characters). */
	note?: string;
	/** What made it: an opaque label (at most 200). */
	client?: string;
	/** The task it belongs to, such as "PACA-88" (at most 50). */
	task?: string;
}

/**
 * Reports whether an error answer means the server has no by-path route (a
 * Paca from before it). Such a server reads GET /docs/by-path as a document
 * whose id is "by-path" (400 "invalid document id") and has no PUT on it (405). A
 * 404 without an API error code is a route the server (or a proxy) does not
 * know. A 404 DOC_NOT_FOUND is a real answer from a newer server.
 */
function isMissingByPathRoute(err: PacaAPIError): boolean {
	if (err.status === 405) return true;
	if (err.status === 404) return !err.code;
	return (
		err.status === 400 &&
		err.code === "BAD_REQUEST" &&
		/invalid document id/i.test(err.message)
	);
}

/**
 * Extended API client for Document features.
 */
export class PacaAPIDocClient {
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

	/** Sends a request and returns its status, headers and unwrapped data; an
	 *  error answer is thrown as a PacaAPIError. */
	private async send(
		method: string,
		path: string,
		body?: unknown,
		extraHeaders: Record<string, string> = {},
	): Promise<{ status: number; headers: Headers | undefined; data: any }> {
		const headers: Record<string, string> = {
			"Content-Type": "application/json",
			...authHeader(this.config.apiKey),
			...extraHeaders,
		};
		const response = await fetch(`${this.config.baseURL}${path}`, {
			method,
			headers,
			body: body === undefined ? undefined : JSON.stringify(body),
		});
		if (!response.ok) {
			const text = await response.text();
			let code: string | undefined;
			let details: Record<string, string> | undefined;
			try {
				const parsed = JSON.parse(text);
				if (parsed && typeof parsed === "object") {
					if (typeof parsed.error_code === "string") code = parsed.error_code;
					if (parsed.error_details && typeof parsed.error_details === "object")
						details = parsed.error_details;
				}
			} catch {
				// Not the JSON error envelope.
			}
			throw new PacaAPIError(
				formatApiRequestError(response.status, response.statusText, text),
				response.status,
				code,
				details,
			);
		}
		const text = await response.text();
		const json = text ? JSON.parse(text) : undefined;
		const data =
			json && typeof json === "object" && "success" in json ? json.data : json;
		return { status: response.status, headers: response.headers, data };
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

	// ==================== Documents by path ====================

	/** Reads the document at `path` ("Folder/Title") in one request. */
	async getByPath(projectId: string, path: string): Promise<GetByPathResult> {
		try {
			const res = await this.send(
				"GET",
				apiPath`/api/v1/projects/${projectId}/docs/by-path` +
					`?path=${encodeURIComponent(path)}`,
			);
			return {
				status: "found",
				doc: res.data,
				etag: res.headers?.get("ETag") ?? undefined,
			};
		} catch (err) {
			if (!(err instanceof PacaAPIError)) throw err;
			if (isMissingByPathRoute(err)) return { status: "unsupported" };
			if (err.code === "DOC_NOT_FOUND") return { status: "not_found" };
			if (err.code === "DOC_PATH_IS_FOLDER") return { status: "folder" };
			throw err;
		}
	}

	/** Creates or updates the document at `input.path` (and any missing
	 *  folder) in one request. `ifMatch` is a content hash or ETag the
	 *  stored content must still have; a mismatch throws a PacaAPIError with
	 *  status 412 and the current version in `details`. */
	async putByPath(
		projectId: string,
		input: PutByPathInput,
		opts: { ifMatch?: string } = {},
	): Promise<PutByPathResult> {
		const headers: Record<string, string> = {};
		if (opts.ifMatch) headers["If-Match"] = opts.ifMatch;
		try {
			const res = await this.send(
				"PUT",
				apiPath`/api/v1/projects/${projectId}/docs/by-path`,
				input,
				headers,
			);
			return {
				status: "written",
				doc: res.data,
				created: res.status === 201,
				changed: res.data?.changed !== false,
				etag: res.headers?.get("ETag") ?? undefined,
			};
		} catch (err) {
			if (err instanceof PacaAPIError && isMissingByPathRoute(err))
				return { status: "unsupported" };
			throw err;
		}
	}

	/** Writes `input.content` (BlockNote blocks, untouched) to the document.
	 *  `ifMatch` is a content hash or ETag the stored content must still
	 *  have; a mismatch throws a PacaAPIError with status 412 and the current
	 *  version in `details`, a locked managed copy one with 409 DOC_LOCKED. */
	async patchDocument(
		projectId: string,
		docId: string,
		input: PatchDocumentInput,
		opts: { ifMatch?: string } = {},
	): Promise<{ doc: Document; etag?: string }> {
		const headers: Record<string, string> = {};
		if (opts.ifMatch) headers["If-Match"] = opts.ifMatch;
		const res = await this.send(
			"PATCH",
			apiPath`/api/v1/projects/${projectId}/docs/${docId}`,
			input,
			headers,
		);
		return { doc: res.data, etag: res.headers?.get("ETag") ?? undefined };
	}

	// ==================== Change feed and batch read ====================

	/** What changed in the documents the caller can read since `since` (the
	 *  cursor of the last call). Without `since`, or when the server cannot
	 *  use it, `reset` is true and `docs` is the whole visible list.
	 *  `folders: null` means the folder tree did not change. */
	async getChanges(
		projectId: string,
		since?: string,
	): Promise<
		| {
				status: "ok";
				cursor: string;
				reset: boolean;
				docs: DocChange[];
				folders: DocChangeFolder[] | null;
		  }
		| { status: "unsupported" }
	> {
		const query = since ? `?since=${encodeURIComponent(since)}` : "";
		try {
			const res = await this.send(
				"GET",
				apiPath`/api/v1/projects/${projectId}/docs/changes` + query,
			);
			return {
				status: "ok",
				cursor: res.data?.cursor ?? "",
				reset: res.data?.reset === true,
				docs: res.data?.docs ?? [],
				folders: res.data?.folders ?? null,
			};
		} catch (err) {
			if (err instanceof PacaAPIError && isMissingByPathRoute(err))
				return { status: "unsupported" };
			throw err;
		}
	}

	/** The listed documents with their content, in the order asked for (at
	 *  most 100 ids; the caller chunks). Ids the caller cannot read are left
	 *  out. */
	async batchGet(
		projectId: string,
		ids: string[],
	): Promise<{ status: "ok"; items: Document[] } | { status: "unsupported" }> {
		try {
			const res = await this.send(
				"POST",
				apiPath`/api/v1/projects/${projectId}/docs/batch-get`,
				{ ids },
			);
			return { status: "ok", items: res.data?.items ?? [] };
		} catch (err) {
			if (err instanceof PacaAPIError && isMissingByPathRoute(err))
				return { status: "unsupported" };
			throw err;
		}
	}

	// ==================== Document Folders ====================

	/** One page of the folders directly inside `parentId` (the top level when
	 *  omitted). `name` narrows to an exact, case-insensitive folder name. */
	async listFolders(
		projectId: string,
		opts: PageOptions & { parentId?: string | null; name?: string } = {},
	): Promise<Page<DocumentFolder>> {
		const filters = new URLSearchParams();
		filters.set("parent_id", opts.parentId ?? "null");
		if (opts.name) filters.set("name", opts.name);
		return toPage<DocumentFolder>(
			await this.get(
				withPaging(
					apiPath`/api/v1/projects/${projectId}/docs/folders` +
						`?${filters.toString()}`,
					opts,
				),
			),
		);
	}

	/** The folders from the top level down to (and including) `folderId`. */
	async getFolderPath(
		projectId: string,
		folderId: string,
	): Promise<DocumentFolder[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/docs/folders/${folderId}/path`,
		);
		return Array.isArray(response) ? response : (response?.items ?? []);
	}

	async createFolder(
		projectId: string,
		input: CreateFolderInput,
	): Promise<DocumentFolder> {
		return this.post(
			apiPath`/api/v1/projects/${projectId}/docs/folders`,
			input,
		);
	}

	async updateFolder(
		projectId: string,
		folderId: string,
		input: UpdateFolderInput,
	): Promise<DocumentFolder> {
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/docs/folders/${folderId}`,
			input,
		);
	}

	async deleteFolder(projectId: string, folderId: string): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/docs/folders/${folderId}`,
		);
	}

	// ==================== Document Snapshots ====================

	async listSnapshots(
		projectId: string,
		docId: string,
		opts: PageOptions & { contentHash?: string } = {},
	): Promise<Page<DocumentSnapshot>> {
		// One page, newest first; list items carry no body (getSnapshot returns it).
		const { contentHash, ...paging } = opts;
		const url =
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/snapshots` +
			(contentHash ? `?content_hash=${encodeURIComponent(contentHash)}` : "");
		return toPage<DocumentSnapshot>(await this.get(withPaging(url, paging)));
	}

	async getSnapshot(
		projectId: string,
		docId: string,
		snapshotId: string,
	): Promise<DocumentSnapshot> {
		return this.get(
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/snapshots/${snapshotId}`,
		);
	}

	// ==================== Document Activities ====================

	async listDocumentActivities(
		projectId: string,
		docId: string,
		opts: PageOptions = {},
	): Promise<Page<DocumentActivity>> {
		// One page, newest first; next pages reach further back in time.
		return toPage<DocumentActivity>(
			await this.get(
				withPaging(
					apiPath`/api/v1/projects/${projectId}/docs/${docId}/activities`,
					opts,
				),
			),
		);
	}

	// ==================== Document Comments ====================

	async addDocumentComment(
		projectId: string,
		docId: string,
		content: string,
	): Promise<DocumentActivity> {
		const contentBlocks = content ? markdownToBlocknote(content) : null;
		return this.post(
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/comments`,
			{
				content: contentBlocks,
			},
		);
	}

	async updateDocumentComment(
		projectId: string,
		docId: string,
		commentId: string,
		content: string,
	): Promise<DocumentActivity> {
		const contentBlocks = content ? markdownToBlocknote(content) : null;
		return this.patch(
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/comments/${commentId}`,
			{ content: contentBlocks },
		);
	}

	async deleteDocumentComment(
		projectId: string,
		docId: string,
		commentId: string,
	): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/comments/${commentId}`,
		);
	}

	// ==================== Document Files ====================

	/** Uploads a file that belongs to the document, such as an image shown
	 *  in it (see uploadFile for the flow and for which host the bytes are
	 *  sent to). The document refers to it as `docfile://` (docFileUri). */
	async uploadDocFile(
		projectId: string,
		docId: string,
		input: UploadInput,
	): Promise<DocFile> {
		// send, not post: a document that is gone (a 404) must be told
		// apart from any other failure.
		return uploadFile(
			async (path, body) => (await this.send("POST", path, body)).data,
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/files`,
			input,
		);
	}

	/**
	 * Downloads a document file's bytes. There is no API route that streams
	 * them, so this fetches the presigned URL the API hands out, which
	 * points at the storage's public host (STORAGE_PUBLIC_URL): a server
	 * that only reaches Paca's internal hostnames cannot download. The URL
	 * is a credential for 15 minutes and is never returned or put in an
	 * error. `fileName` is the name the file was uploaded under, taken from
	 * the URL's path. With `maxBytes`, a larger file is not read into memory:
	 * it fails with FileTooLargeError.
	 */
	async downloadDocFile(
		projectId: string,
		docId: string,
		fileId: string,
		maxBytes?: number,
	): Promise<{ data: Uint8Array; contentType?: string; fileName: string }> {
		const url = await this.getDocFileDownloadURL(projectId, docId, fileId);
		if (!url) throw new Error(`No download URL for document file ${fileId}.`);
		let response: Response;
		try {
			response = await fetch(url);
		} catch (err) {
			throw new Error(
				`Downloading document file ${fileId} from object storage failed: ${(err as Error).message}`,
			);
		}
		if (!response.ok) {
			throw new Error(
				`Downloading document file ${fileId} from object storage failed: ${response.status} ${response.statusText}`,
			);
		}
		const fileName = fileNameFromUrl(url);
		return {
			data:
				maxBytes === undefined
					? new Uint8Array(await response.arrayBuffer())
					: await readUpTo(response, maxBytes, fileName),
			contentType: response.headers.get("content-type") ?? undefined,
			fileName,
		};
	}

	async getDocFileDownloadURL(
		projectId: string,
		docId: string,
		fileId: string,
	): Promise<string> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/files/${fileId}/download-url`,
		);
		return response.url || response.downloadUrl || "";
	}

	async deleteDocFile(
		projectId: string,
		docId: string,
		fileId: string,
	): Promise<void> {
		await this.delete(
			apiPath`/api/v1/projects/${projectId}/docs/${docId}/files/${fileId}`,
		);
	}

	/**
	 * Searches a project's documents by title or body text
	 * (GET /docs/search) — the list endpoint only matches titles.
	 */
	async searchDocuments(
		projectId: string,
		query: string,
		limit = 20,
	): Promise<DocumentSearchHit[]> {
		const response = await this.get(
			apiPath`/api/v1/projects/${projectId}/docs/search` +
				`?q=${encodeURIComponent(query)}&limit=${limit}`,
		);
		if (Array.isArray(response)) return response;
		return response?.items ?? [];
	}
}
