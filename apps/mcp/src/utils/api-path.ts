/**
 * Building Paca API request paths out of tool arguments.
 *
 * Tool arguments are written by a model, which can be steered by whatever it
 * has just read. An id dropped into a path as is could point the request at a
 * different route ("x/../../members", "x?y", "x#"), and it would be sent with
 * the same API key.
 */

/**
 * Encodes one value as exactly one path segment. Encoding alone is not enough
 * for "." and "..": URL parsing still treats them as "this folder" and "the
 * one above", so they are refused.
 */
export function seg(value: unknown): string {
	const text = typeof value === "number" ? String(value) : value;
	if (
		typeof text !== "string" ||
		text === "" ||
		text === "." ||
		text === ".."
	) {
		throw new Error(`Invalid id in request: ${JSON.stringify(value)}`);
	}
	return encodeURIComponent(text);
}

/**
 * Tags a path template so every interpolated value goes through seg. Append a
 * query string after the template, not inside it, or its "?" is encoded too.
 */
export function apiPath(
	strings: TemplateStringsArray,
	...values: unknown[]
): string {
	return values.reduce<string>(
		(path, value, i) => path + seg(value) + strings[i + 1],
		strings[0],
	);
}
