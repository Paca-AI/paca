// A fake Paca document API for the mirror tests: documents as stored blocks
// with a content hash, a change feed, batch reads, content writes with
// If-Match the way the server answers them, writes by path, and the files
// (images) of a document.

import { createHash } from "node:crypto";
import { vi } from "vitest";
import { PacaAPIError } from "../../api/doc-client.js";
import { markdownToBlocknote } from "../../utils/index.js";

export interface FakeDoc {
	id: string;
	title: string;
	folder_id: string | null;
	content: any[];
	hash: string;
	updated_by?: string;
	updated_at?: string;
	note?: string;
	client?: string;
	task?: string;
	source?: { repository: string; path: string } | null;
	source_locked?: boolean;
	/** The path it was written to by putByPath. */
	path?: string;
}

/** A file of a document, as uploadDocFile stored it. */
export interface FakeDocFile {
	id: string;
	docId: string;
	fileName: string;
	contentType: string;
	data: Uint8Array;
}

export const docId = (n: number) =>
	`${String(n).repeat(8)}-aaaa-4bbb-8ccc-${String(n).padStart(12, "0")}`;

const hashOf = (content: unknown) =>
	createHash("sha256")
		.update(JSON.stringify(content))
		.digest("hex")
		.slice(0, 16);

/** Blocks as the API returns them: parsed, through JSON, with ids. */
export function storedBlocks(
	markdown: string,
	extra?: (blocks: any[]) => void,
): any[] {
	const blocks = JSON.parse(JSON.stringify(markdownToBlocknote(markdown)));
	extra?.(blocks);
	return blocks;
}

