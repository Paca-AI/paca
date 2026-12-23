// Auth token extraction helpers.
//
// JWT verification is fully delegated to services/api — the realtime service
// never checks signatures locally.  These helpers only extract the raw token
// string from the Socket.IO handshake so it can be forwarded to the API.

// extractTokenFromCookieHeader pulls the access_token value out of a raw
// Cookie header string (e.g. "access_token=eyJ...; other=val").
// Returns undefined when the cookie is absent.
export function extractTokenFromCookieHeader(
	cookieHeader: string | undefined,
): string | undefined {
	if (!cookieHeader) return undefined;
	const match = cookieHeader.match(/(?:^|;\s*)access_token=([^;]+)/);
	return match?.[1];
}

// isAllowedOrigin says whether a page of `origin` may connect on the strength of
// the access_token cookie. A browser attaches that cookie whichever page opens
// the WebSocket, and CORS does not apply to WebSockets, so without this check any
// page the browser counts as same-site (a sibling subdomain, a forwarded port on
// the same host) could read the signed-in user's feed (cross-site WebSocket
// hijacking).
//
// Allowed: the host the request was sent to (the web app is served by the same
// gateway) and the origins listed in CORS_ORIGINS, for a proxy that rewrites
// Host or a web app served elsewhere. No Origin header means no web page is
// behind the request: browsers send one on every WebSocket and cross-origin
// request.
export function isAllowedOrigin(
	origin: string | undefined,
	host: string | undefined,
	allowed: string[],
): boolean {
	if (origin === undefined) return true;
	if (allowed.includes(origin)) return true;
	try {
		const url = new URL(origin);
		// Parsing Host with the origin's scheme drops a default port from both.
		return !!host && url.host === new URL(`${url.protocol}//${host}`).host;
	} catch {
		return false; // "null" (sandboxed frame, file://) or garbage
	}
}
