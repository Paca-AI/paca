import http from "node:http";
import type { AddressInfo } from "node:net";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { PacaAPIDocClient } from "../../api/doc-client.js";
import {
	NotPacaError,
	PacaAPIError,
	RedirectError,
	request,
} from "../../api/request.js";

let server: http.Server;
let baseURL: string;
let handle: http.RequestListener;
let seen: {
	method?: string;
	url?: string;
	headers: http.IncomingHttpHeaders;
}[];

beforeEach(async () => {
	seen = [];
	server = http.createServer((req, res) => {
		seen.push({ method: req.method, url: req.url, headers: req.headers });
		handle(req, res);
	});
	await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
	baseURL = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});
afterEach(() => {
	server.closeAllConnections();
	server.close();
});

const config = () => ({ apiKey: "secret", baseURL });
const json = (res: http.ServerResponse, status: number, body: unknown) => {
	res.writeHead(status, { "Content-Type": "application/json" });
	res.end(JSON.stringify(body));
};

describe("request", () => {
	it("returns the data inside the envelope", async () => {
		handle = (_req, res) => json(res, 200, { success: true, data: [1] });
		expect(await request(config(), "GET", "/x")).toEqual([1]);
		expect(seen[0].headers["x-api-key"]).toBe("secret");
	});

	it("throws the status, code and details of an error answer", async () => {
		handle = (_req, res) =>
			json(res, 412, {
				success: false,
				error: "changed",
				error_code: "VERSION_CONFLICT",
				error_details: { version: "8" },
			});
		const err = await request(config(), "PATCH", "/x", { a: 1 }).catch(
			(e) => e,
		);
		expect(err).toBeInstanceOf(PacaAPIError);
		expect(err).toMatchObject({
			message: "changed (HTTP 412)",
			status: 412,
			code: "VERSION_CONFLICT",
			details: { version: "8" },
		});
	});

	it("says so when the address answers with a web page", async () => {
		handle = (_req, res) => res.end("<!doctype html><title>Hi</title>");
		await expect(request(config(), "GET", "/x")).rejects.toThrow(
			`${baseURL} does not look like a Paca API`,
		);
		await expect(
			new PacaAPIDocClient(config()).getByPath("p", "A/B"),
		).rejects.toBeInstanceOf(NotPacaError);
	});

	it("follows a redirect by default", async () => {
		handle = (req, res) =>
			req.url === "/old"
				? res.writeHead(308, { Location: "/new" }).end()
				: json(res, 200, { success: true, data: "moved" });
		expect(await request(config(), "POST", "/old", { a: 1 })).toBe("moved");
	});

	it("refuses a redirect and names the new address when asked to", async () => {
		handle = (_req, res) =>
			res.writeHead(301, { Location: "https://new.example.com/x" }).end();
		const err = await request(
			{ ...config(), refuseRedirects: true },
			"GET",
			"/x",
		).catch((e) => e);
		expect(err).toBeInstanceOf(RedirectError);
		expect(err.message).toBe(
			`${baseURL} redirects to https://new.example.com. Use that address instead.`,
		);
		expect(seen).toHaveLength(1);
	});

	it("gives up after timeoutMs", async () => {
		handle = () => {};
		await expect(
			request({ ...config(), timeoutMs: 50 }, "GET", "/x"),
		).rejects.toMatchObject({ name: "TimeoutError" });
	});
});
