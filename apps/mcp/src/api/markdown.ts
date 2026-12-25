let loading: Promise<typeof import("../utils/converters.js")> | undefined;

/**
 * The converter, loaded on first use: it brings in BlockNote and jsdom, which
 * take most of a second to start, and most callers of the API clients never
 * convert anything.
 */
export function loadConverter() {
	loading ??= loadQuietly();
	return loading;
}

/** One of BlockNote's packages looks for `localStorage` as it loads, and from
 *  version 25 Node answers that look with a warning on stderr. */
async function loadQuietly() {
	const storage = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
	if (storage)
		Object.defineProperty(globalThis, "localStorage", {
			value: undefined,
			configurable: true,
		});
	try {
		return await import("../utils/converters.js");
	} finally {
		if (storage) Object.defineProperty(globalThis, "localStorage", storage);
	}
}

/** Converts Markdown to BlockNote blocks. */
export async function toBlocks(markdown: string): Promise<any[]> {
	return (await loadConverter()).markdownToBlocknote(markdown);
}

/** Converts a description or a comment to Markdown, "" when it is empty. */
export async function toMarkdown(content: unknown): Promise<string> {
	if (!content || (Array.isArray(content) && content.length === 0)) return "";
	return (await loadConverter()).blocknoteToMarkdown(content as any[]).trim();
}
