import {
	infiniteQueryOptions,
	type QueryClient,
	queryOptions,
} from "@tanstack/react-query";
import { apiClient } from "./api-client";
import {
	ApiErrorCode,
	getApiErrorCode,
	type SuccessEnvelope,
} from "./api-error";
import { refreshAttachmentsForChanges } from "./attachment-api";
import { mapPool } from "./concurrency";

// ── Types ─────────────────────────────────────────────────────────────────────

/** Where files live: one project, or the general (workspace) scope. */
export interface FileScope {
	projectId: string | null;
}

export const GENERAL_SCOPE: FileScope = { projectId: null };

/** A folder or a file. Files and folders share one shape. */
export interface FileNode {
	id: string;
	project_id: string | null;
	parent_id: string | null;
	/** A "doc" is a Documentation document: listed, opened in the docs editor,
	 *  never renamed, moved, deleted or downloaded here. */
	kind: "folder" | "file" | "doc";
	name: string;
	/** Where a file came from: upload | task_attachment | doc | annotation. */
	source?: string;
	content_type?: string;
	size: number;
	owner_id: string | null;
	owner_name?: string;
	created_at: string;
	updated_at: string;
	deleted_at?: string | null;
	accessed_at?: string | null;
	starred: boolean;
	/** Set on the default folders: task_attachments | task | docs | annotations | documentation. */
	system?: string;
	/** "docs" for the Documentation folder and everything in it (folders,
	 *  documents, files): the docs permissions apply as well as the files ones. */
	area?: string;
	/** Locked items cannot be renamed or moved. */
	locked: boolean;
}

export interface FileRoot {
	kind: "general" | "project";
	project_id?: string;
	name: string;
}

export type FileSortKey = "name" | "modified" | "size";
export type FileTypeFilter =
	| "document"
	| "spreadsheet"
	| "presentation"
	| "pdf"
	| "image"
	| "video"
	| "audio"
	| "archive";

export const FILE_TYPE_FILTERS: readonly FileTypeFilter[] = [
	"document",
	"spreadsheet",
	"presentation",
	"pdf",
	"image",
	"video",
	"audio",
	"archive",
];

export interface FileListParams {
	parentId?: string | null;
	q?: string;
	type?: FileTypeFilter;
	sort?: FileSortKey;
	order?: "asc" | "desc";
}

export interface Page {
	items: FileNode[];
	total_count: number;
	page_size: number;
	offset: number;
	has_more: boolean;
}

export const FILES_PAGE_SIZE = 100;

// ── Paths and keys ────────────────────────────────────────────────────────────

export function filesBase(scope: FileScope): string {
	return scope.projectId ? `/projects/${scope.projectId}/files` : "/files";
}

export const scopeKey = (scope: FileScope) => scope.projectId ?? "general";

/** Prefix of every cached query of one scope, for invalidation. */
export const filesScopeKey = (scope: FileScope) =>
	["files", scopeKey(scope)] as const;

export const filesRootsKey = ["files", "roots"] as const;

// ── Calls ─────────────────────────────────────────────────────────────────────

async function getPage(
	scope: FileScope,
	path: string,
	params: Record<string, unknown>,
): Promise<Page> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<Page>>(
		`${filesBase(scope)}${path}`,
		{ params },
	);
	return data.data;
}

export function listFileRoots(): Promise<FileRoot[]> {
	return apiClient.instance
		.get<SuccessEnvelope<{ items: FileRoot[] }>>("/files/roots")
		.then((r) => r.data.data.items);
}

export function listNodes(
	scope: FileScope,
	p: FileListParams,
	offset: number,
): Promise<Page> {
	return getPage(scope, "/nodes", {
		parent_id: p.parentId || undefined,
		q: p.q || undefined,
		type: p.type,
		sort: p.sort,
		order: p.order,
		page_size: FILES_PAGE_SIZE,
		offset,
	});
}

export const listStarred = (scope: FileScope, offset = 0) =>
	getPage(scope, "/starred", { page_size: FILES_PAGE_SIZE, offset });
export const listRecent = (scope: FileScope) =>
	getPage(scope, "/recent", { page_size: 50 });
export const listTrash = (scope: FileScope, offset = 0) =>
	getPage(scope, "/trash", { page_size: FILES_PAGE_SIZE, offset });

