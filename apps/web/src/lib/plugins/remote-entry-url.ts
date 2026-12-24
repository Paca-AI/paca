// A plugin's remoteEntryUrl is import()ed into the signed-in app, so it runs
// with the user's session. The API applies the same rules at install time; this
// also covers manifests stored before it did.

/** The folder the gateway serves installed frontend bundles from. */
const BUNDLE_PATH = "/plugins/";

const LOOPBACK = /^(localhost|127(\.\d{1,3}){3}|\[::1\])$/;

/**
 * Whether the app may load this remote entry: a bundle the gateway serves under
 * /plugins/, a plugin's own https:// URL, or, when the app itself runs on the
 * developer's machine, a local dev server.
 */
export function isAllowedRemoteEntryUrl(url: string): boolean {
	// The URL parser drops tabs and newlines and reads "\" as "/", which would
	// turn an innocent looking path into another host.
	// biome-ignore lint/suspicious/noControlCharactersInRegex: rejecting them
	if (/[\u0000- \u007f\\]/.test(url)) return false;

	const isPath = url.startsWith("/") && !url.startsWith("//");
	if (!isPath && !/^https?:\/\/[^/]/i.test(url)) return false;

	let parsed: URL;
	try {
		parsed = new URL(url, window.location.origin);
	} catch {
		return false;
	}
	if (parsed.username || parsed.password) return false;

	// Any other path on our own origin (the plugin proxy, uploaded files) holds
	// content the plugin bundle store does not. An encoded "/" or "." could be
	// decoded into a different path on the way, and ".." is already resolved.
	if (parsed.origin === window.location.origin) {
		return (
			parsed.pathname.startsWith(BUNDLE_PATH) &&
			!url.split(/[?#]/)[0].includes("%")
		);
	}
	if (parsed.protocol === "https:") return true;
	return (
		LOOPBACK.test(parsed.hostname) && LOOPBACK.test(window.location.hostname)
	);
}