export function fakeDocsServer() {
	const docs = new Map<string, FakeDoc>();
	/** The files of every document, by file id. */
	const files = new Map<string, FakeDocFile>();
	/** `real`: snapshots as the server keeps them: each write keeps the
	 *  version it replaced and drops the other snapshots of the past 3
	 *  minutes (every one, at test speed). Otherwise every version each
	 *  document had is kept, as if writes were minutes apart. */
	const options = { real: false };
	/** Snapshots, newest last. */
	const snapshots = new Map<
		string,
		Array<{ id: string; content: any[]; content_hash: string }>
	>();
	let tick = 0;
	const snap = (d: FakeDoc) => {
		const list = snapshots.get(d.id) ?? [];
		list.push({
			id: `s${list.length + 1}-${d.id.slice(0, 4)}`,
			content: copy(d.content),
			content_hash: d.hash,
		});
		snapshots.set(d.id, list);
	};
	const copy = <T>(x: T): T => JSON.parse(JSON.stringify(x));
	/** A write replaces `d`'s content with `next`. */
	const replace = (d: FakeDoc, next: any[]) => {
		if (options.real)
			snapshots.set(d.id, [
				{
					id: `s${++tick}-${d.id.slice(0, 4)}`,
					content: copy(d.content),
					content_hash: d.hash,
				},
			]);
		d.content = next;
		d.hash = hashOf(next);
		if (!options.real) snap(d);
	};
	const toDoc = (d: FakeDoc) => ({
		id: d.id,
		title: d.title,
		folder_id: d.folder_id,
		content: copy(d.content),
		content_hash: d.hash,
		position: 0,
		created_at: "",
		updated_at: d.updated_at ?? "",
		updated_by: d.updated_by ?? null,
		source: d.source ?? null,
		source_locked: d.source_locked ?? false,
	});
	const pathKey = (p: string) =>
		p
			.split("/")
			.map((x) => x.trim())
			.filter(Boolean)
			.join("/")
			.toLowerCase();
	/** An If-Match value names the content: a hash, or the ETag made of it. */
	const matches = (ifMatch: string, d: FakeDoc) =>
		ifMatch === d.hash || ifMatch === `"${d.hash}-gzip"`;
	const conflict = (d: FakeDoc) =>
		new PacaAPIError("version conflict", 412, "VERSION_CONFLICT", {
			...(d.updated_by ? { updated_by: d.updated_by } : {}),
			...(d.updated_at ? { updated_at: d.updated_at } : {}),
		});
	const fileOf = (docId: string, fileId: string) => {
		const f = files.get(fileId);
		if (!docs.has(docId))
			throw new PacaAPIError("document not found", 404, "DOC_NOT_FOUND");
		if (!f || f.docId !== docId)
			throw new PacaAPIError("file not found", 404, "FILE_NOT_FOUND");
		return f;
	};
	const client = {
		putByPath: vi.fn(
			async (
				_p: string,
				input: { path: string; content: unknown[] },
				opts: { ifMatch?: string } = {},
			) => {
				const key = pathKey(input.path);
				let d = [...docs.values()].find((x) => x.path === key);
				if (!d) {
					// If-Match on a document that is gone: a 412 with no details.
					if (opts.ifMatch)
						throw new PacaAPIError("version conflict", 412, "VERSION_CONFLICT");
					const id = docId(docs.size + 1);
					add(id, input.path.split("/").pop() as string, [], { path: key });
					d = docs.get(id) as FakeDoc;
					replace(d, copy(input.content) as any[]);
					return {
						status: "written" as const,
						doc: toDoc(d),
						created: true,
						changed: true,
						etag: `"${d.hash}-gzip"`,
					};
				}
				if (opts.ifMatch && !matches(opts.ifMatch, d)) throw conflict(d);
				const changed = hashOf(input.content) !== d.hash;
				if (changed) replace(d, copy(input.content) as any[]);
				return {
					status: "written" as const,
					doc: toDoc(d),
					created: false,
					changed,
					etag: `"${d.hash}-gzip"`,
				};
			},
		),
		getByPath: vi.fn(async (_p: string, docPath: string) => {
			const d = [...docs.values()].find((x) => x.path === pathKey(docPath));
			return d
				? {
						status: "found" as const,
						doc: toDoc(d),
						etag: `"${d.hash}-gzip"`,
					}
				: { status: "not_found" as const };
		}),
		uploadDocFile: vi.fn(
			async (
				_p: string,
				id: string,
				input: { fileName: string; contentType: string; data: Uint8Array },
			) => {
				if (!docs.has(id))
					throw new PacaAPIError("document not found", 404, "DOC_NOT_FOUND");
				const fileId = `f${String(files.size + 1).padStart(7, "0")}-aaaa-4bbb-8ccc-000000000000`;
				files.set(fileId, {
					id: fileId,
					docId: id,
					fileName: input.fileName,
					contentType: input.contentType,
					data: Uint8Array.from(input.data),
				});
				return {
					id: fileId,
					file_name: input.fileName,
					content_type: input.contentType,
					file_size: input.data.byteLength,
					created_at: "",
				};
			},
		),
		deleteDocFile: vi.fn(async (_p: string, id: string, fileId: string) => {
			fileOf(id, fileId);
			files.delete(fileId);
		}),
		/** A presigned URL the way the storage writes one: the path ends
		 *  with the file's name, the query carries the signature. */
		getDocFileDownloadURL: vi.fn(
			async (_p: string, id: string, fileId: string) => {
				const f = fileOf(id, fileId);
				return `https://storage.test/docs/${id}/${fileId}/${encodeURIComponent(f.fileName)}?X-Amz-Signature=secret`;
			},
		),
		downloadDocFile: vi.fn(async (_p: string, id: string, fileId: string) => {
			const f = fileOf(id, fileId);
			return {
				data: Uint8Array.from(f.data),
				contentType: f.contentType,
				fileName: f.fileName,
			};
		}),
		getChanges: vi.fn(async (_p: string, since?: string) => ({
			status: "ok" as const,
			cursor: `c${++tick}`,
			reset: !since,
			docs: [...docs.values()].map((d) => ({
				id: d.id,
				folder_id: d.folder_id,
				title: d.title,
				content_hash: d.hash,
				updated_at: d.updated_at ?? "t",
				deleted: false,
			})),
			folders: [],
		})),
		batchGet: vi.fn(async (_p: string, ids: string[]) => ({
			status: "ok" as const,
			items: ids.flatMap((id) => {
				const d = docs.get(id);
				return d ? [toDoc(d)] : [];
			}),
		})),
		patchDocument: vi.fn(
			async (
				_p: string,
				id: string,
				input: {
					content: unknown[];
					note?: string;
					client?: string;
					task?: string;
				},
				opts: { ifMatch?: string } = {},
			) => {
				const d = docs.get(id);
				if (!d)
					throw new PacaAPIError("document not found", 404, "DOC_NOT_FOUND");
				if (d.source_locked)
					throw new PacaAPIError("document is locked", 409, "DOC_LOCKED");
				if (opts.ifMatch && opts.ifMatch !== d.hash) {
					throw new PacaAPIError("version conflict", 412, "VERSION_CONFLICT", {
						...(d.updated_by ? { updated_by: d.updated_by } : {}),
						...(d.updated_at ? { updated_at: d.updated_at } : {}),
						...(d.note ? { note: d.note } : {}),
						...(d.client ? { client: d.client } : {}),
						...(d.task ? { task: d.task } : {}),
					});
				}
				replace(d, copy(input.content));
				d.updated_by = "agent";
				d.updated_at = `2026-11-15T10:00:${String(++tick).padStart(2, "0")}Z`;
				d.note = input.note;
				d.client = input.client;
				d.task = input.task;
				return { doc: toDoc(d), etag: `"${d.hash}-gzip"` };
			},
		),
		listSnapshots: vi.fn(
			async (_p: string, id: string, opts: { contentHash?: string } = {}) => ({
				items: [...(snapshots.get(id) ?? [])]
					.reverse()
					.filter(
						(x) => !opts.contentHash || x.content_hash === opts.contentHash,
					)
					.map((x) => ({
						id: x.id,
						title: docs.get(id)?.title ?? "",
						content: null,
						content_hash: x.content_hash,
						snapshot_number: 0,
						created_at: "",
					})),
				nextCursor: null,
			}),
		),
		getSnapshot: vi.fn(async (_p: string, id: string, snapshotId: string) => {
			const x = (snapshots.get(id) ?? []).find((y) => y.id === snapshotId);
			if (!x) throw new PacaAPIError("snapshot not found", 404, "NOT_FOUND");
			return {
				id: x.id,
				title: docs.get(id)?.title ?? "",
				content: copy(x.content),
				content_hash: x.content_hash,
				snapshot_number: 0,
				created_at: "",
			};
		}),
	};
	const add = (
		id: string,
		title: string,
		content: any[],
		extra: Partial<FakeDoc> = {},
	) => {
		docs.set(id, {
			id,
			title,
			folder_id: null,
			content: copy(content),
			hash: hashOf(content),
			...extra,
		});
		if (!options.real) snap(docs.get(id) as FakeDoc);
	};
	/** Another writer changes a document. */
	const edit = (
		id: string,
		change: (blocks: any[]) => void,
		who: Partial<FakeDoc> = {},
	) => {
		const d = docs.get(id) as FakeDoc;
		const next = copy(d.content);
		change(next);
		replace(d, next);
		Object.assign(d, {
			updated_by: "ann",
			updated_at: "2026-11-15T09:30:00Z",
			note: undefined,
			client: undefined,
			task: undefined,
			...who,
		});
	};
	return { docs, files, snapshots, options, client, add, edit };
}
