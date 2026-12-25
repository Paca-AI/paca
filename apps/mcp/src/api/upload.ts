import type { UploadSession } from "../types/index.js";
import { formatApiRequestError } from "../utils/api-error.js";

/** A file to upload: its name, MIME type and bytes. */
export interface UploadInput {
	fileName: string;
	contentType: string;
	data: Uint8Array;
}

/**
 * Uploads a file through Paca's three-step flow: initiate-upload (reserve a
 * File row + presigned PUT URL[s]) → PUT the bytes straight to object
 * storage → complete-upload (mark uploaded and link the file to its owner).
 * Handles both the single-part path (< 5 MiB) and the multipart path the
 * backend switches to for larger files. `base` is the owner's upload route
 * without the step, e.g. `/api/v1/projects/{p}/tasks/{t}/attachments`;
 * `post` sends an authenticated JSON POST. Returns what complete-upload
 * answers.
 *
 * The PUT goes to a presigned URL, which the backend rewrites to its
 * browser-facing public host (STORAGE_PUBLIC_URL) — the same host the web
 * client uploads through. An MCP server that can reach the Paca API's
 * public base URL (the usual setup for an external agent) can reach it
 * too; one confined to an internal Docker network that only resolves
 * `api`/`gateway` may not, and should surface the PUT error rather than
 * silently failing. (Task attachment *reads* go through an API proxy for
 * this reason; there is no equivalent upload proxy endpoint to use here.)
 */
export async function uploadFile<T>(
	post: (path: string, body: unknown) => Promise<any>,
	base: string,
	input: UploadInput,
): Promise<T> {
	const { fileName, contentType, data } = input;
	const session: UploadSession = await post(`${base}/initiate-upload`, {
		file_name: fileName,
		content_type: contentType,
		file_size: data.byteLength,
	});

	if (session.is_multipart && session.multipart) {
		const parts = await putMultipart(
			session.multipart.parts,
			contentType,
			data,
		);
		return post(`${base}/complete-upload`, {
			file_id: session.file_id,
			upload_id: session.multipart.upload_id,
			parts,
		});
	}

	await putBytes(session.upload_url as string, contentType, data);
	return post(`${base}/complete-upload`, { file_id: session.file_id });
}

/** PUTs raw bytes to a presigned object-store URL, returning its ETag. */
async function putBytes(
	url: string,
	contentType: string,
	body: Uint8Array,
): Promise<string> {
	const response = await fetch(url, {
		method: "PUT",
		headers: { "Content-Type": contentType },
		// A Uint8Array is a valid fetch body at runtime (undici honors the
		// view's byteOffset/byteLength, so a multipart subarray sends only its
		// own bytes) but isn't in the DOM lib's BodyInit type — hence the cast.
		body: body as unknown as BodyInit,
	});
	if (!response.ok) {
		const errorText = await response.text().catch(() => "");
		throw new Error(
			`Uploading file bytes to object storage failed: ${formatApiRequestError(
				response.status,
				response.statusText,
				errorText,
			)}`,
		);
	}
	return response.headers.get("etag") ?? "";
}

/**
 * Uploads each 5 MiB part to its presigned URL and returns the
 * {part_number, etag} list complete-upload needs to reassemble the object.
 */
async function putMultipart(
	partURLs: Array<{ part_number: number; upload_url: string }>,
	contentType: string,
	data: Uint8Array,
): Promise<Array<{ part_number: number; etag: string }>> {
	const PART_SIZE = 5 * 1024 * 1024; // matches the backend's DefaultPartSize
	const ordered = [...partURLs].sort((a, b) => a.part_number - b.part_number);
	const parts: Array<{ part_number: number; etag: string }> = [];
	for (let i = 0; i < ordered.length; i++) {
		const part = ordered[i];
		const chunk = data.subarray(i * PART_SIZE, (i + 1) * PART_SIZE);
		const etag = await putBytes(part.upload_url, contentType, chunk);
		if (!etag) {
			// complete-upload requires an ETag per part; failing here names the
			// offending part instead of surfacing a generic "etag is required"
			// 400 from the backend a step later.
			throw new Error(
				`Part ${part.part_number} uploaded but the object store returned no ETag header; cannot complete the multipart upload.`,
			);
		}
		parts.push({ part_number: part.part_number, etag });
	}
	return parts;
}
