// Local images a pushed Markdown file shows: push uploads each one to the
// document as a document file and sends the document its `docfile://` URI.
// The Markdown file itself is never rewritten, so it keeps the local path.

import fs from "node:fs/promises";
import path from "node:path";
import type { PacaAPIDocClient } from "../api/doc-client.js";
import { assertAllowedPath } from "../utils/allowed-paths.js";
import {
	type DocAsset,
	docFileUri,
	guessContentType,
	imageBlocks,
	isLocalTarget,
	mapImageUrls,
} from "../utils/doc-files.js";
import { sha256 } from "./state.js";

/** A local image file a Markdown file shows. */
export interface LocalImage {
	/** The target as the image block holds it (what the Markdown said). */
	url: string;
	abs: string;
	/** The name it is uploaded under. */
	name: string;
	data: Buffer;
	sha256: string;
}

/** A local image that cannot be pushed: missing, empty, or out of bounds. */
export class LocalImageError extends Error {}

/** The first line of `text` (from 1) that names `url`, or 0. */
function lineOf(text: string, url: string): number {
	let decoded = url;
	try {
		decoded = decodeURI(url);
	} catch {
		// Not percent-encoded: looked for as written.
	}
	const lines = text.split(/\r?\n/);
	return lines.findIndex((l) => l.includes(url) || l.includes(decoded)) + 1;
}

/**
 * Reads the local image files `blocks` (the Markdown file `mdFile`,
 * converted) show: every image block whose target is a path, resolved
 * against the file's folder. One entry per target. Throws a
 * LocalImageError, which names the image and its line in `text`, when one
 * is missing, empty, or outside the folders the server may read. A target
 * `optional` accepts is left out, instead of an error, when its file is
 * missing (it is already known to the document).
 */
export async function readLocalImages(
	blocks: any[],
	mdFile: string,
	text: string,
	optional: (url: string) => boolean = () => false,
): Promise<LocalImage[]> {
	const out: LocalImage[] = [];
	const seen = new Set<string>();
	for (const b of imageBlocks(blocks)) {
		const url = b.props.url as string;
		if (!isLocalTarget(url) || seen.has(url)) continue;
		seen.add(url);
		let rel = url;
		try {
			rel = decodeURI(url);
		} catch {
			// Not percent-encoded: taken as written.
		}
		const abs = path.resolve(path.dirname(mdFile), rel);
		const line = lineOf(text, url);
		const where = `image ${url}${line ? ` (line ${line})` : ""}`;
		try {
			await assertAllowedPath(abs, "image");
		} catch (err) {
			throw new LocalImageError(`${where}: ${(err as Error).message}`);
		}
		let data: Buffer;
		try {
			data = await fs.readFile(abs);
		} catch (err) {
			const code = (err as NodeJS.ErrnoException).code;
			if (code === "ENOENT" && optional(url)) continue;
			throw new LocalImageError(
				code === "ENOENT"
					? `${where}: the file does not exist (${abs})`
					: `${where}: cannot read ${abs}: ${(err as Error).message}`,
			);
		}
		if (data.byteLength === 0)
			throw new LocalImageError(`${where}: the file is empty (${abs})`);
		out.push({
			url,
			abs,
			name: path.basename(abs),
			data,
			sha256: sha256(data),
		});
	}
	return out;
}

/**
 * Uploads to the document every image `recorded` does not already hold
 * with the same bytes (by `keyOf`). Returns the record of each image, new
 * or reused, by key, and the images that were uploaded.
 */
export async function uploadImages(
	client: Pick<PacaAPIDocClient, "uploadDocFile">,
	projectId: string,
	docId: string,
	images: LocalImage[],
	recorded: Record<string, DocAsset>,
	keyOf: (image: LocalImage) => string,
): Promise<{ records: Record<string, DocAsset>; uploaded: LocalImage[] }> {
	const records: Record<string, DocAsset> = {};
	const uploaded: LocalImage[] = [];
	for (const image of images) {
		const key = keyOf(image);
		const known = recorded[key];
		if (known && known.sha256 === image.sha256) {
			records[key] = known;
			continue;
		}
		const file = await client.uploadDocFile(projectId, docId, {
			fileName: image.name,
			contentType: guessContentType(image.name),
			data: image.data,
		});
		records[key] = { file_id: file.id, sha256: image.sha256 };
		uploaded.push(image);
	}
	return { records, uploaded };
}

/** `blocks` with each local image named by the `docfile://` URI of its
 *  record; a target without one is left as it is. */
export function withDocFileUris<T>(
	blocks: T[],
	projectId: string,
	docId: string,
	records: Record<string, DocAsset>,
	keyOfUrl: (url: string) => string | undefined,
): T[] {
	return mapImageUrls(blocks, (url) => {
		if (!isLocalTarget(url)) return undefined;
		const key = keyOfUrl(url);
		const record = key === undefined ? undefined : records[key];
		return record ? docFileUri(projectId, docId, record.file_id) : undefined;
	});
}
