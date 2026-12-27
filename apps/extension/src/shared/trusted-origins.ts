// The Paca instances the user has approved, by exact origin
// (scheme://host:port).
//
// The paca_port/paca_scheme cookies say where Paca claims to be, but any page
// can write them with document.cookie: a random website, or whatever a
// forwarded preview serves. Acting on the cookies alone let such a page pose as
// the Paca API and receive screenshots. So the cookies only propose an origin,
// and nothing happens until the user approves it in the popup, which is
// extension UI no page can reach.

const KEY = "trustedPacaOrigins";

export async function readTrustedOrigins(): Promise<string[]> {
	const stored = (await chrome.storage.local.get(KEY))[KEY];
	return Array.isArray(stored) ? (stored as string[]) : [];
}

export async function isTrustedOrigin(origin: string): Promise<boolean> {
	return (await readTrustedOrigins()).includes(origin);
}

export async function setOriginTrusted(
	origin: string,
	trusted: boolean,
): Promise<void> {
	const others = (await readTrustedOrigins()).filter((o) => o !== origin);
	await chrome.storage.local.set({
		[KEY]: trusted ? [...others, origin] : others,
	});
}

/** Calls callback once, as soon as origin is approved, so that a page which is
 * already open activates without a reload. */
export function whenOriginTrusted(origin: string, callback: () => void): void {
	const listener = async () => {
		if (!(await isTrustedOrigin(origin))) return;
		if (!chrome.storage.onChanged.hasListener(listener)) return;
		chrome.storage.onChanged.removeListener(listener);
		callback();
	};
	chrome.storage.onChanged.addListener(listener);
}