export async function getNodePath(
	scope: FileScope,
	id: string,
): Promise<FileNode[]> {
	const { data } = await apiClient.instance.get<
		SuccessEnvelope<{ items: FileNode[] }>
	>(`${filesBase(scope)}/nodes/${id}/path`);
	return data.data.items;
}

export async function getNode(scope: FileScope, id: string): Promise<FileNode> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<FileNode>>(
		`${filesBase(scope)}/nodes/${id}`,
	);
	return data.data;
}

export async function createFolder(
	scope: FileScope,
	payload: { parent_id: string | null; name: string },
): Promise<FileNode> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<FileNode>>(
		`${filesBase(scope)}/folders`,
		payload,
	);
	return data.data;
}

export async function renameNode(
	scope: FileScope,
	id: string,
	name: string,
): Promise<FileNode> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<FileNode>>(
		`${filesBase(scope)}/nodes/${id}`,
		{ name },
	);
	return data.data;
}

/** Moves to `parentId`; null moves to the root of the scope. */
export async function moveNode(
	scope: FileScope,
	id: string,
	parentId: string | null,
): Promise<FileNode> {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<FileNode>>(
		`${filesBase(scope)}/nodes/${id}`,
		{ move: true, parent_id: parentId },
	);
	return data.data;
}

/**
 * A folder of a task that still has files is refused (`FILE_FOLDER_NOT_EMPTY`)
 * unless `force` is set, which trashes its files with it.
 */
export async function trashNode(
	scope: FileScope,
	id: string,
	force = false,
): Promise<void> {
	await apiClient.instance.delete(`${filesBase(scope)}/nodes/${id}`, {
		params: force ? { force: true } : undefined,
	});
}

/**
 * Trashes the items one by one. `withFiles` are the task folders refused because
 * they still have files. Any other error ends it and is returned, not thrown, so
 * the caller can still say what was trashed.
 */
export async function trashNodes(
	items: readonly FileNode[],
	force = false,
): Promise<{ trashed: FileNode[]; withFiles: FileNode[]; error?: unknown }> {
	const trashed: FileNode[] = [];
	const withFiles: FileNode[] = [];
	for (const n of items) {
		try {
			await trashNode(scopeOfNode(n), n.id, force);
			trashed.push(n);
		} catch (error) {
			if (getApiErrorCode(error) !== ApiErrorCode.FileFolderNotEmpty) {
				return { trashed, withFiles, error };
			}
			withFiles.push(n);
		}
	}
	return { trashed, withFiles };
}

export async function restoreNode(
	scope: FileScope,
	id: string,
): Promise<FileNode> {
	const { data } = await apiClient.instance.post<SuccessEnvelope<FileNode>>(
		`${filesBase(scope)}/nodes/${id}/restore`,
	);
	return data.data;
}

export async function deleteNodePermanently(
	scope: FileScope,
	id: string,
): Promise<void> {
	await apiClient.instance.delete(`${filesBase(scope)}/nodes/${id}/permanent`);
}

export async function setNodeStarred(
	scope: FileScope,
	id: string,
	starred: boolean,
): Promise<void> {
	await apiClient.instance.put(`${filesBase(scope)}/nodes/${id}/star`, {
		starred,
	});
}

/** Records in the caller's Recent that they opened a document. */
export async function recordNodeOpen(
	scope: FileScope,
	id: string,
): Promise<void> {
	await apiClient.instance.post(`${filesBase(scope)}/nodes/${id}/open`);
}

export interface FileDownload {
	url: string;
	name: string;
	content_type: string;
	size: number;
	expires_at: string;
}

export async function getNodeDownload(
	scope: FileScope,
	id: string,
	options: { download?: boolean } = {},
): Promise<FileDownload> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<FileDownload>>(
		`${filesBase(scope)}/nodes/${id}/download-url`,
		{ params: options.download ? { download: true } : undefined },
	);
	return data.data;
}

// ── Upload ────────────────────────────────────────────────────────────────────

interface UploadSession {
	file_id: string;
	is_multipart: boolean;
	upload_url?: string;
	multipart?: {
		upload_id: string;
		parts: { part_number: number; upload_url: string }[];
	};
}

const MULTIPART_CHUNK_SIZE = 5 * 1024 * 1024; // matches the server's DefaultPartSize
/** Parts of one file uploaded at the same time. */
const MULTIPART_CONCURRENCY = 4;

export class UploadAbortedError extends Error {
	constructor() {
		super("Upload cancelled");
		this.name = "UploadAbortedError";
	}
}

