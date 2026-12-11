import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";

/** What the consent page shows: who is asking, where the browser goes next, and for what. */
export interface ConsentInfo {
	clientId: string;
	clientName: string;
	/** Host (with port) the browser is sent to after the decision. */
	redirectHost: string;
	/** The redirect is a loopback address, i.e. an app on this very computer. */
	loopbackOnly: boolean;
	scopes: string[];
}

/**
 * Asks the API about an authorization request. `search` is the query string
 * `/oauth/authorize` forwarded to the consent page; it is passed on as it
 * came, so the API validates exactly what the client sent.
 */
export async function getConsent(search: string): Promise<ConsentInfo> {
	const { data } = await apiClient.instance.get<SuccessEnvelope<ConsentInfo>>(
		`/oauth/consent${search}`,
	);
	return data.data;
}

/** Approves or denies the request; resolves to the URL to send the browser to. */
export async function decideConsent(
	search: string,
	approve: boolean,
): Promise<string> {
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ redirectTo: string }>
	>("/oauth/consent", { query: search, approve });
	return data.data.redirectTo;
}

/** True only for an absolute http(s) URL. */
export function isHttpUrl(value: string): boolean {
	try {
		const { protocol } = new URL(value);
		return protocol === "https:" || protocol === "http:";
	} catch {
		return false;
	}
}
