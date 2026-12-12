/** Every access token the Paca API's OAuth server issues starts with this. */
const OAUTH_ACCESS_TOKEN_PREFIX = "ory_at_";

/**
 * The header that carries a Paca credential to the API: an OAuth access token
 * (remote mode behind a custom connector) goes as `Authorization: Bearer`, a
 * Paca API key as `X-API-Key`. The API refuses an access token sent as an API
 * key, so the two must not be mixed up.
 */
export function authHeader(credential: string): Record<string, string> {
	return credential.startsWith(OAUTH_ACCESS_TOKEN_PREFIX)
		? { Authorization: `Bearer ${credential}` }
		: { "X-API-Key": credential };
}
