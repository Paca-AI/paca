// Files that belong to a document (the images in it). A document names one
// as `docfile://{projectId}/{docId}/{fileId}`, the URI the web editor puts
// in an image block and resolves to a download URL when it shows it.

export const DOC_FILE_SCHEME = "docfile://";

export function docFileUri(
	projectId: string,
	docId: string,
	fileId: string,
): string {
	return `${DOC_FILE_SCHEME}${projectId}/${docId}/${fileId}`;
}

export function parseDocFileUri(
	uri: string,
): { projectId: string; docId: string; fileId: string } | null {
	if (!uri.startsWith(DOC_FILE_SCHEME)) return null;
	const parts = uri.slice(DOC_FILE_SCHEME.length).split("/");
	if (parts.length !== 3 || parts.some((p) => !p)) return null;
	const [projectId, docId, fileId] = parts;
	return { projectId, docId, fileId };
}

/** Whether an image target names a file on this machine: a relative or
 *  absolute path, not a URL (http:, data:, docfile:, …) and not a fragment.
 *  A one-letter scheme is a Windows drive ("C:\\…"), so a path. */
export function isLocalTarget(url: string): boolean {
	if (!url || url.startsWith("#") || url.startsWith("//")) return false;
	return !/^[a-z][a-z0-9+.-]+:/i.test(url);
}

/** The image blocks in `blocks`, nested ones included. */
export function imageBlocks(blocks: any[] | null | undefined): any[] {
	const out: any[] = [];
	const walk = (list: any[] | null | undefined) => {
		if (!Array.isArray(list)) return;
		for (const b of list) {
			if (!b || typeof b !== "object") continue;
			if (b.type === "image" && typeof b.props?.url === "string") out.push(b);
			walk(b.children);
		}
	};
	walk(blocks);
	return out;
}

/** `blocks` with every image block's URL passed through `fn` (undefined
 *  keeps it). Only the blocks that change are copied: the rest, and the
 *  array itself when nothing changes, are the ones passed in. */
export function mapImageUrls<T>(
	blocks: T[],
	fn: (url: string, block: any) => string | undefined,
): T[] {
	let changed = false;
	const out = blocks.map((b: any) => {
		if (!b || typeof b !== "object") return b;
		let next = b;
		if (b.type === "image" && typeof b.props?.url === "string") {
			const url = fn(b.props.url, b);
			if (url !== undefined && url !== b.props.url)
				next = { ...b, props: { ...b.props, url } };
		}
		if (Array.isArray(b.children) && b.children.length) {
			const children = mapImageUrls(b.children, fn);
			if (children !== b.children) next = { ...next, children };
		}
		if (next !== b) changed = true;
		return next;
	});
	return changed ? out : blocks;
}

/** An image of a document kept as a file next to its mirror file: the
 *  document file it is, and the sha256 of its bytes. */
export interface DocAsset {
	file_id: string;
	sha256: string;
}
/** A document's images in a pull mirror, by the path the mirror file
 *  names them with (relative to the file, as its Markdown writes it). */
export type DocAssets = Record<string, DocAsset>;

/** The stored blocks as the mirror file shows them: an image kept as a
 *  local file is named by its path instead of its `docfile://` URI. */
export function localizeImages<T>(
	blocks: T[],
	assets: DocAssets | undefined,
	docId: string,
): T[] {
	if (!assets || !Object.keys(assets).length) return blocks;
	const pathOf = new Map<string, string>();
	for (const [p, a] of Object.entries(assets))
		if (!pathOf.has(a.file_id)) pathOf.set(a.file_id, p);
	return mapImageUrls(blocks, (url) => {
		const ref = parseDocFileUri(url);
		return ref && ref.docId === docId ? pathOf.get(ref.fileId) : undefined;
	});
}

/** The file name a presigned download URL ends with (the name the file
 *  was uploaded under), or "". */
export function fileNameFromUrl(url: string): string {
	try {
		return decodeURIComponent(new URL(url).pathname.split("/").pop() ?? "");
	} catch {
		return "";
	}
}

// Minimal extension → MIME map for inferring content_type when the caller
// doesn't pass one. Kept small and dependency-free; anything unknown falls back
// to application/octet-stream (a valid, if generic, content type).
const EXT_CONTENT_TYPES: Record<string, string> = {
	txt: "text/plain",
	md: "text/markdown",
	csv: "text/csv",
	log: "text/plain",
	json: "application/json",
	xml: "application/xml",
	yml: "application/yaml",
	yaml: "application/yaml",
	html: "text/html",
	htm: "text/html",
	css: "text/css",
	js: "text/javascript",
	pdf: "application/pdf",
	png: "image/png",
	jpg: "image/jpeg",
	jpeg: "image/jpeg",
	gif: "image/gif",
	webp: "image/webp",
	svg: "image/svg+xml",
	zip: "application/zip",
	gz: "application/gzip",
	tar: "application/x-tar",
	doc: "application/msword",
	docx: "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	xls: "application/vnd.ms-excel",
	xlsx: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	ppt: "application/vnd.ms-powerpoint",
	pptx: "application/vnd.openxmlformats-officedocument.presentationml.presentation",
};

export function guessContentType(fileName: string): string {
	const ext = fileName.split(".").pop()?.toLowerCase() ?? "";
	return (
		(fileName.includes(".") && EXT_CONTENT_TYPES[ext]) ||
		"application/octet-stream"
	);
}
