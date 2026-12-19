import type { InteractionPin } from "@/lib/interaction-pins";
import type { MenuSection } from "@/lib/interactions-menu";
import { hasAction } from "@/lib/policy/actions";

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
	sprints: ["sprints:read", "tasks:read", "views:read"],
} as const satisfies Record<string, readonly string[]>;

/** The action that lets a user read a project's sprints. */
export const SPRINTS_READ_ACTION = "sprints:read";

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
 */
export function interactionPageAccess(
	has: (action: string) => boolean,
): InteractionPageAccess {
	const allows = (page: InteractionPage) =>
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
): InteractionPageAccess {
	return interactionPageAccess(
		(action) =>
			hasAction(globalActions, action) || hasAction(projectActions, action),
	);
}

/** Whether a section of the Interactions menu is open to the user. */
export function canSeeMenuSection(
	section: MenuSection,
	access: InteractionPageAccess,
): boolean {
	if (section === "timeline" || section === "backlog") return access[section];
	return access.sprints;
}

/** Whether a pinned entry of the Interactions menu is open to the user. */
export function canSeePin(
	pin: InteractionPin,
	access: InteractionPageAccess,
): boolean {
	if (pin === "timeline" || pin === "backlog") return access[pin];
	return access.sprints;
}
