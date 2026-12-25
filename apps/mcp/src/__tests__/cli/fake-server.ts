import http from "node:http";
import type { AddressInfo } from "node:net";

export interface FakeRequest {
	method: string;
	/** Path without the query. */
	path: string;
	query: URLSearchParams;
	headers: http.IncomingHttpHeaders;
	body: any;
}
export interface FakeAnswer {
	status: number;
	/** Sent as it is when a string, as JSON otherwise. */
	body?: unknown;
	headers?: Record<string, string>;
}

/** An API error in the server's envelope. */
export const failure = (
	status: number,
	code: string,
	error: string,
): FakeAnswer => ({
	status,
	body: { success: false, error_code: code, error },
});
/** `data` in the server's success envelope. */
export const ok = (data: unknown, status = 200): FakeAnswer => ({
	status,
	body: { success: true, data },
});

/** Starts an HTTP server on a free port; it records what it is asked. */
export async function startServer(
	answer: (req: FakeRequest) => FakeAnswer | undefined,
) {
	const requests: FakeRequest[] = [];
	const server = http.createServer(async (req, res) => {
		const chunks: Buffer[] = [];
		for await (const chunk of req) chunks.push(chunk);
		const text = Buffer.concat(chunks).toString();
		const url = new URL(req.url ?? "/", "http://fake");
		const request: FakeRequest = {
			method: req.method ?? "",
			path: url.pathname,
			query: url.searchParams,
			headers: req.headers,
			body: text ? JSON.parse(text) : undefined,
		};
		requests.push(request);
		const { status, body, headers } =
			answer(request) ??
			failure(404, "NOT_FOUND", `no route ${request.method} ${request.path}`);
		res.writeHead(status, headers);
		res.end(typeof body === "string" ? body : JSON.stringify(body));
	});
	await new Promise<void>((done) => server.listen(0, "127.0.0.1", done));
	return {
		url: `http://127.0.0.1:${(server.address() as AddressInfo).port}`,
		requests,
		close: () => {
			server.closeAllConnections();
			server.close();
		},
	};
}