function putWithProgress(
	url: string,
	body: Blob,
	contentType: string,
	onProgress: (loaded: number) => void,
	signal?: AbortSignal,
): Promise<string | null> {
	return new Promise((resolve, reject) => {
		const xhr = new XMLHttpRequest();
		xhr.open("PUT", url);
		xhr.setRequestHeader("Content-Type", contentType);
		xhr.upload.addEventListener("progress", (e) => {
			if (e.lengthComputable) onProgress(e.loaded);
		});
		xhr.addEventListener("load", () =>
			xhr.status >= 200 && xhr.status < 300
				? resolve(xhr.getResponseHeader("ETag"))
				: reject(new Error(`Upload failed: ${xhr.status}`)),
		);
		xhr.addEventListener("error", () => reject(new Error("Upload error")));
		xhr.addEventListener("abort", () => reject(new UploadAbortedError()));
		signal?.addEventListener("abort", () => xhr.abort(), { once: true });
		if (signal?.aborted) {
			reject(new UploadAbortedError());
			return;
		}
		xhr.send(body);
	});
}

/**
 * Uploads one file into a folder: asks the API for presigned URL(s), PUTs the
 * bytes straight to the object store (in 5 MiB parts when large), then tells
 * the API it is done, which makes the file appear in its folder.
 */
export async function uploadFile(
	scope: FileScope,
	parentId: string | null,
	file: File,
	opts: {
		onProgress?: (loaded: number, total: number) => void;
		signal?: AbortSignal;
	} = {},
): Promise<FileNode> {
	const contentType = file.type || "application/octet-stream";
	const { data: init } = await apiClient.instance.post<
		SuccessEnvelope<UploadSession>
	>(`${filesBase(scope)}/uploads/initiate`, {
		parent_id: parentId,
		file_name: file.name,
		content_type: contentType,
		file_size: file.size,
	});
	const session = init.data;
	const report = (loaded: number) => opts.onProgress?.(loaded, file.size);

	let completion: {
		file_id: string;
		upload_id?: string;
		parts?: { part_number: number; etag: string }[];
	} = { file_id: session.file_id };

	if (session.is_multipart && session.multipart) {
		const partLoaded = new Map<number, number>();
		const reportParts = () => {
			let sum = 0;
			for (const v of partLoaded.values()) sum += v;
			report(sum);
		};
		// mapPool aborts the signal on the first failed part (or on opts.signal).
		const parts = await mapPool(
			session.multipart.parts,
			MULTIPART_CONCURRENCY,
			async (part, _i, signal) => {
				const start = (part.part_number - 1) * MULTIPART_CHUNK_SIZE;
				const chunk = file.slice(
					start,
					Math.min(start + MULTIPART_CHUNK_SIZE, file.size),
				);
				const etag = await putWithProgress(
					part.upload_url,
					chunk,
					contentType,
					(loaded) => {
						partLoaded.set(part.part_number, loaded);
						reportParts();
					},
					signal,
				);
				if (!etag) {
					throw new Error(
						"The object store did not expose the ETag header; multipart uploads need it exposed through CORS.",
					);
				}
				partLoaded.set(part.part_number, chunk.size);
				reportParts();
				return { part_number: part.part_number, etag };
			},
			opts.signal,
		);
		completion = {
			file_id: session.file_id,
			upload_id: session.multipart.upload_id,
			parts,
		};
	} else {
		if (!session.upload_url) throw new Error("Server returned no upload URL");
		await putWithProgress(
			session.upload_url,
			file,
			contentType,
			report,
			opts.signal,
		);
	}

	const { data } = await apiClient.instance.post<SuccessEnvelope<FileNode>>(
		`${filesBase(scope)}/uploads/complete`,
		completion,
	);
	return data.data;
}

// ── Query options ─────────────────────────────────────────────────────────────

export const fileRootsQueryOptions = queryOptions({
	queryKey: filesRootsKey,
	queryFn: listFileRoots,
	staleTime: 60_000,
});

export const fileNodesQueryOptions = (scope: FileScope, p: FileListParams) =>
	infiniteQueryOptions({
		queryKey: [...filesScopeKey(scope), "nodes", p] as const,
		queryFn: ({ pageParam }: { pageParam: number }) =>
			listNodes(scope, p, pageParam),
		initialPageParam: 0,
		getNextPageParam: (last) =>
			last.has_more ? last.offset + last.items.length : undefined,
		staleTime: 15_000,
	});

