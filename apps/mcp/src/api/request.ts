import type { PacaConfig } from "../types/index.js";
import { formatApiRequestError } from "../utils/api-error.js";
import { authHeader } from "./auth-header.js";

/** An error answer from the Paca API, with its status, code and details. */
export class PacaAPIError extends Error {
	constructor(
		message: string,
		readonly status: number,
		readonly code?: string,
		readonly details?: Record<string, string>,
	) {
		super(message);
		this.name = "PacaAPIError";
	}
}

/** The server answered a request with a redirect that was not followed. */
export class RedirectError extends Error {
	constructor(
		readonly from: string,
		readonly to: string,
	) {
		super(`${from} redirects to ${to}. Use that address instead.`);
		this.name = "RedirectError";
	}
}

/** A success answer that is not JSON: a web page, a proxy, another service. */
export class NotPacaError extends Error {
	constructor(baseURL: string) {
		super(
			`${baseURL} does not look like a Paca API: the answer is not JSON. Check the address.`,
		);
		this.name = "NotPacaError";
	}
}

/** Sends one request and returns the response, whatever its status. */
export async function send(
	config: PacaConfig,
	method: string,
	path: string,
	init: { body?: BodyInit; headers?: Record<string, string> } = {},
): Promise<Response> {
	const url = `${config.baseURL}${path}`;
	const response = await fetch(url, {
		method,
		headers: {
			"Content-Type": "application/json",
			...authHeader(config.apiKey),
			...init.headers,
		},
		...(init.body !== undefined ? { body: init.body } : {}),
		...(config.refuseRedirects ? { redirect: "manual" } : {}),
		...(config.timeoutMs
			? { signal: AbortSignal.timeout(config.timeoutMs) }
			: {}),
	});
	const location =
		config.refuseRedirects && response.status >= 300 && response.status < 400
			? response.headers.get("location")
			: null;
	if (location) {
		const to = new URL(location, url);
		const from = new URL(url);
		throw to.origin === from.origin
			? new RedirectError(from.href, to.href)
			: new RedirectError(from.origin, to.origin);
	}
	return response;
}

/** `send`, with an error answer thrown as a PacaAPIError. */
export async function sendOk(
	...args: Parameters<typeof send>
): Promise<Response> {
	const response = await send(...args);
	if (!response.ok) throw await toApiError(response);
	return response;
}

/** The PacaAPIError an error answer stands for. */
export async function toApiError(response: Response): Promise<PacaAPIError> {
	const text = await response.text();
	let code: string | undefined;
	let details: Record<string, string> | undefined;
	try {
		const parsed = JSON.parse(text);
		if (typeof parsed?.error_code === "string") code = parsed.error_code;
		if (parsed?.error_details && typeof parsed.error_details === "object")
			details = parsed.error_details;
	} catch {
		// Not the JSON error envelope.
	}
	return new PacaAPIError(
		formatApiRequestError(response.status, response.statusText, text),
		response.status,
		code,
		details,
	);
}

/** Calls the API with an optional JSON body and returns the answer's data,
 *  taken out of its `{ success, data }` envelope. */
export async function request(
	config: PacaConfig,
	method: string,
	path: string,
	body?: unknown,
	headers: Record<string, string> = {},
): Promise<any> {
	const response = await sendOk(config, method, path, {
		headers,
		...(body ? { body: JSON.stringify(body) } : {}),
	});
	if (response.status === 204) return undefined;

	let json: any;
	try {
		json = await response.json();
	} catch (err) {
		if (!(err instanceof SyntaxError)) throw err;
		throw new NotPacaError(config.baseURL);
	}
	return json && typeof json === "object" && json.success ? json.data : json;
}
