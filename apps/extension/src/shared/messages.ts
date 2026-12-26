import type { FailedRequest } from "./types";

// The extension's whole runtime-messaging surface, in one place — the
// background worker only ever needs to do two things a content script
// cannot do itself: capture a screenshot of the tab (chrome.tabs is not
// exposed to content scripts) and hand back the rolling buffer of failed
// requests it observed via chrome.webRequest (also background-only). Every
// other piece of extension logic — auth, reading/writing annotations,
// detection — happens directly in the content script itself (see its own
// doc comment for why: same-hostname same-site cookies mean it can call
// the Paca API with no relay needed). Both content scripts are declared
// statically in manifest.json now, so there's no "which sites are
// enabled" state to notify anyone about either.

export interface CaptureScreenshotRequest {
	type: "PACA_CAPTURE_SCREENSHOT";
}

export interface CaptureScreenshotResponse {
	dataUrl: string | null;
	error?: string;
}

export interface GetFailedRequestsRequest {
	type: "PACA_GET_FAILED_REQUESTS";
}

export interface GetFailedRequestsResponse {
	requests: FailedRequest[];
}

// Sent by the content script on every page load: unless this page turns out to
// be an activated preview, the background worker has no reason to keep the
// failed requests it buffered for the tab.
export interface DiscardFailedRequestsRequest {
	type: "PACA_DISCARD_FAILED_REQUESTS";
}

export type ExtensionRequest =
	| CaptureScreenshotRequest
	| GetFailedRequestsRequest
	| DiscardFailedRequestsRequest;

// Asked by the popup, of the tab's content script (chrome.tabs.sendMessage).
export interface PageStatusRequest {
	type: "PACA_GET_PAGE_STATUS";
}

export interface PageStatus {
	/** The Paca origin this page's cookies point at, or null without them. */
	origin: string | null;
	trusted: boolean;
	active: boolean;
}

export async function captureScreenshot(): Promise<string | null> {
	const resp = (await chrome.runtime.sendMessage({
		type: "PACA_CAPTURE_SCREENSHOT",
	} satisfies CaptureScreenshotRequest)) as CaptureScreenshotResponse;
	return resp?.dataUrl ?? null;
}

export async function getFailedRequests(): Promise<FailedRequest[]> {
	const resp = (await chrome.runtime.sendMessage({
		type: "PACA_GET_FAILED_REQUESTS",
	} satisfies GetFailedRequestsRequest)) as GetFailedRequestsResponse;
	return resp?.requests ?? [];
}

// Fire-and-forget from the content script's side — the background worker
// attributes it to sender.tab.id, so there's nothing to await here.
export function discardFailedRequests(): void {
	chrome.runtime
		.sendMessage({
			type: "PACA_DISCARD_FAILED_REQUESTS",
		} satisfies DiscardFailedRequestsRequest)
		.catch(() => {});
}