export type FileSection = "recent" | "starred" | "trash";

/** First page (up to 100 items) of Recent, Starred or Trash for one scope. */
export const fileSectionQueryOptions = (
	scope: FileScope,
	section: FileSection,
) =>
	queryOptions({
		queryKey: [...filesScopeKey(scope), "section", section] as const,
		queryFn: async () => {
			const page =
				section === "recent"
					? await listRecent(scope)
					: section === "starred"
						? await listStarred(scope)
						: await listTrash(scope);
			return page.items;
		},
		staleTime: 15_000,
	});

/** Where else a file is used: the task it is attached to and the documents
 *  that reference it. */
export interface FileRelations {
	task: { id: string; key: string; number: number; title: string } | null;
	documents: { id: string; title: string }[];
}

export async function getNodeRelations(
	scope: FileScope,
	id: string,
): Promise<FileRelations> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<FileRelations>>(
		`${filesBase(scope)}/nodes/${id}/relations`,
	);
	return data.data;
}

export const fileRelationsQueryOptions = (scope: FileScope, id: string) =>
	queryOptions({
		queryKey: [...filesScopeKey(scope), "relations", id] as const,
		queryFn: () => getNodeRelations(scope, id),
		enabled: !!id && !!scope.projectId,
		staleTime: 15_000,
	});

export const fileNodePathQueryOptions = (scope: FileScope, id: string) =>
	queryOptions({
		queryKey: [...filesScopeKey(scope), "path", id] as const,
		queryFn: () => getNodePath(scope, id),
		enabled: !!id,
		staleTime: 15_000,
	});

/** Refreshes every cached list of a scope (listings, starred, recent, trash, paths). */
export function invalidateFiles(qc: QueryClient, scope: FileScope) {
	return qc.invalidateQueries({ queryKey: filesScopeKey(scope) });
}

/**
 * The payload of a `file.changed` realtime event: ids only (no names), naming
 * the folders whose listing changed. `root` means the scope's top level.
 */
export interface FileChangedPayload {
	change?: string;
	scope?: string;
	project_id?: string;
	node_id?: string;
	kind?: string;
	folder_ids?: string[];
	root?: boolean;
}

// A burst of changes (moving many files) must not refetch every active search
// and section once per event: the first change of a burst is applied at once,
// the ones that follow within the window are merged into a single trailing pass.
const FILE_CHANGE_WINDOW_MS = 250;

interface FileChangeBurst {
	timer: ReturnType<typeof setTimeout>;
	pending: FileChangedPayload[];
}

const bursts = new WeakMap<QueryClient, Map<string, FileChangeBurst>>();

function invalidateForChanges(
	qc: QueryClient,
	scope: FileScope,
	payloads: FileChangedPayload[],
): void {
	const key = scopeKey(scope);
	const folders = new Set<string>();
	let root = false;
	for (const payload of payloads) {
		for (const id of payload.folder_ids ?? []) folders.add(id);
		if (payload.root === true) root = true;
		// A folder that was trashed or deleted takes the listing of its own
		// contents with it.
		if (
			payload.kind === "folder" &&
			payload.node_id &&
			(payload.change === "trashed" || payload.change === "deleted")
		) {
			folders.add(payload.node_id);
		}
		// A restored folder brings its contents back with it.
		if (
			payload.kind === "folder" &&
			payload.node_id &&
			payload.change === "restored"
		) {
			folders.add(payload.node_id);
		}
	}
	void qc.invalidateQueries({
		predicate: (query) => {
			const k = query.queryKey;
			if (k[0] !== "files" || k[1] !== key) return false;
			if (k[2] === "nodes") {
				const p = (k[3] ?? {}) as FileListParams;
				if (p.q) return true;
				const parent = p.parentId ?? null;
				if (parent === null) return root;
				return folders.has(parent);
			}
			// "section" (recent, starred, trash) and "path" (breadcrumbs).
			return k[2] === "section" || k[2] === "path";
		},
	});
	if (scope.projectId) {
		refreshAttachmentsForChanges(qc, scope.projectId, payloads);
	}
}

/**
 * Applies another user's file change to the cache. Only what the change can
 * touch is refetched: a listing of a folder the change names (or of the
 * scope's top level), a search (it can match anywhere), the Recent/Starred/
 * Trash sections, breadcrumbs, and the attachments of the task it is in. Inactive queries are only marked stale, so
 * nothing is fetched for a folder nobody is looking at. Bursts are coalesced.
 */
