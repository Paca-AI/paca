// The popup: where the user approves a Paca instance (see
// shared/trusted-origins.ts), and sees whether the content script activated on
// the current tab. Both answers come from that content script itself, not from
// reading the paca_port cookie here: the cookie is host-wide, so it's also
// present on the Paca app's own tabs, which are never an activated preview.

import type { PageStatus, PageStatusRequest } from "../shared/messages";
import { setOriginTrusted } from "../shared/trusted-origins";

const pill = document.getElementById("status-pill") as HTMLElement;
const trustPanel = document.getElementById("trust-panel") as HTMLElement;
const trustOrigin = document.getElementById("trust-origin") as HTMLElement;
const trustButton = document.getElementById(
	"trust-button",
) as HTMLButtonElement;
const revokeButton = document.getElementById(
	"revoke-button",
) as HTMLButtonElement;

function setStatus(text: string, active: boolean): void {
	pill.textContent = text;
	pill.classList.toggle("inactive", !active);
}

async function pageStatus(tabId: number): Promise<PageStatus | null> {
	try {
		return await chrome.tabs.sendMessage(tabId, {
			type: "PACA_GET_PAGE_STATUS",
		} satisfies PageStatusRequest);
	} catch {
		return null; // no content script here, e.g. a chrome:// page
	}
}

async function render(): Promise<void> {
	const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
	const tabId = tab?.id;
	const status = tabId === undefined ? null : await pageStatus(tabId);
	const origin = status?.origin;

	trustPanel.hidden = !origin || status.trusted;
	revokeButton.hidden = !origin || !status.trusted;
	setStatus(
		status?.active ? "Active on this page" : "Not active on this page",
		status?.active ?? false,
	);
	if (tabId === undefined || !origin) return;

	trustOrigin.textContent = origin;
	trustButton.onclick = async () => {
		await setOriginTrusted(origin, true);
		window.close();
	};
	revokeButton.textContent = `Stop trusting ${origin}`;
	revokeButton.onclick = async () => {
		await setOriginTrusted(origin, false);
		await chrome.tabs.reload(tabId);
		window.close();
	};
}

void render();
