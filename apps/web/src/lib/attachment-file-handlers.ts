import {
	getAttachmentDownloadURL,
	uploadAttachment,
} from "@/lib/attachment-api";
import { getNodeDownload } from "@/lib/files-api";
import { ATTACHMENT_SCHEME, parseMediaUri } from "@/lib/inline-media";

/**
 * Turns an `attachment://` or `files://` URI stored in an image/file block
 * into a fresh presigned URL. Other URLs are returned untouched.
 */
export async function resolveMediaUrl(url: string): Promise<string> {
	const ref = parseMediaUri(url);
	if (!ref) return url;
	if (ref.source === "attachment") {
		return getAttachmentDownloadURL(ref.projectId, ref.taskId, ref.id);
	}
	return (await getNodeDownload({ projectId: ref.projectId }, ref.id)).url;
}

/**
 * Uploads a file as an attachment of the task and returns the stable
 * `attachment://` URI to store in the block.
 */
export async function uploadTaskAttachment(
	projectId: string,
	taskId: string,
	file: File,
): Promise<string> {
	const attachment = await uploadAttachment(projectId, taskId, file);
	return `${ATTACHMENT_SCHEME}${projectId}/${taskId}/${attachment.id}`;
}