export function applyFileChange(
	qc: QueryClient,
	scope: FileScope,
	payload: FileChangedPayload,
): void {
	const key = scopeKey(scope);
	let perClient = bursts.get(qc);
	if (!perClient) {
		perClient = new Map();
		bursts.set(qc, perClient);
	}
	const clients = perClient;
	const open = clients.get(key);
	if (open) {
		open.pending.push(payload);
		return;
	}
	invalidateForChanges(qc, scope, [payload]);
	const burst: FileChangeBurst = {
		pending: [],
		timer: setTimeout(function flush() {
			const pending = burst.pending;
			burst.pending = [];
			if (pending.length === 0) {
				clients.delete(key);
				return;
			}
			invalidateForChanges(qc, scope, pending);
			burst.timer = setTimeout(flush, FILE_CHANGE_WINDOW_MS);
		}, FILE_CHANGE_WINDOW_MS),
	};
	clients.set(key, burst);
}

// ── Helpers ───────────────────────────────────────────────────────────────────

/**
 * Whether deleting the item removes it for good instead of trashing it: the
 * files that documents and annotations use. Mirrors the API.
 */
export function deletesForGood(n: Pick<FileNode, "kind" | "source">): boolean {
	return n.kind === "file" && (n.source === "doc" || n.source === "annotation");
}

/**
 * Whether files and folders can be put into the folder. The default folders
 * take none, except Documentation and a task's folder. Mirrors the API.
 */
export function takesItems(
	folder: Pick<FileNode, "system" | "locked" | "area">,
): boolean {
	return (
		folder.area === "docs" ||
		folder.system === "task" ||
		!(folder.system || folder.locked)
	);
}

/**
 * The task's folder on a breadcrumb, if there is one. What is in a task's folder
 * is the task's attachments: it moves between the folders in it, not in or out.
 */
export const taskFolderOn = (path: readonly FileNode[] | undefined) =>
	path?.find((n) => n.system === "task");

/** The scope a node belongs to (nodes carry their project id). */
export function scopeOfNode(n: FileNode): FileScope {
	return { projectId: n.project_id };
}

export type FileCategory =
	| "folder"
	| "image"
	| "video"
	| "audio"
	| "pdf"
	| "document"
	| "spreadsheet"
	| "presentation"
	| "archive"
	| "code"
	| "text"
	| "other";

const EXT_CATEGORY: Record<string, FileCategory> = {
	pdf: "pdf",
	doc: "document",
	docx: "document",
	odt: "document",
	rtf: "document",
	xls: "spreadsheet",
	xlsx: "spreadsheet",
	ods: "spreadsheet",
	csv: "spreadsheet",
	ppt: "presentation",
	pptx: "presentation",
	odp: "presentation",
	zip: "archive",
	tar: "archive",
	gz: "archive",
	tgz: "archive",
	"7z": "archive",
	rar: "archive",
	txt: "text",
	md: "text",
	log: "text",
	json: "code",
	js: "code",
	ts: "code",
	tsx: "code",
	jsx: "code",
	go: "code",
	py: "code",
	java: "code",
	rs: "code",
	css: "code",
	html: "code",
	xml: "code",
	yml: "code",
	yaml: "code",
	sql: "code",
	sh: "code",
};

/** Coarse file category from the MIME type, falling back to the extension. */
export function fileCategory(
	n: Pick<FileNode, "kind" | "name" | "content_type">,
) {
	if (n.kind === "folder") return "folder" satisfies FileCategory;
	if (n.kind === "doc") return "document" satisfies FileCategory;
	const ct = n.content_type ?? "";
	if (ct.startsWith("image/")) return "image";
	if (ct.startsWith("video/")) return "video";
	if (ct.startsWith("audio/")) return "audio";
	if (ct === "application/pdf") return "pdf";
	const ext = n.name.includes(".")
		? (n.name.split(".").pop() ?? "").toLowerCase()
		: "";
	return EXT_CATEGORY[ext] ?? (ct.startsWith("text/") ? "text" : "other");
}

export function formatFileSize(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	const units = ["KB", "MB", "GB", "TB"];
	let v = bytes / 1024;
	let i = 0;
	while (v >= 1024 && i < units.length - 1) {
		v /= 1024;
		i++;
	}
	return `${v >= 10 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

/** Skip the in-app viewer above this size and offer a download instead. */
export const MAX_PREVIEW_BYTES = 50 * 1024 * 1024;
