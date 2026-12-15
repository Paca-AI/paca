import {
	isSignedUrl,
	isSignedUrlNearExpiry,
	SIGNED_URL_KEEP_MS,
	signedUrlSignedAt,
} from "./avatar-url";

export interface RecordState {
	serialized: string;
	signedUrls: string[];
	nearExpiry: boolean;
	latestSignedAt: number | null;
}

export function recordState(value: unknown, now: number): RecordState {
	const signedUrls: string[] = [];
	let nearExpiry = false;
	let latestSignedAt: number | null = null;
	const serialized = JSON.stringify(value, (_key, v) => {
		if (typeof v !== "string" || !isSignedUrl(v)) return v;
		signedUrls.push(v);
		if (isSignedUrlNearExpiry(v, now)) nearExpiry = true;
		const signedAt = signedUrlSignedAt(v);
		if (
			signedAt !== null &&
			(latestSignedAt === null || signedAt > latestSignedAt)
		) {
			latestSignedAt = signedAt;
		}
		return v.split("?")[0];
	});
	return { serialized, signedUrls, nearExpiry, latestSignedAt };
}

function sameSignedUrls(current: string[], incoming: string[]): boolean {
	return (
		current.length === incoming.length &&
		current.every((url, index) => url === incoming[index])
	);
}

/** Whether incoming has a genuinely newer signature than what is cached.
 *  Unreadable legacy signatures fall back to comparing the raw query. */
function isFresher(
	current: RecordState,
	incoming: RecordState,
	sameSigned: boolean,
): boolean {
	if (incoming.latestSignedAt !== null && current.latestSignedAt !== null) {
		return incoming.latestSignedAt > current.latestSignedAt;
	}
	if (incoming.latestSignedAt !== null) return true;
	if (current.latestSignedAt !== null) return false;
	return !sameSigned;
}

/**
 * Decides whether a newly seeded record should replace the cached one.
 * Same content with an older or identical signature never replaces a fresher
 * URL; identical near-expiry URLs are skipped without notifying subscribers.
 */
export function shouldReplaceExisting(
	current: RecordState,
	incoming: RecordState,
	itemAt: number,
	now: number,
): boolean {
	if (current.serialized !== incoming.serialized) return true;
	const sameSigned = sameSignedUrls(current.signedUrls, incoming.signedUrls);
	if (sameSigned) return false;
	const fresher = isFresher(current, incoming, sameSigned);
	if (current.nearExpiry) return fresher;
	return now - itemAt >= SIGNED_URL_KEEP_MS && fresher;
}
