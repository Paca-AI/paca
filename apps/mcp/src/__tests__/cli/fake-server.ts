import http from "node:http";
import type { AddressInfo } from "node:net";

export interface FakeRequest {
	method: string;
	/** Path without the query. */
	path: string;
	query: URLSearchParams;
	headers: http.IncomingHttpHeaders;
	/** The parsed JSON, or the bytes of anything else. */
	body: any;
}

function parseBody(bytes: Buffer): unknown {
	if (bytes.length === 0) return undefined;
	try {
		return JSON.parse(bytes.toString());
	} catch {
		return bytes;
	}
}

export interface FakeAnswer {
	status: number;
	/** Sent as it is when a string, as JSON otherwise. */
	body?: unknown;
	headers?: Record<string, string>;
	/** Close the connection after the body instead of ending the answer. */
	cut?: true;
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
		const url = new URL(req.url ?? "/", "http://fake");
		const request: FakeRequest = {
			method: req.method ?? "",
			path: url.pathname,
			query: url.searchParams,
			headers: req.headers,
			body: parseBody(Buffer.concat(chunks)),
		};
		requests.push(request);
		const { status, body, headers, cut } =
			answer(request) ??
			failure(404, "NOT_FOUND", `no route ${request.method} ${request.path}`);
		res.writeHead(status, headers);
		const sent = typeof body === "string" ? body : JSON.stringify(body);
		if (cut) res.write(sent, () => res.destroy());
		else res.end(sent);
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
