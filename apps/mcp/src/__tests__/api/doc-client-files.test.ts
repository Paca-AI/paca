import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
	FileTooLargeError,
	PacaAPIDocClient,
	PacaAPIError,
} from "../../api/doc-client.js";

const CONFIG = { baseURL: "https://api.example.com", apiKey: "key123" };
const FILES = "https://api.example.com/api/v1/projects/p1/docs/d1/files";

/** An API answer in the success envelope, as `send` reads it. */
function envelope(data: unknown, status = 200) {
	return {
		ok: true,
		status,
		headers: new Headers(),
		text: async () => JSON.stringify({ success: true, data }),
	};
}

function apiError(status: number, code: string, message: string) {
	return {
		ok: false,
		status,
		statusText: "Error",
		headers: new Headers(),
		text: async () => JSON.stringify({ error_code: code, error: message }),
	};
}

/** A presigned-PUT answer carrying (or omitting) an ETag header. */
function putOk(etag: string | null) {
	return {
		ok: true,
		status: 200,
		headers: { get: (k: string) => (k.toLowerCase() === "etag" ? etag : null) },
		text: async () => "",
	};
}

describe("PacaAPIDocClient document files", () => {
	let fetchMock: ReturnType<typeof vi.fn>;
	const file = {
		id: "f1",
		file_name: "P1.png",
		content_type: "image/png",
		file_size: 3,
		created_at: "",
	};

	beforeEach(() => {
		fetchMock = vi.fn();
		vi.stubGlobal("fetch", fetchMock);
	});
	afterEach(() => vi.unstubAllGlobals());

	describe("uploadDocFile", () => {
		it("single-part: initiates, PUTs the bytes, then completes with only the file_id", async () => {
			const calls: Array<{ url: string; init: any }> = [];
			fetchMock.mockImplementation((url: string, init: any) => {
				calls.push({ url, init });
				if (url === `${FILES}/initiate-upload`)
					return Promise.resolve(
						envelope(
							{
								file_id: "f1",
								is_multipart: false,
								upload_url: "https://store/put1?sig=s",
							},
							201,
						),
					);
				if (init?.method === "PUT") return Promise.resolve(putOk('"e"'));
				if (url === `${FILES}/complete-upload`)
					return Promise.resolve(envelope(file));
				throw new Error(`unexpected fetch: ${url}`);
			});

			const result = await new PacaAPIDocClient(CONFIG).uploadDocFile(
				"p1",
				"d1",
				{
					fileName: "P1.png",
					contentType: "image/png",
					data: new Uint8Array([1, 2, 3]),
				},
			);

			expect(result).toEqual(file);
			expect(calls.map((c) => c.url)).toEqual([
				`${FILES}/initiate-upload`,
				"https://store/put1?sig=s",
				`${FILES}/complete-upload`,
			]);
			expect(JSON.parse(calls[0].init.body)).toEqual({
				file_name: "P1.png",
				content_type: "image/png",
				file_size: 3,
			});
			expect(calls[0].init.headers["X-API-Key"]).toBe("key123");
			// The bytes go to the object store with the file's type and
			// without the API key.
			expect(calls[1].init.headers).toEqual({ "Content-Type": "image/png" });
			expect(JSON.parse(calls[2].init.body)).toEqual({ file_id: "f1" });
		});

		it("multipart: splits into 5 MiB parts and completes with upload_id and the ETags", async () => {
			const puts: Array<{ url: string; size: number }> = [];
			let completeBody: any;
			fetchMock.mockImplementation((url: string, init: any) => {
				if (url.endsWith("/initiate-upload"))
					return Promise.resolve(
						envelope({
							file_id: "f2",
							is_multipart: true,
							multipart: {
								upload_id: "u9",
								// Out of order: the client sorts by part number.
								parts: [
									{ part_number: 2, upload_url: "https://store/p2" },
									{ part_number: 1, upload_url: "https://store/p1" },
								],
							},
						}),
					);
				if (init?.method === "PUT") {
					puts.push({ url, size: (init.body as Uint8Array).byteLength });
					return Promise.resolve(putOk(url.endsWith("/p1") ? '"e1"' : '"e2"'));
				}
				if (url.endsWith("/complete-upload")) {
					completeBody = JSON.parse(init.body);
					return Promise.resolve(envelope(file));
				}
				throw new Error(`unexpected fetch: ${url}`);
			});

			const PART = 5 * 1024 * 1024;
			await new PacaAPIDocClient(CONFIG).uploadDocFile("p1", "d1", {
				fileName: "big.png",
				contentType: "image/png",
				data: new Uint8Array(PART + 10),
			});

			expect(puts).toEqual([
				{ url: "https://store/p1", size: PART },
				{ url: "https://store/p2", size: 10 },
			]);
			expect(completeBody).toEqual({
				file_id: "f2",
				upload_id: "u9",
				parts: [
					{ part_number: 1, etag: '"e1"' },
					{ part_number: 2, etag: '"e2"' },
				],
			});
		});

		it("a part the store answers without an ETag fails, naming the part", async () => {
			fetchMock.mockImplementation((url: string, init: any) => {
				if (url.endsWith("/initiate-upload"))
					return Promise.resolve(
						envelope({
							file_id: "f3",
							is_multipart: true,
							multipart: {
								upload_id: "u1",
								parts: [{ part_number: 1, upload_url: "https://store/p1" }],
							},
						}),
					);
				if (init?.method === "PUT") return Promise.resolve(putOk(null));
				throw new Error(`unexpected fetch: ${url}`);
			});

			await expect(
				new PacaAPIDocClient(CONFIG).uploadDocFile("p1", "d1", {
					fileName: "big.png",
					contentType: "image/png",
					data: new Uint8Array(8),
				}),
			).rejects.toThrow(
				/Part 1 uploaded but the object store returned no ETag/,
			);
			expect(
				fetchMock.mock.calls.some(([url]) =>
					String(url).endsWith("/complete-upload"),
				),
			).toBe(false);
		});

		it("a PUT the store refuses fails and the upload is not completed", async () => {
			fetchMock.mockImplementation((url: string, init: any) => {
				if (url.endsWith("/initiate-upload"))
					return Promise.resolve(
						envelope({
							file_id: "f4",
							is_multipart: false,
							upload_url: "https://store/put",
						}),
					);
				if (init?.method === "PUT")
					return Promise.resolve({
						ok: false,
						status: 403,
						statusText: "Forbidden",
						text: async () => "SignatureDoesNotMatch",
					});
				throw new Error(`unexpected fetch: ${url}`);
			});

			await expect(
				new PacaAPIDocClient(CONFIG).uploadDocFile("p1", "d1", {
					fileName: "a.png",
					contentType: "image/png",
					data: new Uint8Array([1]),
				}),
			).rejects.toThrow(/Uploading file bytes to object storage failed: .*403/);
		});

		it("a document that is gone is told apart by its error code", async () => {
			fetchMock.mockResolvedValue(
				apiError(404, "DOC_NOT_FOUND", "document not found"),
			);
			const err = await new PacaAPIDocClient(CONFIG)
				.uploadDocFile("p1", "d1", {
					fileName: "a.png",
					contentType: "image/png",
					data: new Uint8Array([1]),
				})
				.catch((e) => e);
			expect(err).toBeInstanceOf(PacaAPIError);
			expect(err.code).toBe("DOC_NOT_FOUND");
		});
	});

	describe("downloadDocFile", () => {
		const SIGNED =
			"https://files.example.com/bucket/docs/d1/f1/My%20Diagram.png?X-Amz-Signature=secret";

		it("fetches the presigned URL without the API key and names the file from its path", async () => {
			fetchMock.mockImplementation((url: string, init: any) => {
				if (url === `${FILES}/f1/download-url`)
					return Promise.resolve({
						ok: true,
						status: 200,
						json: async () => ({ success: true, data: { url: SIGNED } }),
					});
				if (url === SIGNED) {
					expect(init).toBeUndefined();
					return Promise.resolve({
						ok: true,
						status: 200,
						headers: new Headers({ "content-type": "image/png" }),
						arrayBuffer: async () => new Uint8Array([7, 8]).buffer,
					});
				}
				throw new Error(`unexpected fetch: ${url}`);
			});

			const got = await new PacaAPIDocClient(CONFIG).downloadDocFile(
				"p1",
				"d1",
				"f1",
			);
			expect(Array.from(got.data)).toEqual([7, 8]);
			expect(got.contentType).toBe("image/png");
			expect(got.fileName).toBe("My Diagram.png");
		});

		it("a failed download never puts the presigned URL in the error", async () => {
			fetchMock.mockImplementation((url: string) => {
				if (url === `${FILES}/f1/download-url`)
					return Promise.resolve({
						ok: true,
						status: 200,
						json: async () => ({ success: true, data: { url: SIGNED } }),
					});
				return Promise.resolve({
					ok: false,
					status: 403,
					statusText: "Forbidden",
				});
			});

			const err = await new PacaAPIDocClient(CONFIG)
				.downloadDocFile("p1", "d1", "f1")
				.catch((e) => e);
			expect(err.message).toContain("403");
			expect(err.message).not.toContain("X-Amz-Signature");
			expect(err.message).not.toContain("files.example.com");
		});

		const signedUrl = () =>
			Promise.resolve({
				ok: true,
				status: 200,
				json: async () => ({ success: true, data: { url: SIGNED } }),
			});
		const download = (maxBytes: number) =>
			new PacaAPIDocClient(CONFIG)
				.downloadDocFile("p1", "d1", "f1", maxBytes)
				.catch((e) => e);

		it("with a limit, a file the storage says is larger is refused unread", async () => {
			const cancel = vi.fn().mockResolvedValue(undefined);
			const read = vi.fn();
			fetchMock.mockImplementation((url: string) =>
				url === SIGNED
					? Promise.resolve({
							ok: true,
							status: 200,
							headers: new Headers({ "content-length": "11" }),
							body: { getReader: () => ({ read, cancel }) },
						})
					: signedUrl(),
			);

			const err = await download(10);

			expect(err).toBeInstanceOf(FileTooLargeError);
			expect(err.fileName).toBe("My Diagram.png");
			expect(err.bytes).toBe(11);
			expect(read).not.toHaveBeenCalled();
			expect(cancel).toHaveBeenCalled();
		});

		it("with a limit and no declared size, reading stops once the limit is passed", async () => {
			const chunks = [new Uint8Array(6), new Uint8Array(6), new Uint8Array(6)];
			const cancel = vi.fn().mockResolvedValue(undefined);
			const read = vi.fn(async () => {
				const value = chunks.shift();
				return value ? { done: false, value } : { done: true };
			});
			fetchMock.mockImplementation((url: string) =>
				url === SIGNED
					? Promise.resolve({
							ok: true,
							status: 200,
							headers: new Headers(),
							body: { getReader: () => ({ read, cancel }) },
						})
					: signedUrl(),
			);

			const err = await download(10);

			expect(err).toBeInstanceOf(FileTooLargeError);
			expect(err.bytes).toBeUndefined();
			expect(read).toHaveBeenCalledTimes(2);
			expect(cancel).toHaveBeenCalled();
		});

		it("with a limit, a file within it is returned whole", async () => {
			const chunks = [new Uint8Array([1, 2]), new Uint8Array([3])];
			fetchMock.mockImplementation((url: string) =>
				url === SIGNED
					? Promise.resolve({
							ok: true,
							status: 200,
							headers: new Headers({
								"content-type": "image/png",
								"content-length": "3",
							}),
							body: {
								getReader: () => ({
									read: async () => {
										const value = chunks.shift();
										return value ? { done: false, value } : { done: true };
									},
									cancel: vi.fn(),
								}),
							},
						})
					: signedUrl(),
			);

			const got = await download(3);

			expect(Array.from(got.data)).toEqual([1, 2, 3]);
			expect(got.contentType).toBe("image/png");
		});
	});
});
