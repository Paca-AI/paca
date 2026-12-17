/** projects.settings key for how the project's Interactions menu is laid out. */
export const INTERACTIONS_MENU_KEY = "interactions_menu";

/** The sections of the Interactions menu, in the order they have by default. */
export const MENU_SECTIONS = [
	"timeline",
	"backlog",
	"open_sprints",
	"planned_sprints",
	"completed_sprints",
] as const;
export type MenuSection = (typeof MENU_SECTIONS)[number];

const isRecord = (value: unknown): value is Record<string, unknown> =>
	typeof value === "object" && value !== null && !Array.isArray(value);

/**
 * The order a project's settings give the menu sections. Every section is in
 * it exactly once: what the settings leave out, or name twice or wrongly, keeps
 * its default place after the ones they do name.
 */
export function parseMenuOrder(
	settings: Record<string, unknown> | undefined,
): MenuSection[] {
	const menu = settings?.[INTERACTIONS_MENU_KEY];
	const stored = isRecord(menu) && Array.isArray(menu.order) ? menu.order : [];
	const order: MenuSection[] = [];
	for (const value of [...stored, ...MENU_SECTIONS]) {
		const section = MENU_SECTIONS.find((known) => known === value);
		if (section && !order.includes(section)) order.push(section);
	}
	return order;
}

/** The project's settings with the menu order replaced, everything else kept. */
export function withMenuOrder(
	settings: Record<string, unknown> | undefined,
	order: MenuSection[],
): Record<string, unknown> {
	const menu = settings?.[INTERACTIONS_MENU_KEY];
	return {
		...(settings ?? {}),
		[INTERACTIONS_MENU_KEY]: { ...(isRecord(menu) ? menu : {}), order },
	};
}

/** `list` with the items at `index` and `index + delta` swapped, or as it was
 *  when there is no such neighbour. */
export function swapWithNeighbour<T>(
	list: readonly T[],
	index: number,
	delta: -1 | 1,
): T[] {
	const next = [...list];
	const other = index + delta;
	if (index < 0 || index >= next.length || other < 0 || other >= next.length) {
		return next;
	}
	[next[index], next[other]] = [next[other], next[index]];
	return next;
}
