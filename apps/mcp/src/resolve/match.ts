/** More would bury the message. */
const MAX_LISTED = 20;

export function isUUID(text: string): boolean {
	return /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i.test(text);
}

/**
 * Finds the one item a person means by a name or an ID. Names match in full
 * and regardless of case; the errors list what could have been meant.
 *
 * @param kind - What the items are, in the singular: "status"
 * @param names - The names an item goes by, the most telling one first
 */
export function matchOne<T extends { id: string }>(
	kind: string,
	wanted: string,
	items: T[],
	names: (item: T) => string[],
): T {
	const fold = (text: string) => text.normalize("NFC").toLowerCase();
	const key = fold(wanted.trim());
	const byID = items.find((item) => item.id.toLowerCase() === key);
	if (byID) return byID;

	const found = items.filter((item) =>
		names(item).some((name) => key !== "" && fold(name) === key),
	);
	if (found.length === 1) return found[0];

	const label = (item: T) => names(item).filter(Boolean).join(", ");
	if (found.length > 1)
		throw new Error(
			`"${wanted}" matches several: ${found.map((item) => `${label(item)} (${item.id})`).join("; ")}. Use the ID of the ${kind} you mean.`,
		);
	const listed = items.slice(0, MAX_LISTED).map(label).join("; ");
	const rest = items.length - MAX_LISTED;
	throw new Error(
		`There is no ${kind} "${wanted}". ${
			listed
				? `Available: ${listed}${rest > 0 ? ` and ${rest} more` : ""}.`
				: "There are none at all."
		}`,
	);
}
