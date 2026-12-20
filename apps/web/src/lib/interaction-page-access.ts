import type { InteractionPin } from "@/lib/interaction-pins";
import type { MenuSection } from "@/lib/interactions-menu";
import { hasAction } from "@/lib/policy/actions";
import type { ProjectPage } from "@/lib/project-pages";

/** The action that lets a user read a project's sprints. */
export const SPRINTS_READ_ACTION = "sprints:read";

/**
 * The actions each Interactions page reads its data with. The Timeline and the
 * backlog list views and tasks; a sprint page lists them too, and reads the
 * sprints as well. The server checks these on every request; here they only
 * decide what the UI offers (the sidebar, the "go to" shortcuts and the page a
 * project opens on).
 *
 * Opening a sprint page is not the same as reading the sprints: the backlog
 * and the Timeline show what they can of the sprints with `sprints:read`
 * alone (see `SPRINTS_READ_ACTION`).
 */
export const INTERACTION_PAGE_ACTIONS = {
	timeline: ["tasks:read", "views:read"],
	backlog: ["tasks:read", "views:read"],
	sprints: [SPRINTS_READ_ACTION, "tasks:read", "views:read"],
} as const satisfies Record<string, readonly string[]>;

export type InteractionPage = keyof typeof INTERACTION_PAGE_ACTIONS;

/** Which Interactions pages a user may open. */
export type InteractionPageAccess = Record<InteractionPage, boolean> & {
	/** Whether any of them is open to the user, so the menu has an entry. */
	any: boolean;
};

/**
 * The Interactions pages open to a user, given whether an action is granted
 * to them. Each action counts whether it is granted workspace-wide or on the
 * project, so a role may hold one in either place.
 *
 * A page the project hides (settings.pages.hidden, see lib/project-pages.ts)
 * counts as not open, for everyone. Pass the hidden pages only where the
 * result decides navigation: the pages still read their data by permission.
 */
export function interactionPageAccess(
	has: (action: string) => boolean,
	hidden: readonly ProjectPage[] = [],
): InteractionPageAccess {
	const allows = (page: InteractionPage) =>
		!hidden.includes(page) &&
		INTERACTION_PAGE_ACTIONS[page].every((action) => has(action));
	const timeline = allows("timeline");
	const backlog = allows("backlog");
	const sprints = allows("sprints");
	return { timeline, backlog, sprints, any: timeline || backlog || sprints };
}

/** `interactionPageAccess` from the granted action lists themselves. */
export function interactionPageAccessFromActions(
	globalActions: readonly string[],
	projectActions: readonly string[],
	hidden: readonly ProjectPage[] = [],
): InteractionPageAccess {
	return interactionPageAccess(
		(action) =>
			hasAction(globalActions, action) || hasAction(projectActions, action),
		hidden,
	);
}

/**
 * The page a section or a pinned entry of the Interactions menu leads to. The
 * Timeline and the backlog are their own pages; every other section and pin
 * (the sprint lists and a pinned sprint) leads to a sprint page.
 */
function pageOf(entry: MenuSection | InteractionPin): InteractionPage {
	return entry === "timeline" || entry === "backlog" ? entry : "sprints";
}

/** Whether a section or a pinned entry of the Interactions menu is open to the user. */
export function canSeeMenuEntry(
	entry: MenuSection | InteractionPin,
	access: InteractionPageAccess,
): boolean {
	return access[pageOf(entry)];
}
