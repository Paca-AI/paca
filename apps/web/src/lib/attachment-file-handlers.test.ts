import { beforeEach, describe, expect, it, vi } from "vitest";

const getAttachmentDownloadURL = vi.fn();
const uploadAttachment = vi.fn();
const getNodeDownload = vi.fn();

vi.mock("@/lib/attachment-api", () => ({
	getAttachmentDownloadURL: (...a: unknown[]) => getAttachmentDownloadURL(...a),
	uploadAttachment: (...a: unknown[]) => uploadAttachment(...a),
}));
vi.mock("@/lib/files-api", () => ({
	getNodeDownload: (...a: unknown[]) => getNodeDownload(...a),
}));

import {
	resolveMediaUrl,
	uploadTaskAttachment,
} from "./attachment-file-handlers";

describe("attachment file handlers", () => {
	beforeEach(() => vi.clearAllMocks());

	it("uploads to the task and returns an attachment URI", async () => {
		uploadAttachment.mockResolvedValue({ id: "a1" });
		const file = new File(["x"], "shot.png");
		await expect(uploadTaskAttachment("p1", "t1", file)).resolves.toBe(
			"attachment://p1/t1/a1",
		);
		expect(uploadAttachment).toHaveBeenCalledWith("p1", "t1", file);
	});

	it("resolves attachment URIs to a presigned URL", async () => {
		getAttachmentDownloadURL.mockResolvedValue("https://s3/x");
		await expect(resolveMediaUrl("attachment://p1/t1/a1")).resolves.toBe(
			"https://s3/x",
		);
		expect(getAttachmentDownloadURL).toHaveBeenCalledWith("p1", "t1", "a1");
	});

	it("leaves plain URLs alone", async () => {
		await expect(resolveMediaUrl("https://e.com/a.png")).resolves.toBe(
			"https://e.com/a.png",
		);
	});
});
