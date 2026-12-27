import type { ConsoleEntry } from "../shared/types";

// The receiving end of console-hook.ts. A MAIN-world script has nothing the
// page doesn't, so the page can post these messages too: they are no more than
// what it could log itself. What they must not do is carry something the API
// rejects, or of any size, since that would break or bloat the user's comment.

const LEVELS = new Set(["error", "warn", "onerror", "unhandledrejection"]);
const MAX_MESSAGE_LENGTH = 2000;

/** The console entry a window message carries, or null if it isn't one. */
export function consoleEntryFrom(event: MessageEvent): ConsoleEntry | null {
	if (event.source !== window || event.origin !== window.origin) return null;
	const data = event.data as Record<string, unknown> | null | undefined;
	if (data?.source !== "paca-console-hook") return null;
	const { level, message } = data;
	if (typeof level !== "string" || !LEVELS.has(level)) return null;
	if (typeof message !== "string") return null;
	return {
		level,
		message: message.slice(0, MAX_MESSAGE_LENGTH),
		timestamp: new Date().toISOString(),
	};
}
