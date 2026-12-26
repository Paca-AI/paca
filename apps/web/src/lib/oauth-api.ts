import { queryOptions } from "@tanstack/react-query";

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
	/** Set when the request signs in as an agent rather than as the user. */
	agent?: { id: string; name: string; handle: string };
}

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** True when the request asks to act as an agent (`paca agent login`). */
export function isAgentRequest(search: string): boolean {
	const scopes = new URLSearchParams(search).get("scope") ?? "";
	return scopes.split(" ").includes("agent");
}

/**
 * The API path that decides an agent sign-in. It names the agent, so the API
 * can check the user's rights on that agent; it then insists the query asks
 * for the same one. Null when the query names no valid agent.
 */
function agentConsentPath(search: string): string | null {
	const query = new URLSearchParams(search);
	const agentId = query.get("agent_id") ?? "";
	const projectId = query.get("project_id");
	// Only ids go into the path.
	if (!UUID.test(agentId) || (projectId !== null && !UUID.test(projectId))) {
		return null;
	}
	return projectId
		? `/projects/${projectId}/agents/${agentId}/oauth-consent`
		: `/admin/agents/${agentId}/oauth-consent`;
}

/**
 * Asks the API about an authorization request. `search` is the query string
 * `/oauth/authorize` forwarded to the consent page; it is passed on as it
 * came, so the API validates exactly what the client sent.
 */
export async function getConsent(search: string): Promise<ConsentInfo> {
	const path = isAgentRequest(search)
		? agentConsentPath(search)
		: "/oauth/consent";
	if (path === null) throw new Error("invalid agent sign-in request");
	const { data } = await apiClient.instance.get<SuccessEnvelope<ConsentInfo>>(
		`${path}${search}`,
	);
	return data.data;
}

/** Approves or denies the request; resolves to the URL to send the browser to. */
export async function decideConsent(
	search: string,
	approve: boolean,
): Promise<string> {
	// Turning a request down needs no right on the agent, so someone who may
	// not approve can still send the app away.
	const path =
		approve && isAgentRequest(search)
			? agentConsentPath(search)
			: "/oauth/consent";
	if (path === null) throw new Error("invalid agent sign-in request");
	const { data } = await apiClient.instance.post<
		SuccessEnvelope<{ redirectTo: string }>
	>(path, { query: search, approve });
	return data.data.redirectTo;
}

/**
 * Whether this server can sign apps in with OAuth: it then serves the
 * authorization server's metadata. Off (OAUTH_ENABLED=false) it does not.
 */
export const oauthEnabledQueryOptions = queryOptions({
	queryKey: ["oauth-enabled"],
	queryFn: async () => {
		try {
			const res = await fetch("/.well-known/oauth-authorization-server");
			const body = res.ok ? await res.json() : null;
			return typeof body?.issuer === "string";
		} catch {
			return false;
		}
	},
	staleTime: Number.POSITIVE_INFINITY,
	retry: false,
});

/** True only for an absolute http(s) URL. */
export function isHttpUrl(value: string): boolean {
	try {
		const { protocol } = new URL(value);
		return protocol === "https:" || protocol === "http:";
	} catch {
		return false;
	}
}
