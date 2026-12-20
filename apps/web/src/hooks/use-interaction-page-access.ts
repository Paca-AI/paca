import { useHiddenPages } from "@/hooks/use-hidden-pages";
import { usePermissions } from "@/hooks/use-permissions";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import {
	type InteractionPageAccess,
	interactionPageAccess,
	SPRINTS_READ_ACTION,
} from "@/lib/interaction-page-access";

/**
 * The Interactions pages (Timeline, backlog, sprints) open to the caller in a
 * project, from their workspace-wide and project actions. A page the project
 * hides counts as not open. An empty project id means "not in a project" and
 * only the workspace-wide actions count.
 */
export function useInteractionPageAccess(
	projectId: string,
): InteractionPageAccess {
	const { hasPermission } = usePermissions();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const hidden = useHiddenPages(projectId);
	return interactionPageAccess(
		(action) => hasPermission(action) || hasProjectPermission(action),
		hidden,
	);
}

/** Whether the caller may read a project's sprints, for what is shown and
 *  for what is fetched. */
export interface SprintReadAccess {
	/**
	 * For what is shown: true until the caller's actions are known, so a view
	 * grouped by sprint does not flash grouped by status while they load.
	 */
	canReadSprints: boolean;
	/** For what is fetched: true only once the actions are known to allow it,
	 *  so no request is made that the server would refuse. */
	mayFetchSprints: boolean;
	/** Whether the caller's actions are still loading. */
	actionsLoading: boolean;
}

/**
 * Whether the caller may read a project's sprints (`sprints:read`, granted
 * workspace-wide or on the project). This is not whether they may open a
 * sprint page, which also takes what the backlog takes (see
 * `useInteractionPageAccess`): the backlog and the Timeline show what they can
 * of the sprints with `sprints:read` alone.
 */
export function useSprintReadAccess(projectId: string): SprintReadAccess {
	const { hasPermission, isLoading: globalLoading } = usePermissions();
	const { hasProjectPermission, isLoading: projectLoading } =
		useProjectPermissions(projectId);
	const actionsLoading = globalLoading || projectLoading;
	const granted =
		hasPermission(SPRINTS_READ_ACTION) ||
		hasProjectPermission(SPRINTS_READ_ACTION);
	return {
		canReadSprints: actionsLoading || granted,
		mayFetchSprints: !actionsLoading && granted,
		actionsLoading,
	};
}
