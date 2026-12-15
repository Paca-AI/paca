// Presigned storage URLs (avatars) are re-signed on every API response, so
// the same avatar arrives with a different query string each time a list is
// fetched or a query is invalidated. Keep the first URL while it is fresh so
// every <img> showing that avatar keeps one stable src.
//
// The kept URL must never outlive its signature, and a stale URL arriving
// from cached query data must not restart the keep window for a fresher
// signature that follows on the background refetch.
export const SIGNED_URL_KEEP_MS = 20 * 60 * 1000;
const SIGNED_URL_DEFAULT_TTL_MS = 60 * 60 * 1000;
export const SIGNED_URL_EXPIRY_MARGIN_MS = 5 * 60 * 1000;
const MAX_SIGNED_URLS = 500;

interface CachedSignedUrl {
	url: string;
	/** When this record was first kept; never moved by a stale URL. */
	at: number;
	signedAt: number | null;
	expiresAt: number;
}

// Deliberately module state, written while rendering: every component showing
// the same avatar must agree on one URL, so it cannot live in a component.
const signedUrls = new Map<string, CachedSignedUrl>();

export function isSignedUrl(url: string): boolean {
	return url.includes("X-Amz-Signature=");
}

/** When the URL was signed (from X-Amz-Date), or null if unreadable. */
function signedAtOf(url: string): number | null {
	const m = /[?&]X-Amz-Date=(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})Z/.exec(
		url,
	);
	if (!m) return null;
	const t = Date.UTC(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +m[6]);
	return Number.isNaN(t) ? null : t;
}

/** When the URL was signed (from X-Amz-Date), or null if unreadable. */
export function signedUrlSignedAt(url: string): number | null {
	return isSignedUrl(url) ? signedAtOf(url) : null;
}

/** When the URL stops being valid, or Infinity when its dates are unreadable. */
function expiresAtOf(url: string, signedAt: number | null): number {
	if (signedAt === null) return Number.POSITIVE_INFINITY;
	const m = /[?&]X-Amz-Expires=(\d+)/.exec(url);
	const expires = m ? Number(m[1]) : Number.NaN;
	if (Number.isFinite(expires) && expires > 0) {
		return signedAt + expires * 1000;
	}
	return signedAt + SIGNED_URL_DEFAULT_TTL_MS;
}

function isUsable(expiresAt: number, now: number): boolean {
	return (
		expiresAt === Number.POSITIVE_INFINITY ||
		now + SIGNED_URL_EXPIRY_MARGIN_MS < expiresAt
	);
}

/** Whether `url` is a signed URL at or inside the refresh-safety margin. */
export function isSignedUrlNearExpiry(url: string, now = Date.now()): boolean {
	if (!isSignedUrl(url)) return false;
	const signedAt = signedAtOf(url);
	const expiresAt = expiresAtOf(url, signedAt);
	return expiresAt !== Number.POSITIVE_INFINITY && !isUsable(expiresAt, now);
}

function touch(base: string, kept: CachedSignedUrl): void {
	// Move the entry to the end so eviction removes the least recently used.
	signedUrls.delete(base);
	signedUrls.set(base, kept);
}

function remember(base: string, entry: CachedSignedUrl, now: number): void {
	if (!signedUrls.has(base) && signedUrls.size >= MAX_SIGNED_URLS) {
		for (const [key, cached] of signedUrls) {
			if (!isUsable(cached.expiresAt, now)) signedUrls.delete(key);
		}
		while (signedUrls.size >= MAX_SIGNED_URLS) {
			const oldest = signedUrls.keys().next().value;
			if (oldest === undefined) break;
			signedUrls.delete(oldest);
		}
	}
	signedUrls.delete(base);
	signedUrls.set(base, entry);
}

export function stableSignedUrl(url: string, now = Date.now()): string {
	if (!isSignedUrl(url)) return url;
	const base = url.split("?")[0];
	const kept = signedUrls.get(base);
	const signedAt = signedAtOf(url);
	const expiresAt = expiresAtOf(url, signedAt);
	const candidateUsable = isUsable(expiresAt, now);

	if (kept) {
		const keptUsable = isUsable(kept.expiresAt, now);
		if (keptUsable) {
			let replace = false;
			if (signedAt !== null && kept.signedAt !== null) {
				// A fresher signature only replaces the kept URL after the keep
				// window; an older or equal signature never replaces it.
				replace =
					signedAt > kept.signedAt && now - kept.at >= SIGNED_URL_KEEP_MS;
			} else {
				// Legacy/opaque URLs with unreadable dates fall back to age.
				replace = now - kept.at >= SIGNED_URL_KEEP_MS;
			}
			if (!replace) {
				touch(base, kept);
				return kept.url;
			}
		} else if (!candidateUsable) {
			// Both old and new copies are unusable: leave nothing to poison a
			// subsequent fresh response with.
			signedUrls.delete(base);
			return url;
		}
	}

	if (!candidateUsable) {
		if (kept && isUsable(kept.expiresAt, now)) return kept.url;
		signedUrls.delete(base);
		return url;
	}
	remember(base, { url, at: now, signedAt, expiresAt }, now);
	return url;
}
