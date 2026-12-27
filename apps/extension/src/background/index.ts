import { readTrustedOrigins } from "../shared/trusted-origins";
import type { FailedRequest } from "../shared/types";

// The background service worker's whole job: things only a privileged
// extension context can do, which the content script (running as the
// forwarded preview page itself) cannot — see shared/messages.ts's own
// doc comment for the full division of responsibility. Both content
// scripts are declared statically in manifest.json (matches: <all_urls>),
// so unlike an earlier version of this file there's no per-host
// registration to manage here: every page gets the script, and the checks
// inside it (see content/index.ts) are what decide whether it actually does
// anything on a given page.

// --- Failed-request capture (chrome.webRequest is background-only) -------
//
// The listeners have to cover <all_urls>, because an instance's hostname isn't
// known at build time, but they keep nothing unless the tab's page is on the
// hostname of a Paca instance the user approved (a forwarded preview shares it,
// see shared/paca-port.ts). The content script then has the last word: it stops
// the capture on a page that turns out not to be a preview.

const MAX_BUFFERED_REQUESTS_PER_TAB = 50;
const CAPTURE_TABS_KEY = "captureTabs";

interface Capture {
	host: string;
	requests: FailedRequest[];
}

const captures = new Map<number, Capture>();
let trustedHosts = new Set<string>();

async function loadTrustedHosts(): Promise<void> {
	const origins = await readTrustedOrigins();
	trustedHosts = new Set(origins.map((o) => new URL(o).hostname));
}

// Chrome stops this worker when it is idle. Which tabs are being captured is
// kept in session storage, so failures after a restart are still recorded.
async function restoreCaptures(): Promise<void> {
	const stored = (await chrome.storage.session.get(CAPTURE_TABS_KEY))[
		CAPTURE_TABS_KEY
	] as Record<string, string> | undefined;
	for (const [tabId, host] of Object.entries(stored ?? {})) {
		captures.set(Number(tabId), { host, requests: [] });
	}
}

function saveCaptures(): void {
	void chrome.storage.session.set({
		[CAPTURE_TABS_KEY]: Object.fromEntries(
			[...captures].map(([tabId, { host }]) => [tabId, host]),
		),
	});
}

function startCapture(tabId: number, host: string): void {
	captures.set(tabId, { host, requests: [] });
	saveCaptures();
}

function stopCapture(tabId: number): void {
	if (captures.delete(tabId)) saveCaptures();
}

// Every event waits for the two loads above, and runs in the order it arrived.
const ready = Promise.all([loadTrustedHosts(), restoreCaptures()]);

function whenReady(run: () => void): void {
	void ready.then(run);
}

function recordFailure(tabId: number, entry: FailedRequest): void {
	whenReady(() => {
		const list = captures.get(tabId)?.requests;
		if (!list) return;
		list.push(entry);
		if (list.length > MAX_BUFFERED_REQUESTS_PER_TAB) list.shift();
	});
}

chrome.webRequest.onBeforeRequest.addListener(
	(details): undefined => {
		// A new top-level navigation starts a fresh page — the previous
		// page's failures are no longer relevant to a comment made on this
		// one.
		if (details.type !== "main_frame") return undefined;
		whenReady(() => {
			const host = new URL(details.url).hostname;
			if (trustedHosts.has(host)) startCapture(details.tabId, host);
			else stopCapture(details.tabId);
		});
		return undefined;
	},
	{ urls: ["<all_urls>"] },
);

chrome.webRequest.onCompleted.addListener(
	(details) => {
		if (details.statusCode >= 400) {
			recordFailure(details.tabId, {
				method: details.method,
				url: details.url,
				status_code: details.statusCode,
			});
		}
	},
	{ urls: ["<all_urls>"] },
);

chrome.webRequest.onErrorOccurred.addListener(
	(details) => {
		recordFailure(details.tabId, {
			method: details.method,
			url: details.url,
			status_code: 0,
			error: details.error,
		});
	},
	{ urls: ["<all_urls>"] },
);

// --- Cleanup ---------------------------------------------------------------

chrome.tabs.onRemoved.addListener((tabId) => {
	whenReady(() => stopCapture(tabId));
});

chrome.storage.onChanged.addListener((_changes, area) => {
	if (area !== "local") return;
	whenReady(async () => {
		await loadTrustedHosts();
		for (const [tabId, { host }] of captures) {
			if (!trustedHosts.has(host)) stopCapture(tabId);
		}
	});
});

// --- Message handling ------------------------------------------------------

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
	if (!message || typeof message !== "object") return undefined;

	switch (message.type) {
		case "PACA_CAPTURE_SCREENSHOT": {
			const windowId = sender.tab?.windowId;
			if (windowId === undefined) {
				sendResponse({ dataUrl: null, error: "no window for sender tab" });
				return undefined;
			}
			chrome.tabs.captureVisibleTab(windowId, { format: "png" }, (dataUrl) => {
				if (chrome.runtime.lastError) {
					sendResponse({
						dataUrl: null,
						error: chrome.runtime.lastError.message,
					});
					return;
				}
				sendResponse({ dataUrl: dataUrl ?? null });
			});
			return true; // async response
		}
		case "PACA_GET_FAILED_REQUESTS": {
			const tabId = sender.tab?.id;
			whenReady(() => {
				sendResponse({
					requests:
						tabId === undefined ? [] : (captures.get(tabId)?.requests ?? []),
				});
			});
			return true; // async response
		}
		case "PACA_SET_CAPTURE": {
			const tabId = sender.tab?.id;
			const url = sender.url;
			if (tabId === undefined || !url) return undefined;
			whenReady(() => {
				if (!message.capture) stopCapture(tabId);
				// Keeps what was already buffered while this page loaded.
				else if (!captures.has(tabId)) {
					startCapture(tabId, new URL(url).hostname);
				}
			});
			return undefined;
		}
		default:
			return undefined;
	}
});
